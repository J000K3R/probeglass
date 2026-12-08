package sensor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// DuplicatiProber asks a Duplicati server (2.1 or later) how its backup jobs are
// doing, through the same API its web interface uses.
//
// Target is the server's address, http://nas:8200. It signs in with the web
// interface password ("password"), or sends a pre-authentication token
// ("preauth_token", set on the server with --webservice-pre-auth-tokens), which
// keeps the password out of ProbeGlass altogether.
//
// Every job — or the one named in "job" — is judged on its own. A job is
// overdue when its last finished run is older than its schedule allows (the
// repeat interval plus a tenth, at least two hours), or older than "max_age"
// hours when that is set. A job whose last run failed, or that never finished
// one, is down too. The message names each job in trouble.
//
// Besides the verdict the probe returns a report: one line per job with sizes,
// file counts and versions, and the finished runs from each job's log, which the
// detail view draws as history.
type DuplicatiProber struct{}

// DuplicatiReport is what one probe read about the server's jobs.
type DuplicatiReport struct {
	Jobs []model.DuplicatiJob
	Runs []model.DuplicatiRun
}

func (DuplicatiProber) Type() model.SensorType { return model.SensorDuplicati }

func (DuplicatiProber) Validate(c model.Sensor) error {
	u, err := url.Parse(strings.TrimSpace(c.Target))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("the address must be a URL such as http://nas:8200")
	}
	if c.Options.Str("password", "") == "" && c.Options.Str("preauth_token", "") == "" {
		return errors.New("a password or a pre-authentication token is required")
	}
	if n := c.Options.Int("max_age", 0); n < 0 || n > 24*90 {
		return errors.New("max_age must be between 1 and 2160 hours, or empty to follow the schedule")
	}
	return nil
}

// duplicatiSeenKey carries, per job id, the newest run the caller already has.
// A job that has not finished a run since is not asked for its log again, and
// that run still decides whether the job's last backup failed or warned.
type duplicatiSeenKey struct{}

// WithDuplicatiSeen tells the next Duplicati probe which runs are already known.
func WithDuplicatiSeen(ctx context.Context, seen map[string]model.DuplicatiRun) context.Context {
	return context.WithValue(ctx, duplicatiSeenKey{}, seen)
}

// duplicatiLogPage is how many log rows are read per job. Most rows are run
// results, so this reaches back about two months of a daily job.
const duplicatiLogPage = 60

func (DuplicatiProber) Run(ctx context.Context, c model.Sensor) Outcome {
	start := time.Now()
	base := strings.TrimRight(strings.TrimSpace(c.Target), "/")
	client := &http.Client{Transport: httpTransport(c.Options.Bool("insecure_skip_verify", false))}

	var auth string
	if tok := c.Options.Str("preauth_token", ""); tok != "" {
		auth = "PreAuth " + tok
	} else {
		var login map[string]any
		status, err := duplicatiCall(ctx, client, http.MethodPost, base+"/api/v1/auth/login", "",
			map[string]any{"Password": c.Options.Str("password", ""), "RememberMe": false}, &login)
		if err != nil {
			return Errf(time.Since(start), "could not reach Duplicati: %v", err)
		}
		if status == http.StatusUnauthorized {
			return Errf(time.Since(start), "Duplicati refused the password")
		}
		if status != http.StatusOK {
			return Errf(time.Since(start), "Duplicati sign-in answered HTTP %d", status)
		}
		token, _ := field(login, "AccessToken").(string)
		if token == "" {
			return Errf(time.Since(start), "Duplicati signed in but sent no access token")
		}
		auth = "Bearer " + token
	}

	var list []map[string]any
	status, err := duplicatiCall(ctx, client, http.MethodGet, base+"/api/v1/backups", auth, nil, &list)
	latency := time.Since(start)
	if err != nil {
		return Errf(latency, "could not read the backup jobs: %v", err)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return Errf(latency, "Duplicati refused the credentials (HTTP %d)", status)
	}
	if status != http.StatusOK {
		return Errf(latency, "Duplicati answered HTTP %d for the backup jobs", status)
	}

	jobs := duplicatiJobs(list)
	if want := strings.TrimSpace(c.Options.Str("job", "")); want != "" {
		var only []model.DuplicatiJob
		for _, j := range jobs {
			if strings.EqualFold(j.Name, want) || j.JobID == want {
				only = append(only, j)
			}
		}
		if len(only) == 0 {
			return Errf(latency, "no backup job named %q on this server", want)
		}
		jobs = only
	}
	if len(jobs) == 0 {
		return Errf(latency, "this Duplicati server has no backup jobs")
	}

	// The history. A log that cannot be read costs the history, not the verdict.
	seen, _ := ctx.Value(duplicatiSeenKey{}).(map[string]model.DuplicatiRun)
	var runs []model.DuplicatiRun
	latest := map[string]model.DuplicatiRun{}
	for _, j := range jobs {
		// The job's metadata and its log's EndTime are written moments apart.
		if known, ok := seen[j.JobID]; ok && j.LastFinished != nil && !j.LastFinished.After(known.Finished.Add(2*time.Minute)) {
			latest[j.JobID] = known
			continue
		}
		var rows []map[string]any
		u := fmt.Sprintf("%s/api/v1/backup/%s/log?pagesize=%d", base, url.PathEscape(j.JobID), duplicatiLogPage)
		if st, err := duplicatiCall(ctx, client, http.MethodGet, u, auth, nil, &rows); err != nil || st != http.StatusOK {
			continue
		}
		for _, row := range rows {
			if r, ok := parseDuplicatiLogRow(j.JobID, row); ok {
				runs = append(runs, r)
				if r.Finished.After(latest[j.JobID].Finished) {
					latest[j.JobID] = r
				}
			}
		}
	}

	serverError := false
	if c.Options.Bool("server_errors", true) {
		var state map[string]any
		if st, err := duplicatiCall(ctx, client, http.MethodGet, base+"/api/v1/serverstate", auth, nil, &state); err == nil && st == http.StatusOK {
			serverError, _ = field(state, "HasError").(bool)
		}
	}

	now := time.Now().UTC()
	maxAge := time.Duration(c.Options.Int("max_age", 0)) * time.Hour
	for i := range jobs {
		r, ok := latest[jobs[i].JobID]
		judgeDuplicatiJob(&jobs[i], r, ok, maxAge, now)
	}
	out := judgeDuplicati(jobs, serverError, now, latency)
	out.Duplicati = &DuplicatiReport{Jobs: jobs, Runs: runs}
	return out
}

// judgeDuplicatiJob sets a job's state. last is its newest run from the log
// when one was read this time.
func judgeDuplicatiJob(j *model.DuplicatiJob, last model.DuplicatiRun, haveLast bool, maxAge time.Duration, now time.Time) {
	j.UpdatedAt = now
	if haveLast {
		if j.SourceSize == 0 {
			j.SourceSize = last.ExaminedSize
		}
		if j.SourceFiles == 0 {
			j.SourceFiles = last.ExaminedFiles
		}
		if j.StoredSize == 0 {
			j.StoredSize = last.StoredSize
		}
		if j.Versions == 0 {
			j.Versions = last.Versions
		}
		if j.DurationSec == 0 {
			j.DurationSec = last.DurationSec
		}
	}
	limit := maxAge
	if limit == 0 {
		if every := parseDuplicatiRepeat(j.Schedule); every > 0 {
			limit = every + max(2*time.Hour, every/10)
		}
	}
	if limit > 0 {
		j.MaxAgeHours = math.Round(limit.Hours()*10) / 10
	}

	switch {
	case j.LastFinished == nil:
		j.State, j.Problem = model.DuplicatiNever, "has never finished a backup"
	case haveLast && (last.Result == "Error" || last.Result == "Fatal"):
		j.State, j.Problem = model.DuplicatiFailed, "last run failed"
		if text := firstMessage(last.Messages, "error"); text != "" {
			j.Problem += ": " + text
		} else if j.LastError != "" {
			j.Problem += ": " + clipN(j.LastError, 200)
		}
	case !haveLast && j.LastErrorAt != nil && j.LastErrorAt.After(*j.LastFinished):
		j.State, j.Problem = model.DuplicatiFailed, "last run failed"
		if j.LastError != "" {
			j.Problem += ": " + clipN(j.LastError, 200)
		}
	case limit > 0 && now.Sub(*j.LastFinished) > limit:
		j.State, j.Problem = model.DuplicatiOverdue, "overdue, last backup "+roundAge(now.Sub(*j.LastFinished))+" ago"
	case haveLast && last.Result == "Warning":
		j.State, j.Problem = model.DuplicatiWarning, ""
		if text := firstMessage(last.Messages, "warning"); text != "" {
			j.Problem = "warning: " + text
		}
	case limit == 0:
		j.State, j.Problem = model.DuplicatiManual, ""
	default:
		j.State, j.Problem = model.DuplicatiOK, ""
	}
}

// judgeDuplicati turns the jobs' states into the sensor's verdict.
func judgeDuplicati(jobs []model.DuplicatiJob, serverError bool, now time.Time, latency time.Duration) Outcome {
	var problems []string
	warnings := 0
	for _, j := range jobs {
		switch j.State {
		case model.DuplicatiNever, model.DuplicatiFailed, model.DuplicatiOverdue:
			problems = append(problems, fmt.Sprintf("%q %s", j.Name, j.Problem))
		case model.DuplicatiWarning:
			warnings++
		}
	}
	if serverError && len(problems) == 0 {
		problems = append(problems, "Duplicati reports an error; see its log and notifications")
	}
	if len(problems) > 0 {
		return Outcome{Success: false, Latency: latency, Message: strings.Join(problems, "; "),
			Err: errors.New(problems[0])}
	}

	oldest := jobs[0]
	for _, j := range jobs[1:] {
		if j.LastFinished.Before(*oldest.LastFinished) {
			oldest = j
		}
	}
	var msg string
	if len(jobs) == 1 {
		msg = fmt.Sprintf("%q finished %s ago", oldest.Name, roundAge(now.Sub(*oldest.LastFinished)))
	} else {
		msg = fmt.Sprintf("%d jobs in order, the oldest run %s ago (%q)", len(jobs), roundAge(now.Sub(*oldest.LastFinished)), oldest.Name)
	}
	if warnings == 1 {
		msg += "; 1 with warnings"
	} else if warnings > 1 {
		msg += fmt.Sprintf("; %d with warnings", warnings)
	}
	return Outcome{Success: true, Latency: latency, Message: msg}
}

func roundAge(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%.0f h", d.Hours())
	default:
		return fmt.Sprintf("%.0f days", d.Hours()/24)
	}
}

// duplicatiJobs reads the job list. Keys are matched without regard to case,
// because the server's JSON casing is not documented and has changed before.
func duplicatiJobs(list []map[string]any) []model.DuplicatiJob {
	var out []model.DuplicatiJob
	for _, entry := range list {
		b, ok := field(entry, "Backup").(map[string]any)
		if !ok {
			continue
		}
		j := model.DuplicatiJob{JobID: fmt.Sprint(field(b, "ID")), Name: fmt.Sprint(field(b, "Name"))}
		if meta, ok := field(b, "Metadata").(map[string]any); ok {
			str := func(key string) string { s, _ := field(meta, key).(string); return s }
			for _, key := range []string{"LastBackupFinished", "LastSyncFinished"} {
				if t, ok := parseDuplicatiTime(str(key)); ok && (j.LastFinished == nil || t.After(*j.LastFinished)) {
					j.LastFinished = &t
				}
			}
			if t, ok := parseDuplicatiTime(str("LastBackupStarted")); ok {
				j.LastStarted = &t
			}
			if t, ok := parseDuplicatiTime(str("LastErrorDate")); ok {
				j.LastErrorAt = &t
			}
			j.LastError = str("LastErrorMessage")
			j.DurationSec = parseDuplicatiDuration(str("LastBackupDuration"))
			j.SourceSize = metaInt(meta, "SourceFilesSize")
			j.SourceFiles = metaInt(meta, "SourceFilesCount")
			j.StoredSize = metaInt(meta, "TargetFilesSize")
			j.Versions = metaInt(meta, "BackupListCount")
		}
		if sch, ok := field(entry, "Schedule").(map[string]any); ok {
			j.Schedule, _ = field(sch, "Repeat").(string)
			if raw, ok := field(sch, "Time").(string); ok {
				if t, ok := parseDuplicatiTime(raw); ok {
					j.NextRun = &t
				}
			}
		}
		out = append(out, j)
	}
	sort.SliceStable(out, func(i, k int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[k].Name) })
	return out
}

func metaInt(m map[string]any, key string) int64 {
	switch v := field(m, key).(type) {
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	case float64:
		return int64(v)
	}
	return 0
}

// parseDuplicatiLogRow reads one row of a job's log. Only backup results count:
// Duplicati logs a result for every operation, including the compact and the
// verification that run after a backup. The result itself is JSON in recent
// versions and "Key: value" lines in older ones; both are read.
func parseDuplicatiLogRow(jobID string, row map[string]any) (model.DuplicatiRun, bool) {
	typ, _ := field(row, "Type").(string)
	msg, _ := field(row, "Message").(string)
	if !strings.EqualFold(typ, "Result") || msg == "" {
		return model.DuplicatiRun{}, false
	}
	f := duplicatiResultFields(msg)
	if f == nil {
		return model.DuplicatiRun{}, false
	}
	if op := f["mainoperation"]; op != "" && !strings.EqualFold(op, "Backup") && op != "1" {
		return model.DuplicatiRun{}, false
	}
	if _, ok := f["examinedfiles"]; !ok {
		return model.DuplicatiRun{}, false
	}
	num := func(k string) int64 {
		n, _ := strconv.ParseFloat(strings.TrimSpace(f[strings.ToLower(k)]), 64)
		return int64(n)
	}
	r := model.DuplicatiRun{
		JobID:         jobID,
		Result:        duplicatiResultName(f["parsedresult"]),
		ExaminedFiles: num("ExaminedFiles"),
		ExaminedSize:  num("SizeOfExaminedFiles"),
		AddedFiles:    num("AddedFiles"),
		ModifiedFiles: num("ModifiedFiles"),
		DeletedFiles:  num("DeletedFiles"),
		UploadedSize:  num("BytesUploaded"),
		StoredSize:    num("KnownFileSize"),
		Versions:      num("BackupListCount"),
		Warnings:      num("WarningsActualLength"),
		Errors:        num("ErrorsActualLength"),
		DurationSec:   parseDuplicatiDuration(f["duration"]),
	}
	switch id := field(row, "ID").(type) {
	case float64:
		r.LogID = int64(id)
	case string:
		r.LogID, _ = strconv.ParseInt(id, 10, 64)
	}
	if t, ok := parseDuplicatiTime(f["begintime"]); ok {
		r.Started = t
	}
	if t, ok := parseDuplicatiTime(f["endtime"]); ok {
		r.Finished = t
	}
	if r.Finished.IsZero() {
		if ts, ok := field(row, "Timestamp").(float64); ok && ts > 1e9 {
			r.Finished = time.Unix(int64(ts), 0).UTC()
		}
	}
	if r.Started.IsZero() {
		r.Started = r.Finished.Add(-time.Duration(r.DurationSec * float64(time.Second)))
	}
	if r.Finished.IsZero() || r.LogID == 0 {
		return model.DuplicatiRun{}, false
	}
	r.Messages = duplicatiMessages(msg, row)
	if r.DurationSec == 0 && r.Finished.After(r.Started) {
		r.DurationSec = r.Finished.Sub(r.Started).Seconds()
	}
	return r, true
}

// duplicatiMaxMessages caps the warnings and the errors kept per run.
const duplicatiMaxMessages = 10

// duplicatiMessages reads a run's errors and warnings: the Errors and Warnings
// lists of a JSON result, the bracketed lists of the text form, and the log
// row's exception when the run died with one.
func duplicatiMessages(msg string, row map[string]any) []model.DuplicatiMessage {
	var errs, warns []string
	msg = strings.TrimSpace(msg)
	if strings.HasPrefix(msg, "{") {
		var m map[string]any
		if json.Unmarshal([]byte(msg), &m) == nil {
			errs, warns = stringList(field(m, "Errors")), stringList(field(m, "Warnings"))
		}
	} else {
		errs, warns = textList(msg, "Errors"), textList(msg, "Warnings")
	}
	if ex, _ := field(row, "Exception").(string); strings.TrimSpace(ex) != "" && len(errs) == 0 {
		first, _, _ := strings.Cut(strings.TrimSpace(ex), "\n")
		errs = append(errs, first)
	}
	var out []model.DuplicatiMessage
	add := func(level string, list []string) {
		for i, text := range list {
			if i == duplicatiMaxMessages {
				break
			}
			if text = cleanDuplicatiMessage(text); text != "" {
				out = append(out, model.DuplicatiMessage{Level: level, Text: text})
			}
		}
	}
	add("error", errs)
	add("warning", warns)
	return out
}

func stringList(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// textList reads "Name: [" ... "]" from the text form of a result.
func textList(msg, name string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(msg, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if !in {
			if line == name+": [" || strings.TrimRight(line, "\r") == name+": [" {
				in = true
			}
			continue
		}
		if trimmed == "]" {
			break
		}
		if trimmed = strings.TrimSuffix(trimmed, ","); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// duplicatiTag is the prefix Duplicati puts on a logged message:
// "2026-12-07 03:10:01 +01 - [Warning-Duplicati.Library.Main…-PathProcessingFailed]: ".
var duplicatiTag = regexp.MustCompile(`^(?:\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} [+-]\d{2,4} - )?\[(?:Warning|Error|Information|Retry|Profiling)-[^\]]*?([A-Za-z]+)\]:\s*`)

// cleanDuplicatiMessage keeps the message's own words and the last part of its
// tag, which names what went wrong: "PathProcessingFailed: Failed to process
// path: /data/x".
func cleanDuplicatiMessage(text string) string {
	text = strings.TrimSpace(text)
	if m := duplicatiTag.FindStringSubmatchIndex(text); m != nil {
		code := text[m[2]:m[3]]
		text = code + ": " + strings.TrimSpace(text[m[1]:])
	}
	return clipN(text, 500)
}

func firstMessage(list []model.DuplicatiMessage, level string) string {
	for _, m := range list {
		if m.Level == level {
			return clipN(m.Text, 200)
		}
	}
	return ""
}

func clipN(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// duplicatiResultName turns ParsedResult into its name; older servers wrote
// the enum's number.
func duplicatiResultName(v string) string {
	switch strings.TrimSpace(v) {
	case "0", "":
		return "Success"
	case "1":
		return "Warning"
	case "2":
		return "Error"
	case "3":
		return "Fatal"
	}
	return v
}

// duplicatiResultFields flattens a backup result into lower-case keys. The
// result's own fields win over the same names in its nested parts (the compact
// and test results carry a BeginTime of their own); BackendStatistics is the
// one nested part read on purpose.
func duplicatiResultFields(msg string) map[string]string {
	msg = strings.TrimSpace(msg)
	out := map[string]string{}
	if strings.HasPrefix(msg, "{") {
		var m map[string]any
		if err := json.Unmarshal([]byte(msg), &m); err != nil {
			return nil
		}
		if stats, ok := field(m, "BackendStatistics").(map[string]any); ok {
			for k, v := range stats {
				out[strings.ToLower(k)] = scalar(v)
			}
		}
		for k, v := range m {
			if s := scalar(v); s != "" || v == nil {
				out[strings.ToLower(k)] = s
			}
		}
		return out
	}
	// Older text form: "Key: value" lines, nested parts indented.
	topLevel := map[string]bool{}
	for _, line := range strings.Split(msg, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		indented := len(trimmed) < len(line)
		k, v, ok := strings.Cut(strings.TrimRight(trimmed, "\r"), ":")
		if !ok || strings.ContainsAny(k, " \t") {
			continue
		}
		key := strings.ToLower(k)
		v = strings.TrimSpace(v)
		switch {
		case !indented:
			out[key], topLevel[key] = v, true
		case !topLevel[key]:
			if _, seen := out[key]; !seen {
				out[key] = v
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

var epochInParens = regexp.MustCompile(`\((\d{9,11})\)\s*$`)

// parseDuplicatiTime accepts the forms the server has been seen to write,
// including the text log's "12/7/2026 3:00:00 AM (1796612400)".
func parseDuplicatiTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if m := epochInParens.FindStringSubmatch(raw); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return time.Unix(n, 0).UTC(), true
	}
	for _, layout := range []string{time.RFC3339Nano, "20060102T150405Z", "20060102T150405Z0700", "2006-01-02T15:04:05.9999999", "2006-01-02 15:04:05Z", "1/2/2006 3:04:05 PM"} {
		if t, err := time.Parse(layout, raw); err == nil {
			if t.Year() < 2000 {
				return time.Time{}, false // .NET's empty date, 0001-01-01
			}
			return t.UTC(), true
		}
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 1e9 {
		if n > 1e12 {
			return time.UnixMilli(n).UTC(), true
		}
		return time.Unix(n, 0).UTC(), true
	}
	return time.Time{}, false
}

// parseDuplicatiDuration reads a .NET TimeSpan, "01:02:03.4560000" or
// "1.02:03:04", into seconds.
func parseDuplicatiDuration(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	days := 0.0
	if d, rest, ok := strings.Cut(raw, "."); ok && strings.Count(rest, ":") == 2 && !strings.Contains(d, ":") {
		days, _ = strconv.ParseFloat(d, 64)
		raw = rest
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		f, _ := strconv.ParseFloat(raw, 64)
		return f
	}
	h, _ := strconv.ParseFloat(parts[0], 64)
	m, _ := strconv.ParseFloat(parts[1], 64)
	s, _ := strconv.ParseFloat(parts[2], 64)
	return days*86400 + h*3600 + m*60 + s
}

var repeatPart = regexp.MustCompile(`(\d+)\s*([smhDWMY])`)

// parseDuplicatiRepeat reads a schedule's repeat, such as "1D" or "1W" or
// "12h". m is minutes and M months, as in Duplicati.
func parseDuplicatiRepeat(raw string) time.Duration {
	var total time.Duration
	for _, m := range repeatPart.FindAllStringSubmatch(raw, -1) {
		n, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{
			"s": time.Second, "m": time.Minute, "h": time.Hour, "D": 24 * time.Hour,
			"W": 7 * 24 * time.Hour, "M": 30 * 24 * time.Hour, "Y": 365 * 24 * time.Hour,
		}[m[2]]
		total += time.Duration(n) * unit
	}
	return total
}

func field(m map[string]any, key string) any {
	if v, ok := m[key]; ok {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func duplicatiCall(ctx context.Context, client *http.Client, method, u, auth string, body, into any) (int, error) {
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(into); err != nil {
		return resp.StatusCode, fmt.Errorf("unexpected answer: %w", err)
	}
	return resp.StatusCode, nil
}
