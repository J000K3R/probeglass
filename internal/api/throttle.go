package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// sign-in throttling
// ---------------------------------------------------------------------------

// loginLimiter slows down guessing without needing external state.
//
// A key (a client address, an account) may fail max times within window.
// After that it is locked out, first for one window, and every further lockout
// doubles that up to maxLock: 1, 2, 4 … minutes for a client address. The
// lockouts are remembered for forgetAfter after the last failure, so a guesser
// who waits out one lock does not start from the bottom again. A correct
// credential clears the key.
//
// The map is swept of forgotten keys at most once per window, and it never
// holds more than maxKeys: a flood of made-up usernames or addresses evicts
// the keys that failed longest ago instead of growing without end.
type loginLimiter struct {
	mu          sync.Mutex
	attempts    map[string]*attemptRecord
	max         int
	window      time.Duration
	maxLock     time.Duration
	forgetAfter time.Duration
	maxKeys     int
	lastSweep   time.Time
	now         func() time.Time // replaced in tests
}

type attemptRecord struct {
	count   int       // failures in the current window
	first   time.Time // start of the current window
	last    time.Time // the most recent failure
	until   time.Time // locked until then
	strikes int       // lockouts so far; the next one lasts window << strikes
}

const (
	limiterForgetAfter = 24 * time.Hour
	limiterMaxKeys     = 10000
)

func newLoginLimiter(max int, window, maxLock time.Duration) *loginLimiter {
	return &loginLimiter{
		attempts:    map[string]*attemptRecord{},
		max:         max,
		window:      window,
		maxLock:     maxLock,
		forgetAfter: limiterForgetAfter,
		maxKeys:     limiterMaxKeys,
		now:         time.Now,
	}
}

// allowed reports whether a key may try again, and if not, for how long not.
func (l *loginLimiter) allowed(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.attempts[key]
	if !ok {
		return true, 0
	}
	now := l.now()
	if rec.until.After(now) {
		return false, rec.until.Sub(now)
	}
	return true, 0
}

// fail records a failed attempt and returns the lockout it started, if any.
func (l *loginLimiter) fail(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	rec, ok := l.attempts[key]
	if !ok {
		if len(l.attempts) >= l.maxKeys {
			l.evictOldest()
		}
		rec = &attemptRecord{first: now}
		l.attempts[key] = rec
	}
	if now.Sub(rec.first) > l.window {
		rec.count = 0
		rec.first = now
	}
	rec.count++
	rec.last = now
	if rec.count < l.max {
		return 0
	}
	lock := l.window << min(rec.strikes, 30)
	if lock > l.maxLock || lock <= 0 {
		lock = l.maxLock
	}
	rec.strikes++
	rec.count = 0
	rec.first = now
	rec.until = now.Add(lock)
	return lock
}

// succeed clears the key after a correct credential.
func (l *loginLimiter) succeed(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

// sweep drops keys that are neither locked nor recently failed. The caller
// holds the lock.
func (l *loginLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	l.lastSweep = now
	for key, rec := range l.attempts {
		if !rec.until.After(now) && now.Sub(rec.last) > l.forgetAfter {
			delete(l.attempts, key)
		}
	}
}

// evictOldest drops the key whose last failure is the oldest, preferring one
// that is not locked. The caller holds the lock.
func (l *loginLimiter) evictOldest() {
	now := l.now()
	var victim string
	var oldest time.Time
	victimLocked := true
	for key, rec := range l.attempts {
		locked := rec.until.After(now)
		if victim == "" || (victimLocked && !locked) ||
			(locked == victimLocked && rec.last.Before(oldest)) {
			victim, oldest, victimLocked = key, rec.last, locked
		}
	}
	delete(l.attempts, victim)
}

// size is the number of keys held, for tests.
func (l *loginLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.attempts)
}

// clientKey identifies a client for throttling: the address the connection
// came from, or, when trust_proxy is on, the address the proxy says it is
// forwarding for.
//
// Only the last entry of X-Forwarded-For is taken. A proxy appends the
// address it saw to whatever the client sent, so the last entry is the one
// the proxy wrote and the earlier ones are the client's own claim. Trusting
// the first entry would hand the rate limiter's key to whoever is guessing.
func (s *Server) clientKey(r *http.Request) string {
	if s.cfg != nil && s.cfg.TrustProxy {
		if ip := lastForwardedFor(r.Header.Values("X-Forwarded-For")); ip != "" {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// lastForwardedFor returns the last address in a set of X-Forwarded-For
// headers, or "" if it is not an IP address.
func lastForwardedFor(values []string) string {
	if len(values) == 0 {
		return ""
	}
	parts := strings.Split(values[len(values)-1], ",")
	candidate := strings.TrimSpace(parts[len(parts)-1])
	if ip := net.ParseIP(candidate); ip != nil {
		return ip.String()
	}
	return ""
}
