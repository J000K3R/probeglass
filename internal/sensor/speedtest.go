package sensor

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// SpeedtestProber measures a connection: download, upload and ping, over plain
// HTTP requests to a speed test server.
//
// The target is "cloudflare" for Cloudflare's public speed test, or the address
// of a LibreSpeed server, which may stand in the homelab itself.
//
// Options:
//
//	download_mb           data one test downloads at most, in MB (default 25, 0 = no download)
//	upload_mb             data one test uploads at most, in MB (default 10, 0 = no upload)
//	min_download          problem below this download, in Mbit/s
//	min_upload            problem below this upload, in Mbit/s
//	max_ping              problem above this ping, in milliseconds
//	insecure_skip_verify  accept any certificate, for a LibreSpeed server of your own
//
// A speed test is the one probe that costs something: it moves real data and
// fills the line while it does. So the data is bounded by the two budgets and
// not by a duration, a direction is cut off after ten seconds on a slow line,
// Validate refuses short intervals, only one test runs at a time (SpeedtestTurn)
// and the scheduler does not repeat a recent one after a restart.
type SpeedtestProber struct{}

const (
	speedtestCloudflare    = "cloudflare"
	speedtestCloudflareURL = "https://speed.cloudflare.com"

	speedtestMinInterval = 900 // seconds
	speedtestDownloadMB  = 25
	speedtestUploadMB    = 10
	speedtestMaxMB       = 1000

	speedtestStreams = 4
	speedtestPings   = 10
	speedtestMaxTime = 10 * time.Second // per direction
	speedtestWarmUp  = 128 << 10        // bytes per upload stream
	speedtestMB      = 1_000_000
	// Cloudflare refuses a request for 100 MB with 403, so more than this is
	// moved in several, one after the other on the same connection.
	speedtestRequest = 48 * libreSpeedChunk
	libreSpeedChunk  = 1 << 20 // what one ckSize unit stands for
)

// Type implements Prober.
func (SpeedtestProber) Type() model.SensorType { return model.SensorSpeedtest }

// Validate implements Prober.
func (SpeedtestProber) Validate(c model.Sensor) error {
	if _, err := speedtestBase(c.Target); err != nil {
		return err
	}
	if _, err := speedtestOptions(c.Options); err != nil {
		return err
	}
	if c.Interval > 0 && c.Interval < speedtestMinInterval {
		return errors.New("run a speed test at most every 15 minutes (interval 900 or more); every test moves real data")
	}
	return nil
}

// speedtestConfig is the options, read and checked.
type speedtestConfig struct {
	download, upload int64 // bytes
	// The limits; zero means none.
	minDownload, minUpload, maxPing float64
	insecure                        bool
}

func speedtestOptions(o model.Options) (speedtestConfig, error) {
	cfg := speedtestConfig{insecure: o.Bool("insecure_skip_verify", false)}
	number := func(key string, def, most float64) (float64, error) {
		n, has, err := optionFloat(o, key)
		if err != nil {
			return 0, err
		}
		if !has {
			return def, nil
		}
		if n < 0 || n > most || math.IsNaN(n) {
			return 0, fmt.Errorf("%s must be between 0 and %g", key, most)
		}
		return n, nil
	}
	down, err := number("download_mb", speedtestDownloadMB, speedtestMaxMB)
	if err != nil {
		return cfg, err
	}
	up, err := number("upload_mb", speedtestUploadMB, speedtestMaxMB)
	if err != nil {
		return cfg, err
	}
	for _, mb := range []float64{down, up} {
		if mb > 0 && mb < 1 {
			return cfg, errors.New("download_mb and upload_mb must be 0 or at least 1")
		}
	}
	cfg.download, cfg.upload = int64(down*speedtestMB), int64(up*speedtestMB)
	if cfg.minDownload, err = number("min_download", 0, 1e6); err != nil {
		return cfg, err
	}
	if cfg.minUpload, err = number("min_upload", 0, 1e6); err != nil {
		return cfg, err
	}
	if cfg.maxPing, err = number("max_ping", 0, 60_000); err != nil {
		return cfg, err
	}
	switch {
	case cfg.download == 0 && cfg.upload == 0:
		return cfg, errors.New("download_mb and upload_mb are both 0; a ping sensor measures the ping alone")
	case cfg.download == 0 && cfg.minDownload > 0:
		return cfg, errors.New("min_download needs a download: download_mb is 0")
	case cfg.upload == 0 && cfg.minUpload > 0:
		return cfg, errors.New("min_upload needs an upload: upload_mb is 0")
	}
	return cfg, nil
}

// speedtestBase turns the target into a base URL, or nil for Cloudflare.
func speedtestBase(target string) (*url.URL, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, errors.New(`target is required: "cloudflare", or the address of a LibreSpeed server`)
	}
	if strings.EqualFold(target, speedtestCloudflare) || strings.TrimRight(target, "/") == speedtestCloudflareURL {
		return nil, nil
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New(`target must be "cloudflare", or the address of a LibreSpeed server such as http://speedtest.lan`)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("target must be the server's address, without ? or #")
	}
	return u, nil
}

// speedtestTurn holds the one token a running speed test takes.
var speedtestTurn = make(chan struct{}, 1)

// SpeedtestTurn waits until no other speed test is running and returns the
// function that ends the turn. Two tests at once would share the line and both
// report half of it. Callers wait before they start the probe's timeout, so
// queueing is not mistaken for a slow connection. Other sensor types get their
// turn at once.
func SpeedtestTurn(ctx context.Context, c model.Sensor) (done func(), err error) {
	if c.Type != model.SensorSpeedtest {
		return func() {}, nil
	}
	select {
	case speedtestTurn <- struct{}{}:
		return func() { <-speedtestTurn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Run implements Prober.
func (SpeedtestProber) Run(ctx context.Context, c model.Sensor) Outcome {
	base, err := speedtestBase(c.Target)
	if err != nil {
		return Errf(0, "%v", err)
	}
	cfg, err := speedtestOptions(c.Options)
	if err != nil {
		return Errf(0, "%v", err)
	}

	client, closeClient := speedtestClient(cfg.insecure)
	defer closeClient()

	var srv speedtestServer
	if base == nil {
		srv = cloudflareServer(speedtestCloudflareURL)
	} else if srv, err = findLibreSpeed(ctx, client, base); err != nil {
		return Errf(0, "%s", describeRequestError(err))
	}
	return runSpeedtest(ctx, client, srv, cfg)
}

// runSpeedtest measures ping, download and upload, in that order, and judges
// them. What was measured before a failure is kept with it.
func runSpeedtest(ctx context.Context, client *http.Client, srv speedtestServer, cfg speedtestConfig) Outcome {
	ping, jitter, err := speedtestPing(ctx, client, srv)
	if err != nil {
		return Errf(0, "ping: %s", describeRequestError(err))
	}
	metrics := map[string]float64{"ping": roundTo(ping, 2), "jitter": roundTo(jitter, 2)}
	// The ping is this sensor's latency: it is what the long-term rollups keep.
	latency := time.Duration(ping * float64(time.Millisecond))

	// Both directions fit into the probe's timeout, whatever it is set to.
	limit := speedtestMaxTime
	if dl, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(dl)*2/5)
	}

	var facts, problems []string
	var moved int64
	fail := func(what string, err error) Outcome {
		out := Errf(latency, "%s: %s", what, describeRequestError(err))
		out.Metrics = metrics
		return out
	}
	if cfg.download > 0 {
		rate, n, err := speedtestDownload(ctx, client, srv, cfg.download, limit)
		moved += n
		metrics["data_mb"] = roundTo(float64(moved)/speedtestMB, 1)
		if err != nil {
			return fail("download", err)
		}
		metrics["download"] = roundTo(rate, 2)
		facts = append(facts, "down "+fmtNum(rate)+" Mbit/s")
		if rate < cfg.minDownload {
			problems = append(problems, fmt.Sprintf("download %s Mbit/s is below %s Mbit/s", fmtNum(rate), fmtNum(cfg.minDownload)))
		}
	}
	if cfg.upload > 0 {
		rate, n, err := speedtestUpload(ctx, client, srv, cfg.upload, limit, latency)
		moved += n
		metrics["data_mb"] = roundTo(float64(moved)/speedtestMB, 1)
		if err != nil {
			return fail("upload", err)
		}
		metrics["upload"] = roundTo(rate, 2)
		facts = append(facts, "up "+fmtNum(rate)+" Mbit/s")
		if rate < cfg.minUpload {
			problems = append(problems, fmt.Sprintf("upload %s Mbit/s is below %s Mbit/s", fmtNum(rate), fmtNum(cfg.minUpload)))
		}
	}
	facts = append(facts, "ping "+fmtNum(ping)+" ms")
	if cfg.maxPing > 0 && ping > cfg.maxPing {
		problems = append(problems, fmt.Sprintf("ping %s ms is above %s ms", fmtNum(ping), fmtNum(cfg.maxPing)))
	}

	summary := strings.Join(facts, " · ")
	if len(problems) > 0 {
		return Outcome{
			Success: false, Latency: latency, Metrics: metrics,
			Message: fmt.Sprintf("%s (%s)", strings.Join(problems, ", "), summary),
			Err:     errors.New(problems[0]),
		}
	}
	return Outcome{Success: true, Latency: latency, Message: summary, Metrics: metrics}
}

func roundTo(f float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(f*p) / p
}

// ---------------------------------------------------------------------------
// the servers
// ---------------------------------------------------------------------------

// speedtestServer is where the three kinds of request go.
type speedtestServer struct {
	ping     string
	download func(bytes int64) string
	upload   string
}

// cloudflareServer describes the endpoints behind speed.cloudflare.com, the ones
// Cloudflare's own open-source client uses.
func cloudflareServer(base string) speedtestServer {
	return speedtestServer{
		ping:     base + "/__down?bytes=0",
		download: func(n int64) string { return base + "/__down?bytes=" + strconv.FormatInt(n, 10) },
		upload:   base + "/__up",
	}
}

// findLibreSpeed looks for the LibreSpeed endpoints under an address: in
// backend/, where the usual installation and the container image have them, or
// directly there. The address that answered is used after any redirect, because
// a redirected upload would arrive as a GET without its data.
func findLibreSpeed(ctx context.Context, client *http.Client, base *url.URL) (speedtestServer, error) {
	root := strings.TrimRight(base.String(), "/")
	for _, dir := range []string{"/backend/", "/"} {
		final, _, err := speedtestGet(ctx, client, root+dir+"empty.php")
		var status speedtestStatus
		if errors.As(err, &status) && status == http.StatusNotFound {
			continue
		}
		if err != nil {
			return speedtestServer{}, err
		}
		final.RawQuery = ""
		at, ok := strings.CutSuffix(final.String(), "empty.php")
		if !ok {
			// Where to is not repeated: the other end chose it, and this sentence
			// goes out in alerts.
			return speedtestServer{}, errors.New("the server redirects to an address that is not a LibreSpeed server")
		}
		return speedtestServer{
			ping: at + "empty.php",
			download: func(n int64) string {
				return at + "garbage.php?ckSize=" + strconv.FormatInt((n+libreSpeedChunk-1)/libreSpeedChunk, 10)
			},
			upload: at + "empty.php",
		}, nil
	}
	return speedtestServer{}, errors.New("no LibreSpeed server at this address (neither backend/empty.php nor empty.php exists)")
}

// speedtestClient builds a client of its own per test. HTTP/2 is off because it
// would put all streams on one connection, and one connection is what a single
// lost packet slows down.
func speedtestClient(insecure bool) (*http.Client, func()) {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		Protocols:           protocols,
		DisableCompression:  true,
		MaxIdleConnsPerHost: speedtestStreams,
		TLSHandshakeTimeout: 10 * time.Second,
		ReadBufferSize:      64 << 10,
		WriteBufferSize:     64 << 10,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: insecure}, //nolint:gosec // opt-in, for a self-signed server at home
	}
	return &http.Client{Transport: tr}, tr.CloseIdleConnections
}

// speedtestStatus is an answer other than 200.
type speedtestStatus int

func (s speedtestStatus) Error() string {
	if s == http.StatusTooManyRequests {
		return "the speed test server is limiting requests (HTTP 429); test less often, with less data, or against a LibreSpeed server of your own"
	}
	return strings.TrimSpace(fmt.Sprintf("the speed test server answered HTTP %d %s", int(s), http.StatusText(int(s))))
}

func speedtestDo(ctx context.Context, client *http.Client, method, address string, body *speedtestBody) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ProbeGlass/"+model.Version)
	req.Header.Set("Cache-Control", "no-store")
	if body != nil {
		size := body.left
		req.Body = io.NopCloser(body)
		req.ContentLength = size
		// Lets the transport start over on a kept connection the server had closed.
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(&speedtestBody{left: size}), nil }
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
		_ = resp.Body.Close()
		return nil, speedtestStatus(resp.StatusCode)
	}
	return resp, nil
}

// speedtestGet makes one small request and reports the address that answered and
// how long the answer took, less the time the server says it spent on it.
func speedtestGet(ctx context.Context, client *http.Client, address string) (*url.URL, time.Duration, error) {
	start := time.Now()
	resp, err := speedtestDo(ctx, client, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, err
	}
	took := time.Since(start)
	_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
	_ = resp.Body.Close()
	if spent := serverTime(resp.Header); spent < took {
		took -= spent
	}
	return resp.Request.URL, took, nil
}

// serverTime reads Cloudflare's "Server-Timing: cfReqDur;dur=12.3".
func serverTime(h http.Header) time.Duration {
	for _, entry := range strings.Split(strings.Join(h.Values("Server-Timing"), ","), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(entry), ";")
		if !strings.EqualFold(name, "cfReqDur") {
			continue
		}
		for _, p := range strings.Split(params, ";") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(p), "dur="); ok {
				if ms, err := strconv.ParseFloat(v, 64); err == nil && ms > 0 && ms < 60_000 {
					return time.Duration(ms * float64(time.Millisecond))
				}
			}
		}
	}
	return 0
}

// ---------------------------------------------------------------------------
// the measurements
// ---------------------------------------------------------------------------

// speedtestPing is the median of ten small requests on an open connection, and
// the median difference between one and the next, both in milliseconds. Medians,
// because one packet sent twice takes a second longer and says nothing about how
// steady the line is.
func speedtestPing(ctx context.Context, client *http.Client, srv speedtestServer) (ping, jitter float64, err error) {
	// The first request pays for the connection and is not counted.
	if _, _, err := speedtestGet(ctx, client, srv.ping); err != nil {
		return 0, 0, err
	}
	var all, steps []float64
	for i := range speedtestPings {
		_, took, err := speedtestGet(ctx, client, srv.ping)
		if err != nil {
			return 0, 0, err
		}
		ms := float64(took) / float64(time.Millisecond)
		if i > 0 {
			steps = append(steps, math.Abs(ms-all[i-1]))
		}
		all = append(all, ms)
	}
	return median(all), median(steps), nil
}

func median(v []float64) float64 {
	slices.Sort(v)
	mid := len(v) / 2
	if len(v)%2 == 1 {
		return v[mid]
	}
	return (v[mid-1] + v[mid]) / 2
}

// speedtestMeter counts what all download streams receive together. The rate is
// taken from the moment a tenth of the data has arrived, when the connections
// have picked up speed, to the moment the first stream is done, after which the
// line is no longer full.
type speedtestMeter struct {
	mu                         sync.Mutex
	warm                       int64
	total, fromTotal, endTotal int64
	start, from, end           time.Time
}

func (m *speedtestMeter) add(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.total += int64(n)
	if m.from.IsZero() && m.total >= m.warm {
		m.from, m.fromTotal = time.Now(), m.total
	}
}

func (m *speedtestMeter) finish() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.end.IsZero() {
		m.end, m.endTotal = time.Now(), m.total
	}
}

// result is the rate in Mbit/s and every byte received.
func (m *speedtestMeter) result() (float64, int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// On a very slow line the time is up before the warm-up is over.
	if m.from.IsZero() || m.endTotal <= m.fromTotal || !m.end.After(m.from) {
		return mbits(m.endTotal, m.end.Sub(m.start)), m.total
	}
	return mbits(m.endTotal-m.fromTotal, m.end.Sub(m.from)), m.total
}

func mbits(bytes int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(bytes) * 8 / d.Seconds() / 1e6
}

// speedtestDownload fetches up to budget bytes over parallel connections, for no
// longer than limit, and returns Mbit/s and the bytes it cost.
func speedtestDownload(ctx context.Context, client *http.Client, srv speedtestServer, budget int64, limit time.Duration) (float64, int64, error) {
	timed, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	share := budget / speedtestStreams
	meter := &speedtestMeter{warm: budget / 10, start: time.Now()}
	err := eachStream(func() error {
		defer meter.finish()
		for left := share; left > 0; left -= speedtestRequest {
			if err := speedtestFetch(timed, client, srv, min(left, speedtestRequest), meter); err != nil {
				return err
			}
		}
		return nil
	}, cancel)

	rate, moved := meter.result()
	// Running out of the ten seconds is how a slow line ends its test, not a
	// failure, as long as something arrived.
	if err != nil && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && moved > 0 {
		err = nil
	}
	if err == nil && moved == 0 {
		err = errors.New("the server sent no data")
	}
	return rate, moved, err
}

// speedtestFetch makes one download request for size bytes and counts them as they
// arrive.
func speedtestFetch(ctx context.Context, client *http.Client, srv speedtestServer, size int64, meter *speedtestMeter) error {
	resp, err := speedtestDo(ctx, client, http.MethodGet, srv.download(size), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		return errors.New("the server answered with a web page instead of test data; is this a LibreSpeed server?")
	}
	buf := make([]byte, 64<<10)
	for left := size; left > 0; {
		n, err := resp.Body.Read(buf[:min(left, int64(len(buf)))])
		meter.add(n)
		left -= int64(n)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// speedtestUpload sends up to budget bytes over parallel connections. What a
// client has written is not yet what has arrived, so only whole requests count,
// from the first byte to the answer. A small first round opens the connections
// and says how much fits into limit.
func speedtestUpload(ctx context.Context, client *http.Client, srv speedtestServer, budget int64, limit, ping time.Duration) (float64, int64, error) {
	round := func(size int64) (rate float64, took time.Duration, err error) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var (
			mu   sync.Mutex
			done int64
		)
		start := time.Now()
		err = eachStream(func() error {
			for left := size; left > 0; left -= speedtestRequest {
				part := min(left, speedtestRequest)
				resp, err := speedtestDo(ctx, client, http.MethodPost, srv.upload, &speedtestBody{left: part})
				if err != nil {
					return err
				}
				_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
				_ = resp.Body.Close()

				took := time.Since(start)
				// The way there and back is not transfer time.
				if ping < took/2 {
					took -= ping
				}
				// Everything answered so far has arrived by now, so this is never
				// more than the line carries. The best of them is taken because the
				// last one is wrong when a single connection hangs: it then divides
				// by a wait during which the line was idle.
				mu.Lock()
				done += part
				rate = max(rate, mbits(done, took))
				mu.Unlock()
			}
			return nil
		}, cancel)
		return rate, time.Since(start), err
	}

	share := budget / speedtestStreams
	first := min(share, speedtestWarmUp)
	rate, took, err := round(first)
	if err != nil {
		return 0, 0, err
	}
	moved := first * speedtestStreams
	// A connection that hung in the first round has used up time and said nothing
	// about the line, so the round that is measured always gets some.
	left := max(limit-took, limit/4)
	fits := int64(rate * 1e6 / 8 * left.Seconds() * 0.8 / speedtestStreams)
	size := min(share-first, fits)
	if size < first/2 {
		return rate, moved, nil
	}
	if rate, _, err = round(size); err != nil {
		return 0, moved, err
	}
	return rate, moved + size*speedtestStreams, nil
}

// eachStream runs work on every connection at once and returns the first error,
// which stops the others.
func eachStream(work func() error, stop func()) error {
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
	)
	for range speedtestStreams {
		wg.Go(func() {
			if err := work(); err != nil {
				once.Do(func() {
					first = err
					stop()
				})
			}
		})
	}
	wg.Wait()
	return first
}

// speedtestNoise is random, so that nothing on the way can compress it.
var speedtestNoise = sync.OnceValue(func() []byte {
	b := make([]byte, 1<<20)
	for i := range b {
		b[i] = byte(rand.Uint32()) //nolint:gosec // filler, not a secret
	}
	return b
})

// speedtestBody is an upload of a given size.
type speedtestBody struct {
	left int64
	at   int
}

func (b *speedtestBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}
	noise := speedtestNoise()
	n := copy(p[:min(int64(len(p)), b.left)], noise[b.at:])
	b.at = (b.at + n) % len(noise)
	b.left -= int64(n)
	return n, nil
}
