package sensor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// fakeDuplicati answers like a Duplicati 2.1 server, in camelCase.
func fakeDuplicati(t *testing.T, finished map[string]string, hasError bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Password != "secret" {
			http.Error(w, "Failed to log in", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "tok"})
	})
	authed := func(r *http.Request) bool {
		h := r.Header.Get("Authorization")
		return h == "Bearer tok" || h == "PreAuth preauth-token-123"
	}
	mux.HandleFunc("GET /api/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var out []any
		id := 1
		for name, at := range finished {
			meta := map[string]any{}
			if at != "" {
				meta["LastBackupFinished"] = at
			}
			out = append(out, map[string]any{
				"backup":   map[string]any{"id": id, "name": name, "metadata": meta},
				"schedule": map[string]any{"repeat": "1D", "time": "2026-12-08T03:00:00Z"},
			})
			id++
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /api/v1/serverstate", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"hasError": hasError})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func dupSensor(url string, opts model.Options) model.Sensor {
	return model.Sensor{Name: "backups", Type: model.SensorDuplicati, Target: url, Interval: 300, Timeout: 10, Retries: 1, Options: opts}
}

func TestDuplicatiJudgesTheOldestJob(t *testing.T) {
	now := time.Now().UTC()
	recent := now.Add(-3 * time.Hour).Format(time.RFC3339)
	old := now.Add(-50 * time.Hour).Format("20060102T150405Z")

	cases := []struct {
		name     string
		finished map[string]string
		opts     model.Options
		hasError bool
		ok       bool
		want     string
	}{
		{"all fresh", map[string]string{"Photos": recent, "Docs": recent}, model.Options{"password": "secret"}, false, true, "2 jobs"},
		{"one stale", map[string]string{"Photos": recent, "Docs": old}, model.Options{"password": "secret"}, false, false, `"Docs" overdue, last backup 2 days ago`},
		{"never ran", map[string]string{"New": ""}, model.Options{"password": "secret"}, false, false, "has never finished"},
		{"only the named job", map[string]string{"Photos": recent, "Docs": old}, model.Options{"password": "secret", "job": "photos"}, false, true, `"Photos" finished 3 h ago`},
		{"unknown job", map[string]string{"Photos": recent}, model.Options{"password": "secret", "job": "Music"}, false, false, "no backup job named"},
		{"wrong password", map[string]string{"Photos": recent}, model.Options{"password": "nope"}, false, false, "refused the password"},
		{"preauth token", map[string]string{"Photos": recent}, model.Options{"preauth_token": "preauth-token-123"}, false, true, "Photos"},
		{"server error", map[string]string{"Photos": recent}, model.Options{"password": "secret"}, true, false, "reports an error"},
		{"server error ignored", map[string]string{"Photos": recent}, model.Options{"password": "secret", "server_errors": false}, true, true, "Photos"},
		{"max age", map[string]string{"Docs": old}, model.Options{"password": "secret", "max_age": 72}, false, true, "Docs"},
	}
	for _, c := range cases {
		srv := fakeDuplicati(t, c.finished, c.hasError)
		out := DuplicatiProber{}.Run(context.Background(), dupSensor(srv.URL, c.opts))
		if out.Success != c.ok || !strings.Contains(out.Message, c.want) {
			t.Errorf("%s: %+v", c.name, out)
		}
	}
}

func TestDuplicatiValidation(t *testing.T) {
	if err := Validate(dupSensor("http://nas:8200", model.Options{"password": "x"})); err != nil {
		t.Fatalf("valid: %v", err)
	}
	for _, s := range []model.Sensor{
		dupSensor("nas:8200", model.Options{"password": "x"}),
		dupSensor("http://nas:8200", nil),
		dupSensor("http://nas:8200", model.Options{"password": "x", "max_age": -1}),
		dupSensor("http://nas:8200", model.Options{"password": "x", "max_age": 3000}),
	} {
		if Validate(s) == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

// fakeDuplicatiLog serves one job whose log holds the given rows.
func fakeDuplicatiLog(t *testing.T, finished time.Time, rows []map[string]any, logCalls *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]any{map[string]any{
			"Backup": map[string]any{"ID": "7", "Name": "MOS2 - OneDrive", "Metadata": map[string]any{
				"LastBackupFinished": finished.Format("20060102T150405Z"),
				"LastBackupDuration": "00:12:30.5000000",
				"SourceFilesSize":    "1073741824",
				"SourceFilesCount":   "1234",
				"TargetFilesSize":    "536870912",
				"BackupListCount":    "14",
			}},
			"Schedule": map[string]any{"Repeat": "1D"},
		}})
	})
	mux.HandleFunc("GET /api/v1/backup/7/log", func(w http.ResponseWriter, r *http.Request) {
		*logCalls++
		_ = json.NewEncoder(w).Encode(rows)
	})
	mux.HandleFunc("GET /api/v1/serverstate", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"HasError": false})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func jsonResult(t *testing.T, result string, end time.Time) string {
	t.Helper()
	buf, _ := json.Marshal(map[string]any{
		"MainOperation": "Backup", "ParsedResult": result,
		"BeginTime": end.Add(-10 * time.Minute).Format(time.RFC3339), "EndTime": end.Format(time.RFC3339),
		"Duration": "00:10:00", "ExaminedFiles": 1234, "SizeOfExaminedFiles": 1073741824,
		"AddedFiles": 3, "ModifiedFiles": 2, "DeletedFiles": 1, "WarningsActualLength": 0, "ErrorsActualLength": 0,
		"BackendStatistics": map[string]any{"BytesUploaded": 2048, "KnownFileSize": 536870912, "BackupListCount": 14},
		"CompactResults":    map[string]any{"BeginTime": "2001-01-01T00:00:00Z"},
		"Errors": func() []string {
			if result == "Error" {
				return []string{"2026-12-07 03:10:01 +01 - [Error-Duplicati.Library.Main.Operation.BackupHandler-FatalError]: Fatal error: disk full"}
			}
			return nil
		}(),
	})
	return string(buf)
}

func TestDuplicatiReadsHistory(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(-2 * time.Hour)
	text := "DeletedFiles: 0\nExaminedFiles: 1200\nSizeOfExaminedFiles: 1000\nMainOperation: Backup\n" +
		"ParsedResult: Warning\nEndTime: 12/6/2026 3:10:00 AM (" + strconv.FormatInt(end.Add(-24*time.Hour).Unix(), 10) + ")\n" +
		"BeginTime: 12/6/2026 3:00:00 AM (" + strconv.FormatInt(end.Add(-24*time.Hour-10*time.Minute).Unix(), 10) + ")\n" +
		"Duration: 00:10:00\nWarningsActualLength: 2\nBackendStatistics:\n    KnownFileSize: 500\n    BackupListCount: 13\n" +
		"CompactResults:\n    BeginTime: 1/1/2001 0:00:00 AM (978307200)\n"
	rows := []map[string]any{
		{"ID": 30, "Type": "Result", "Timestamp": end.Unix(), "Message": jsonResult(t, "Success", end)},
		{"ID": 29, "Type": "Result", "Message": `{"MainOperation":"Compact","ParsedResult":"Success"}`},
		{"ID": 20, "Type": "Result", "Message": text},
		{"ID": 19, "Type": "Information", "Message": "something else"},
	}
	calls := 0
	srv := fakeDuplicatiLog(t, end, rows, &calls)
	out := DuplicatiProber{}.Run(context.Background(), dupSensor(srv.URL, model.Options{"preauth_token": "x"}))
	if !out.Success || out.Duplicati == nil {
		t.Fatalf("%+v", out)
	}
	runs := out.Duplicati.Runs
	if len(runs) != 2 {
		t.Fatalf("want 2 backup runs, got %+v", runs)
	}
	r := runs[0]
	if r.LogID != 30 || r.Result != "Success" || r.ExaminedFiles != 1234 || r.UploadedSize != 2048 ||
		r.StoredSize != 536870912 || r.Versions != 14 || r.DurationSec != 600 || !r.Finished.Equal(end) {
		t.Errorf("json run: %+v", r)
	}
	old := runs[1]
	if old.Result != "Warning" || old.Warnings != 2 || old.StoredSize != 500 || old.Versions != 13 ||
		!old.Finished.Equal(end.Add(-24*time.Hour)) || old.Started.Year() < 2020 {
		t.Errorf("text run: %+v", old)
	}
	j := out.Duplicati.Jobs[0]
	if j.State != model.DuplicatiOK || j.Schedule != "1D" || j.MaxAgeHours != 26.4 || j.DurationSec != 750.5 ||
		j.SourceFiles != 1234 || j.Versions != 14 {
		t.Errorf("job: %+v", j)
	}

	// With the newest run already known the log is not read again, and that run
	// still counts.
	calls = 0
	ctx := WithDuplicatiSeen(context.Background(), map[string]model.DuplicatiRun{"7": {JobID: "7", Finished: end, Result: "Warning"}})
	out = DuplicatiProber{}.Run(ctx, dupSensor(srv.URL, model.Options{"preauth_token": "x"}))
	if calls != 0 || !out.Success || !strings.Contains(out.Message, "with warnings") {
		t.Errorf("calls %d, %+v", calls, out)
	}
}

func TestDuplicatiFailedRunIsDown(t *testing.T) {
	end := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	calls := 0
	srv := fakeDuplicatiLog(t, end, []map[string]any{
		{"ID": 5, "Type": "Result", "Message": jsonResult(t, "Error", end)},
	}, &calls)
	out := DuplicatiProber{}.Run(context.Background(), dupSensor(srv.URL, model.Options{"preauth_token": "x"}))
	if out.Success || !strings.Contains(out.Message, `"MOS2 - OneDrive" last run failed: FatalError: Fatal error: disk full`) ||
		out.Duplicati == nil || out.Duplicati.Jobs[0].State != model.DuplicatiFailed {
		t.Errorf("%+v", out)
	}
}

func TestDuplicatiParsers(t *testing.T) {
	for raw, want := range map[string]float64{"00:01:23.5000000": 83.5, "1.02:03:04": 93784, "": 0} {
		if got := parseDuplicatiDuration(raw); got != want {
			t.Errorf("duration %q = %v", raw, got)
		}
	}
	for raw, want := range map[string]time.Duration{"1D": 24 * time.Hour, "1W": 7 * 24 * time.Hour, "12h": 12 * time.Hour, "30m": 30 * time.Minute, "": 0} {
		if got := parseDuplicatiRepeat(raw); got != want {
			t.Errorf("repeat %q = %v", raw, got)
		}
	}
	if _, ok := parseDuplicatiTime("0001-01-01T00:00:00"); ok {
		t.Error("accepted the empty .NET date")
	}
}

func TestDuplicatiMessages(t *testing.T) {
	text := "ParsedResult: Warning\nWarnings: [\n    2026-12-06 03:05:00 +01 - [Warning-Duplicati.Library.Main.Operation.Backup.FileBlockProcessor.FileEntry-PathProcessingFailed]: Failed to process path: /data/a.db,\n    plain warning\n]\nErrors: []\n"
	got := duplicatiMessages(text, map[string]any{})
	if len(got) != 2 || got[0].Level != "warning" || got[0].Text != "PathProcessingFailed: Failed to process path: /data/a.db" || got[1].Text != "plain warning" {
		t.Errorf("text: %+v", got)
	}
	got = duplicatiMessages(`{"ParsedResult":"Fatal","Errors":[]}`, map[string]any{"Exception": "System.IO.IOException: The disk is full\n   at Duplicati..."})
	if len(got) != 1 || got[0].Level != "error" || got[0].Text != "System.IO.IOException: The disk is full" {
		t.Errorf("exception: %+v", got)
	}
}
