package sensor

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// speedServer is a LibreSpeed (or, with cloudflare, a Cloudflare) look-alike.
type speedServer struct {
	*httptest.Server
	served, received atomic.Int64
}

type speedServerOptions struct {
	dir        string // where the endpoints are, "/backend/" by default
	cloudflare bool
	rate       int64 // bytes per second and download stream, 0 = as fast as it goes
	delay      time.Duration
	uploadCode int
	html       bool
}

func newSpeedServer(t *testing.T, o speedServerOptions) *speedServer {
	t.Helper()
	s := &speedServer{}
	if o.dir == "" {
		o.dir = "/backend/"
	}
	send := func(w http.ResponseWriter, r *http.Request, n int64) {
		if o.html {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html>hello</html>")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		chunk := make([]byte, 16<<10)
		start, sent := time.Now(), int64(0)
		for sent < n && r.Context().Err() == nil {
			k, err := w.Write(chunk[:min(n-sent, int64(len(chunk)))])
			sent += int64(k)
			s.served.Add(int64(k))
			if err != nil {
				return
			}
			if o.rate > 0 {
				w.(http.Flusher).Flush()
				time.Sleep(time.Until(start.Add(time.Duration(float64(sent) / float64(o.rate) * float64(time.Second)))))
			}
		}
	}
	receive := func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		s.received.Add(n)
		if n > 0 && o.uploadCode != 0 {
			w.WriteHeader(o.uploadCode)
			return
		}
		time.Sleep(o.delay)
	}
	mux := http.NewServeMux()
	if o.cloudflare {
		mux.HandleFunc("GET /__down", func(w http.ResponseWriter, r *http.Request) {
			n, err := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			send(w, r, n)
		})
		mux.HandleFunc("POST /__up", receive)
	} else {
		mux.HandleFunc(o.dir+"empty.php", receive)
		mux.HandleFunc(o.dir+"garbage.php", func(w http.ResponseWriter, r *http.Request) {
			n, _ := strconv.ParseInt(r.URL.Query().Get("ckSize"), 10, 64)
			send(w, r, n<<20)
		})
	}
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func speedSensor(target string, opts model.Options) model.Sensor {
	return model.Sensor{Name: "Internet", Type: model.SensorSpeedtest, Target: target,
		Interval: 21600, Timeout: 60, Retries: 1, Options: opts}
}

// One answer that has to be sent twice must not pass for an unsteady line.
func TestSpeedtestJitterIgnoresASingleLateAnswer(t *testing.T) {
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		if asked.Add(1) == 6 {
			time.Sleep(900 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)
	ping, jitter, err := speedtestPing(context.Background(), srv.Client(), speedtestServer{ping: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	// The mean of the differences would be about 200 ms.
	if ping > 100 || jitter > 100 {
		t.Errorf("one late answer in ten gives a ping of %v ms and a jitter of %v ms", ping, jitter)
	}
}

// One connection that hangs, as after lost packets, says little about the line as
// long as the other three keep it busy: neither in the small first round, which
// decides how much is sent, nor in the one that is measured.
func TestSpeedtestUploadSurvivesOneHangingStream(t *testing.T) {
	for name, hangs := range map[string]int64{"first round": 2, "measured round": 6} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if asked.Add(1) == hangs {
					time.Sleep(1800 * time.Millisecond)
				}
			}))
			t.Cleanup(srv.Close)
			rate, moved, err := speedtestUpload(context.Background(), srv.Client(),
				speedtestServer{upload: srv.URL}, 10*speedtestMB, 2*time.Second, 0)
			if err != nil {
				t.Fatal(err)
			}
			// The hanging stream alone would make it 2 Mbit/s, or 44 in the second round.
			if rate < 100 {
				t.Errorf("one hanging stream brings the upload down to %.1f Mbit/s", rate)
			}
			if moved > 10*speedtestMB {
				t.Errorf("moved %d bytes with a budget of 10 MB", moved)
			}
		})
	}
}

// The line is shared by all streams and lets 1 MB through per second.
func TestSpeedtestUploadReportsTheRealRate(t *testing.T) {
	var line sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 16<<10)
		for {
			n, err := io.ReadFull(r.Body, buf)
			line.Lock()
			time.Sleep(time.Duration(n) * time.Microsecond)
			line.Unlock()
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	rate, _, err := speedtestUpload(context.Background(), srv.Client(),
		speedtestServer{upload: srv.URL}, 2*speedtestMB, 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rate < 5 || rate > 8.5 {
		t.Errorf("measured %.1f Mbit/s on a line of 8", rate)
	}
}

func TestSpeedtestMeasuresAllThree(t *testing.T) {
	for _, dir := range []string{"/backend/", "/"} {
		srv := newSpeedServer(t, speedServerOptions{dir: dir})
		out := Test(context.Background(), speedSensor(srv.URL, model.Options{"download_mb": 4, "upload_mb": 2}))
		if !out.Success {
			t.Fatalf("%s: %s", dir, out.Message)
		}
		for _, key := range []string{"download", "upload", "ping", "data_mb"} {
			if out.Metrics[key] <= 0 {
				t.Errorf("%s: metric %s = %v, want more than 0", dir, key, out.Metrics[key])
			}
		}
		if _, ok := out.Metrics["jitter"]; !ok {
			t.Errorf("%s: no jitter", dir)
		}
		if ms := float64(out.Latency) / 1e6; math.Abs(ms-out.Metrics["ping"]) > 0.01 {
			t.Errorf("%s: latency %v ms is not the ping %v ms", dir, ms, out.Metrics["ping"])
		}
		for _, word := range []string{"down ", "up ", "ping "} {
			if !strings.Contains(out.Message, word) {
				t.Errorf("%s: message %q lacks %q", dir, out.Message, word)
			}
		}
		// The budgets are a promise about somebody's data volume.
		if got := out.Metrics["data_mb"]; got > 6 {
			t.Errorf("%s: moved %v MB with a budget of 6", dir, got)
		}
		if got := srv.received.Load(); got > 2*speedtestMB {
			t.Errorf("%s: uploaded %d bytes with a budget of 2 MB", dir, got)
		}
	}
}

// Cloudflare answers a request for 100 MB with 403, while up to 1000 MB may be set.
func TestSpeedtestSplitsLargeTransfers(t *testing.T) {
	const most = 60 * speedtestMB
	var served, received atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /__down", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
		if n > most {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
		chunk := make([]byte, 1<<20)
		for n > 0 {
			k := min(n, int64(len(chunk)))
			// Counted first: the client can have the last bytes, and be done, before
			// Write returns here.
			served.Add(k)
			if _, err := w.Write(chunk[:k]); err != nil {
				return
			}
			n -= k
		}
	})
	mux.HandleFunc("POST /__up", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > most {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		n, _ := io.Copy(io.Discard, r.Body)
		received.Add(n)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client, done := speedtestClient(false)
	defer done()

	const budget = 280 * speedtestMB // 70 for each stream
	target := cloudflareServer(srv.URL)
	if _, moved, err := speedtestDownload(context.Background(), client, target, budget, time.Minute); err != nil {
		t.Errorf("download: %v", err)
	} else if moved != budget || served.Load() != budget {
		t.Errorf("downloaded %d of %d bytes, the server sent %d", moved, int64(budget), served.Load())
	}
	if _, moved, err := speedtestUpload(context.Background(), client, target, budget, time.Minute, 0); err != nil {
		t.Errorf("upload: %v", err)
	} else if moved != budget || received.Load() != budget {
		t.Errorf("uploaded %d of %d bytes, the server got %d", moved, int64(budget), received.Load())
	}
}

func TestSpeedtestCloudflareEndpoints(t *testing.T) {
	srv := newSpeedServer(t, speedServerOptions{cloudflare: true})
	client, done := speedtestClient(false)
	defer done()
	cfg, err := speedtestOptions(model.Options{"download_mb": 3, "upload_mb": 1})
	if err != nil {
		t.Fatal(err)
	}
	out := runSpeedtest(context.Background(), client, cloudflareServer(srv.URL), cfg)
	if !out.Success {
		t.Fatal(out.Message)
	}
	if got := srv.served.Load(); got != 3*speedtestMB {
		t.Errorf("asked for %d bytes, want exactly 3 MB", got)
	}
	if got := srv.received.Load(); got != 1*speedtestMB {
		t.Errorf("uploaded %d bytes, want exactly 1 MB", got)
	}
}

// Four streams at 500 kB/s each are 16 Mbit/s, which is what must come out.
func TestSpeedtestReportsTheRealRate(t *testing.T) {
	srv := newSpeedServer(t, speedServerOptions{rate: 500_000})
	out := Test(context.Background(), speedSensor(srv.URL, model.Options{"download_mb": 2, "upload_mb": 0}))
	if !out.Success {
		t.Fatal(out.Message)
	}
	if got := out.Metrics["download"]; got < 13 || got > 19 {
		t.Errorf("download = %v Mbit/s, want about 16", got)
	}
	if _, ok := out.Metrics["upload"]; ok {
		t.Error("upload_mb 0 still measured an upload")
	}
	if srv.received.Load() != 0 {
		t.Error("upload_mb 0 still sent data")
	}
}

// A slow line ends its test when the time is up: with a figure, not a failure,
// and without fetching the rest of the budget.
func TestSpeedtestSlowLineIsCutOffNotFailed(t *testing.T) {
	srv := newSpeedServer(t, speedServerOptions{rate: 100_000})
	c := speedSensor(srv.URL, model.Options{"download_mb": 100, "upload_mb": 0})
	c.Timeout = 2
	start := time.Now()
	out := Test(context.Background(), c)
	if !out.Success {
		t.Fatal(out.Message)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("took %s, want about 0.8 s", took)
	}
	if got := out.Metrics["download"]; got < 2 || got > 4.5 {
		t.Errorf("download = %v Mbit/s, want about 3.2", got)
	}
}

func TestSpeedtestLimits(t *testing.T) {
	srv := newSpeedServer(t, speedServerOptions{delay: 5 * time.Millisecond})
	for _, tc := range []struct {
		name string
		opts model.Options
		want string // "" = no problem
	}{
		{"within", model.Options{"min_download": 0.01, "min_upload": 0.01, "max_ping": 5000}, ""},
		{"download", model.Options{"min_download": 1e6}, "download "},
		{"upload", model.Options{"min_upload": 1e6}, "upload "},
		{"ping", model.Options{"max_ping": 1}, "ping "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts["download_mb"], tc.opts["upload_mb"] = 1, 1
			out := Test(context.Background(), speedSensor(srv.URL, tc.opts))
			if out.Success != (tc.want == "") {
				t.Fatalf("success = %v: %s", out.Success, out.Message)
			}
			if tc.want != "" && (!strings.HasPrefix(out.Message, tc.want) || out.Err == nil) {
				t.Errorf("message = %q, err = %v", out.Message, out.Err)
			}
			// The reading that broke the limit is the one the chart must show.
			if out.Metrics["download"] <= 0 || out.Metrics["upload"] <= 0 || out.Metrics["ping"] <= 0 {
				t.Errorf("metrics are missing: %v", out.Metrics)
			}
		})
	}
}

func TestSpeedtestFailures(t *testing.T) {
	small := model.Options{"download_mb": 1, "upload_mb": 1}
	t.Run("no LibreSpeed there", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		out := Test(context.Background(), speedSensor(srv.URL, small))
		if out.Success || !strings.Contains(out.Message, "no LibreSpeed server") {
			t.Errorf("message = %q", out.Message)
		}
	})
	t.Run("a web page instead of data", func(t *testing.T) {
		out := Test(context.Background(), speedSensor(newSpeedServer(t, speedServerOptions{html: true}).URL, small))
		if out.Success || !strings.Contains(out.Message, "web page") {
			t.Errorf("message = %q", out.Message)
		}
	})
	t.Run("rate limited upload keeps the download", func(t *testing.T) {
		srv := newSpeedServer(t, speedServerOptions{uploadCode: http.StatusTooManyRequests})
		out := Test(context.Background(), speedSensor(srv.URL, small))
		if out.Success || !strings.Contains(out.Message, "limiting requests") {
			t.Errorf("message = %q", out.Message)
		}
		if out.Metrics["download"] <= 0 {
			t.Errorf("the download was thrown away: %v", out.Metrics)
		}
	})
	t.Run("nobody listening", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		if out := Test(context.Background(), speedSensor(srv.URL, small)); out.Success || out.Message == "" {
			t.Errorf("outcome = %+v", out)
		}
	})
}

// An address that redirects (http to https, usually) must not turn the upload
// into a GET.
func TestSpeedtestFollowsARedirectOnce(t *testing.T) {
	srv := newSpeedServer(t, speedServerOptions{})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+r.URL.RequestURI(), http.StatusMovedPermanently)
	}))
	defer front.Close()
	out := Test(context.Background(), speedSensor(front.URL, model.Options{"download_mb": 1, "upload_mb": 1}))
	if !out.Success {
		t.Fatal(out.Message)
	}
	if srv.received.Load() == 0 {
		t.Error("nothing was uploaded behind the redirect")
	}
}

func TestSpeedtestValidate(t *testing.T) {
	for _, tc := range []struct {
		target   string
		interval int
		opts     model.Options
		ok       bool
	}{
		{"cloudflare", 21600, nil, true},
		{"Cloudflare", 900, nil, true},
		{"https://speed.cloudflare.com/", 21600, nil, true},
		{"http://speedtest.lan:8080/speed", 21600, model.Options{"min_download": 80.5, "max_ping": 40}, true},
		{"cloudflare", 21600, model.Options{"upload_mb": 0}, true},
		{"", 21600, nil, false},
		{"speedtest.lan", 21600, nil, false},
		{"ftp://speedtest.lan", 21600, nil, false},
		{"http://speedtest.lan/?x=1", 21600, nil, false},
		{"cloudflare", 60, nil, false},
		{"cloudflare", 21600, model.Options{"download_mb": 1001}, false},
		{"cloudflare", 21600, model.Options{"download_mb": -1}, false},
		{"cloudflare", 21600, model.Options{"download_mb": 0.5}, false},
		{"cloudflare", 21600, model.Options{"download_mb": "lots"}, false},
		{"cloudflare", 21600, model.Options{"download_mb": 0, "upload_mb": 0}, false},
		{"cloudflare", 21600, model.Options{"download_mb": 0, "min_download": 5}, false},
		{"cloudflare", 21600, model.Options{"upload_mb": 0, "min_upload": 5}, false},
	} {
		c := speedSensor(tc.target, tc.opts)
		c.Interval = tc.interval
		if err := Validate(c); (err == nil) != tc.ok {
			t.Errorf("%q every %d s with %v: %v", tc.target, tc.interval, tc.opts, err)
		}
	}
}

func TestSpeedtestsTakeTurns(t *testing.T) {
	c := speedSensor("cloudflare", nil)
	done, err := SpeedtestTurn(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := SpeedtestTurn(ctx, c); err == nil {
		t.Error("a second test ran beside the first")
	}
	if other, err := SpeedtestTurn(ctx, model.Sensor{Type: model.SensorPing}); err != nil {
		t.Error("a ping had to wait for a speed test")
	} else {
		other()
	}
	done()
	again, err := SpeedtestTurn(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestServerTiming(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"cfReqDur;dur=12.5":           12500 * time.Microsecond,
		"cfL4;desc=x, cfReqDur;dur=3": 3 * time.Millisecond,
		"cfReqDur;dur=nonsense":       0,
		"other;dur=9":                 0,
		"":                            0,
	} {
		if got := serverTime(http.Header{"Server-Timing": {header}}); got != want {
			t.Errorf("%q = %s, want %s", header, got, want)
		}
	}
}
