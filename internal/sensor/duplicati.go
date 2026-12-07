package sensor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
// The sensor is down when a job — every job, or the one named in "job" — has not
// finished a run for "max_age" hours (26 by default: a daily backup with some
// slack), has never finished one, or when the server says it has an error and
// "server_errors" is left on. The message names the job and how old its last run
// is, so the outage says which backup to look at.
type DuplicatiProber struct{}

func (DuplicatiProber) Type() model.SensorType { return model.SensorDuplicati }

func (DuplicatiProber) Validate(c model.Sensor) error {
	u, err := url.Parse(strings.TrimSpace(c.Target))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("the address must be a URL such as http://nas:8200")
	}
	if c.Options.Str("password", "") == "" && c.Options.Str("preauth_token", "") == "" {
		return errors.New("a password or a pre-authentication token is required")
	}
	if n := c.Options.Int("max_age", 26); n < 1 || n > 24*90 {
		return errors.New("max_age must be between 1 and 2160 hours")
	}
	return nil
}

func (DuplicatiProber) Run(ctx context.Context, c model.Sensor) Outcome {
	start := time.Now()
	base := strings.TrimRight(strings.TrimSpace(c.Target), "/")
	client := &http.Client{Transport: httpTransport(c.Options.Bool("insecure_skip_verify", false))}

	auth := ""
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
		var only []duplicatiJob
		for _, j := range jobs {
			if strings.EqualFold(j.Name, want) || j.ID == want {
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

	if c.Options.Bool("server_errors", true) {
		var state map[string]any
		if st, err := duplicatiCall(ctx, client, http.MethodGet, base+"/api/v1/serverstate", auth, nil, &state); err == nil && st == http.StatusOK {
			if b, _ := field(state, "HasError").(bool); b {
				return Errf(latency, "Duplicati reports an error; see its log and notifications")
			}
		}
	}
	return judgeDuplicati(jobs, time.Duration(c.Options.Int("max_age", 26))*time.Hour, time.Now(), latency)
}

type duplicatiJob struct {
	ID, Name string
	Finished time.Time // zero: never finished
}

// judgeDuplicati decides from the jobs' last finished runs.
func judgeDuplicati(jobs []duplicatiJob, maxAge time.Duration, now time.Time, latency time.Duration) Outcome {
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].Finished.Before(jobs[k].Finished) })
	oldest := jobs[0] // never-finished jobs sort first
	if oldest.Finished.IsZero() {
		return Errf(latency, "%q has never finished a backup", oldest.Name)
	}
	if age := now.Sub(oldest.Finished); age > maxAge {
		return Errf(latency, "%q last finished %s ago", oldest.Name, roundAge(age))
	}
	if len(jobs) == 1 {
		return Outcome{Success: true, Latency: latency,
			Message: fmt.Sprintf("%q finished %s ago", oldest.Name, roundAge(now.Sub(oldest.Finished)))}
	}
	return Outcome{Success: true, Latency: latency,
		Message: fmt.Sprintf("%d jobs, the oldest run %s ago (%q)", len(jobs), roundAge(now.Sub(oldest.Finished)), oldest.Name)}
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
func duplicatiJobs(list []map[string]any) []duplicatiJob {
	var out []duplicatiJob
	for _, entry := range list {
		b, ok := field(entry, "Backup").(map[string]any)
		if !ok {
			continue
		}
		j := duplicatiJob{ID: fmt.Sprint(field(b, "ID")), Name: fmt.Sprint(field(b, "Name"))}
		if meta, ok := field(b, "Metadata").(map[string]any); ok {
			for _, key := range []string{"LastBackupFinished", "LastSyncFinished"} {
				if raw, ok := field(meta, key).(string); ok {
					if t, ok := parseDuplicatiTime(raw); ok && t.After(j.Finished) {
						j.Finished = t
					}
				}
			}
		}
		out = append(out, j)
	}
	return out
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

// parseDuplicatiTime accepts the forms the server has been seen to write.
func parseDuplicatiTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, "20060102T150405Z", "2006-01-02T15:04:05", "2006-01-02 15:04:05Z", "1/2/2006 3:04:05 PM"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 1e9 {
		if n > 1e12 {
			return time.UnixMilli(n), true
		}
		return time.Unix(n, 0), true
	}
	return time.Time{}, false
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into); err != nil {
		return resp.StatusCode, fmt.Errorf("unexpected answer: %w", err)
	}
	return resp.StatusCode, nil
}
