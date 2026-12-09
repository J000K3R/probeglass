package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/config"
)

// fakeClock is a limiter clock the test moves by hand.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func limiterWithClock(max int, window, maxLock time.Duration) (*loginLimiter, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
	l := newLoginLimiter(max, window, maxLock)
	l.now = clock.now
	return l, clock
}

// failUntilLocked fails a key until it is locked and returns the lockout.
func failUntilLocked(t *testing.T, l *loginLimiter, key string) time.Duration {
	t.Helper()
	for i := 0; i < l.max; i++ {
		if lock := l.fail(key); lock > 0 {
			return lock
		}
	}
	t.Fatalf("%d failures did not lock %q", l.max, key)
	return 0
}

// TestLockoutsDoubleUpToTheCap is the point of the change: waiting out one
// lockout must not buy a guesser a fresh budget at the same price.
func TestLockoutsDoubleUpToTheCap(t *testing.T) {
	l, clock := limiterWithClock(5, time.Minute, time.Hour)
	want := []time.Duration{
		time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour,
	}
	for i, w := range want {
		if got := failUntilLocked(t, l, "10.0.0.9"); got != w {
			t.Fatalf("lockout %d lasted %s, want %s", i+1, got, w)
		}
		if ok, _ := l.allowed("10.0.0.9"); ok {
			t.Fatalf("lockout %d: the key is allowed right after being locked", i+1)
		}
		clock.advance(w + time.Second)
		if ok, _ := l.allowed("10.0.0.9"); !ok {
			t.Fatalf("lockout %d: the key is still locked after it ran out", i+1)
		}
	}
}

// TestFewFailuresNeverLock keeps the owner who mistypes from being punished:
// failures spread wider than the window never add up to a lockout.
func TestFewFailuresNeverLock(t *testing.T) {
	l, clock := limiterWithClock(5, time.Minute, time.Hour)
	for i := 0; i < 50; i++ {
		if lock := l.fail("owner"); lock > 0 {
			t.Fatalf("failure %d locked the key, spaced %s apart", i+1, 2*time.Minute)
		}
		clock.advance(2 * time.Minute)
	}
}

// TestACorrectCredentialClearsTheHistory: a success forgets the strikes too.
func TestACorrectCredentialClearsTheHistory(t *testing.T) {
	l, clock := limiterWithClock(5, time.Minute, time.Hour)
	failUntilLocked(t, l, "k")
	clock.advance(2 * time.Minute)
	l.succeed("k")
	if got := failUntilLocked(t, l, "k"); got != time.Minute {
		t.Fatalf("after a success the next lockout is %s, want the first one again", got)
	}
}

// TestStrikesAreForgottenAfterADay and the map is swept of old keys.
func TestStrikesAreForgottenAfterADay(t *testing.T) {
	l, clock := limiterWithClock(5, time.Minute, time.Hour)
	failUntilLocked(t, l, "old")
	failUntilLocked(t, l, "old") // still locked, but the strike count is what matters
	clock.advance(limiterForgetAfter + time.Hour)
	l.fail("someone-else") // triggers the sweep
	if l.size() != 1 {
		t.Fatalf("the limiter holds %d keys a day later, want only the new one", l.size())
	}
	if got := failUntilLocked(t, l, "old"); got != time.Minute {
		t.Fatalf("a day later the lockout is %s, want the first one again", got)
	}
}

// TestTheLimiterDoesNotGrowWithoutEnd: a flood of made-up keys evicts the
// oldest unlocked ones and leaves a locked key in place.
func TestTheLimiterDoesNotGrowWithoutEnd(t *testing.T) {
	l, clock := limiterWithClock(5, time.Minute, time.Hour)
	l.maxKeys = 100
	failUntilLocked(t, l, "locked")
	for i := 0; i < 1000; i++ {
		clock.advance(time.Millisecond)
		l.fail(fmt.Sprintf("spray-%d", i))
	}
	if l.size() > 100 {
		t.Fatalf("the limiter holds %d keys, want at most 100", l.size())
	}
	if ok, _ := l.allowed("locked"); ok {
		t.Fatal("the flood evicted a locked key and so lifted its lockout")
	}
}

// TestClientKeyTrustsTheProxyOnlyWhenTold covers the trust_proxy option: off,
// a forged header changes nothing; on, the last address (the one the proxy
// appended) counts, never the first (the one the client sent).
func TestClientKeyTrustsTheProxyOnlyWhenTold(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	req.RemoteAddr = "172.18.0.2:41234"
	req.Header.Add("X-Forwarded-For", "1.2.3.4, 192.168.1.50")

	cfg := config.Default()
	s := &Server{cfg: cfg}
	if got := s.clientKey(req); got != "172.18.0.2" {
		t.Errorf("without trust_proxy the key is %q, want the connection's address", got)
	}
	cfg.TrustProxy = true
	if got := s.clientKey(req); got != "192.168.1.50" {
		t.Errorf("with trust_proxy the key is %q, want the address the proxy appended", got)
	}
	req.Header.Set("X-Forwarded-For", "not-an-address")
	if got := s.clientKey(req); got != "172.18.0.2" {
		t.Errorf("a malformed header gives the key %q, want the connection's address", got)
	}
}

// TestOneAccountIsLockedFromEveryAddress: a guesser who changes address on
// every try is still stopped, because the account has its own count. The
// owner is told to wait, never whether the name exists.
func TestOneAccountIsLockedFromEveryAddress(t *testing.T) {
	h := newHarness(t)
	h.setup()
	h.server.cfg.TrustProxy = true

	try := func(i int, username, password string) int {
		resp := h.do(http.MethodPost, "/api/login",
			map[string]string{"username": username, "password": password},
			map[string]string{"X-Forwarded-For": fmt.Sprintf("10.1.%d.%d", i/250, i%250+1)})
		readBody(t, resp)
		return resp.StatusCode
	}
	for i := 0; i < 10; i++ {
		if code := try(i, testUser, "wrong-password"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d answered %d, want 401", i+1, code)
		}
	}
	if code := try(10, testUser, testPassword); code != http.StatusTooManyRequests {
		t.Fatalf("the right password from a fresh address during the lockout answered %d, want 429", code)
	}
	// A name that does not exist is counted and locked the same way.
	for i := 0; i < 10; i++ {
		try(100+i, "nobody-here", "x")
	}
	if code := try(120, "nobody-here", "x"); code != http.StatusTooManyRequests {
		t.Fatalf("a made-up name was not locked (%d), so a lockout would reveal real names", code)
	}
}
