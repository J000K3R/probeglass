package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/bcrypt"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
	"github.com/j000k3r/probeglass/internal/totp"
)

const (
	sessionCookie = "probeglass_session"
	// sessionTTL is how long a dashboard login stays valid.
	sessionTTL = 30 * 24 * time.Hour
	// challengeTTL is how long the half-finished sign-in between the password and
	// the second factor stays valid. It has to be long enough to find a phone and
	// type six digits, and short enough that it is worthless later.
	challengeTTL = 2 * time.Minute
	// productionBcryptCost 12 is a good balance for a homelab box: strong enough
	// that a stolen hash is expensive to crack, fast enough to log in instantly.
	productionBcryptCost = 12
	// minPasswordLength is deliberately only a floor; the threat model is a
	// private network, not the public internet.
	minPasswordLength = 8
	// maxPasswordBytes is where bcrypt stops: it refuses anything longer.
	maxPasswordBytes = 72
	// maxUsernameLength is a sanity bound, not a security one.
	maxUsernameLength = 64

	// sessionPrefix and challengePrefix are what keep the two signed values from
	// being mistakable for one another. They are checked before the signature, so
	// a value can only ever be read as the kind of token it was minted as.
	//
	// The version prefix on the session also retires the pre-multi-user cookie
	// format, which carried no identity at all: it is now rejected with a plain
	// "sign in again", which is the correct outcome and the only one available.
	sessionPrefix   = "v2."
	challengePrefix = "c1."
)

// bcryptCost is what the program hashes with. It is a variable for exactly one
// reason, and that reason is the tests.
//
// Signing in, being created as a user and changing a password all pay this cost,
// and the suite does each of them dozens of times. At cost 12 that made the api
// package take six minutes on its own, every second of it hashing passwords that
// nobody is attacking — the cost buys nothing in a test, where the password is
// known to everyone reading the file. TestMain lowers it for the package.
//
// Two tests put the real cost back, and they are the exception that shows why this
// is not simply a test-only constant: they are about a client that disappears in
// the middle of a request, so there the hash has to still be running when the
// client walks away. Slowness is the thing they test rather than overhead they pay.
//
// Nothing in the program ever writes it.
var bcryptCost = productionBcryptCost

// dummyHash is what a password is compared against when the username does not
// exist.
//
// It exists for the timing, not for the answer: a missing account would otherwise
// return before bcrypt ran, and the difference between "no such user" and "wrong
// password" would be visible in a stopwatch to anyone who cared to look. It is
// generated once, on the first login with a name that does not exist, so the cost
// is not paid at every start.
var dummyHash = sync.OnceValues(func() (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte("probeglass no such user"), bcryptCost)
	return string(h), err
})

// ---------------------------------------------------------------------------
// who is asking
// ---------------------------------------------------------------------------

// principal is the identity a request is acting as, put into the request context
// by requireAuth so that no handler has to look it up a second time.
type principal struct {
	// User is the signed-in account. It is nil for the API key, which belongs to
	// no account: it is a script credential for the whole installation.
	User *model.User
	// ByKey records that the request was authenticated with the API key. It is
	// what ackAuthor reports as "api", and it is what exempts a write from the
	// Origin check, which only exists to protect an ambient cookie.
	ByKey bool
	// ReadKey is the read-only key the request presented, if that is how it was
	// authenticated. Such a principal is a viewer that may not write at all — not
	// even the preferences and the password a signed-in viewer may change, because
	// there is no person behind it whose preferences they would be.
	ReadKey *model.ReadKey
}

// Role is what the principal may do. The API key is an administrator: it is the
// same credential the Home Assistant integration and every script use, and it has
// always had full access. That is a deliberate decision and is written down in
// SECURITY.md rather than left implicit.
func (p principal) Role() model.Role {
	if p.ReadKey != nil {
		return model.RoleViewer
	}
	if p.User == nil {
		return model.RoleAdmin
	}
	return p.User.Role
}

// Name is how the principal is recorded as the actor in an incident note.
func (p principal) Name() string {
	if p.ReadKey != nil {
		return "key:" + p.ReadKey.Name
	}
	if p.User == nil {
		return "api"
	}
	return p.User.Username
}

// principalKey is the context key. An unexported struct type, so nothing outside
// this package can plant a principal in a context.
type principalKey struct{}

func withPrincipal(ctx context.Context, p principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// principalOf returns the principal requireAuth attached. The second result is
// false in a test that calls a handler directly rather than through the router.
func principalOf(r *http.Request) (principal, bool) {
	p, ok := r.Context().Value(principalKey{}).(principal)
	return p, ok
}

// ---------------------------------------------------------------------------
// the server-side auth state
// ---------------------------------------------------------------------------

// loadAuth establishes the session secret, the API key and the initial account.
func (s *Server) loadAuth(ctx context.Context) error {
	secret, err := s.store.EnsureSecret(ctx, model.SettingSessionSecret)
	if err != nil {
		return fmt.Errorf("session secret: %w", err)
	}
	rawSecret, err := hex.DecodeString(secret)
	if err != nil {
		return fmt.Errorf("session secret is not hex: %w", err)
	}

	s.authMu.Lock()
	s.sessionSecret = rawSecret
	s.apiKey = s.store.Setting(ctx, model.SettingAPIKey, "")
	s.authMu.Unlock()

	users, err := s.store.CountUsers(ctx)
	if err != nil {
		return fmt.Errorf("count users: %w", err)
	}
	if users == 0 && s.cfg.AdminPassword != "" {
		if err := s.bootstrapAdmin(ctx, s.cfg.AdminPassword); err != nil {
			return err
		}
		return nil
	}
	if users == 0 {
		s.log.Warn("no user account yet; open the web interface to create one")
	}
	return nil
}

// bootstrapAdmin creates the first account from PROBEGLASS_ADMIN_PASSWORD. It
// only ever runs on a database with no users at all, which is the same condition
// the setup screen checks, so it cannot add an administrator to a running
// installation.
func (s *Server) bootstrapAdmin(ctx context.Context, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return fmt.Errorf("PROBEGLASS_ADMIN_PASSWORD: %w", err)
	}
	u := &model.User{Username: "admin", PasswordHash: hash, Role: model.RoleAdmin}
	if err := s.store.CreateFirstUser(ctx, u); err != nil {
		if errors.Is(err, store.ErrSetupTaken) {
			// Another process won the race. Nothing to do and nothing wrong.
			return nil
		}
		return err
	}
	s.log.Info("administrator account created from PROBEGLASS_ADMIN_PASSWORD", "username", u.Username)
	return nil
}

func hashPassword(pw string) (string, error) {
	if len(pw) < minPasswordLength {
		return "", fmt.Errorf("password must be at least %d characters", minPasswordLength)
	}
	// bcrypt's own limit, and one of bytes: an umlaut counts twice.
	if len(pw) > maxPasswordBytes {
		return "", fmt.Errorf("password must be at most %d bytes (a letter such as ü counts as two)", maxPasswordBytes)
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// validUsername checks a name before it reaches the database. The rules are the
// ones people actually use in a login name; what is deliberately excluded is
// whitespace and control characters, because a username ends up in log lines, in
// incident notes and in an otpauth:// label, and all three are places where a
// stray newline is a problem rather than a curiosity.
func validUsername(name string) error {
	if name == "" {
		return errors.New("a username is required")
	}
	if len([]rune(name)) > maxUsernameLength {
		return fmt.Errorf("a username may be at most %d characters", maxUsernameLength)
	}
	for _, r := range name {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
		case strings.ContainsRune("._@+-", r):
		default:
			return errors.New("a username may contain letters, digits and . _ @ + - only")
		}
	}
	return nil
}

// setupRequired reports whether the installation still needs its first account.
//
// It asks the database rather than a cached flag. The cache would have to be
// invalidated by every path that creates or deletes a user, and being wrong in
// that direction means the public setup route stays open.
func (s *Server) setupRequired() bool {
	n, err := s.store.CountUsers(context.Background())
	if err != nil {
		// Unreadable means "assume an account exists": refusing the setup screen is
		// a nuisance, opening it on a running installation is a way in.
		return false
	}
	return n == 0
}

func (s *Server) secrets() (apiKey string, secret []byte) {
	s.authMu.RLock()
	defer s.authMu.RUnlock()
	return s.apiKey, s.sessionSecret
}

// ---------------------------------------------------------------------------
// signed values
// ---------------------------------------------------------------------------

func sign(key []byte, payload string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifySigned splits "<payload>.<signature>" and checks the signature. The split
// is at the last dot, because a payload may contain dots of its own.
func verifySigned(key []byte, value string) (string, bool) {
	i := strings.LastIndexByte(value, '.')
	if i < 0 {
		return "", false
	}
	payload, sig := value[:i], value[i+1:]
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	if !hmac.Equal(mac.Sum(nil), got) {
		return "", false
	}
	return payload, true
}

// signingKey derives a key for one purpose from the session secret.
//
// A challenge signed with the session secret itself would be a session, and the
// only thing standing between the two would be the prefix check. Deriving a
// separate key means the two are not interchangeable even if a later version
// gives them the same payload.
func signingKey(secret []byte, purpose string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("pg-" + purpose + "-v1"))
	return mac.Sum(nil)
}

// signSession builds a cookie value of the form
// "v2.<userID>.<tokenEpoch>.<expiryUnix>.<hmac>".
func signSession(secret []byte, userID, epoch int64, expiry time.Time) string {
	payload := fmt.Sprintf("%s%d.%d.%d", sessionPrefix, userID, epoch, expiry.Unix())
	return payload + "." + sign(secret, payload)
}

// verifySession checks a cookie value and returns the account and epoch it was
// issued for.
//
// A value that is not a session is refused by the prefix, before the signature is
// even considered. That is what makes a challenge token unusable here.
func verifySession(secret []byte, value string) (userID, epoch int64, ok bool) {
	if !strings.HasPrefix(value, sessionPrefix) {
		return 0, 0, false
	}
	payload, ok := verifySigned(secret, value)
	if !ok {
		return 0, 0, false
	}
	fields := strings.Split(strings.TrimPrefix(payload, sessionPrefix), ".")
	if len(fields) != 3 {
		return 0, 0, false
	}
	userID, err1 := strconv.ParseInt(fields[0], 10, 64)
	epoch, err2 := strconv.ParseInt(fields[1], 10, 64)
	expiry, err3 := strconv.ParseInt(fields[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || userID <= 0 {
		return 0, 0, false
	}
	if time.Now().After(time.Unix(expiry, 0)) {
		return 0, 0, false
	}
	return userID, epoch, true
}

// signChallenge mints the short-lived proof that a password was accepted, which
// the second-factor step trades for a session.
func (s *Server) signChallenge(userID int64) string {
	_, secret := s.secrets()
	payload := fmt.Sprintf("%s%d.%d", challengePrefix, userID, time.Now().Add(challengeTTL).Unix())
	return payload + "." + sign(signingKey(secret, "challenge"), payload)
}

// verifyChallenge checks a challenge and returns the account it belongs to.
func (s *Server) verifyChallenge(value string) (int64, bool) {
	if !strings.HasPrefix(value, challengePrefix) {
		return 0, false
	}
	_, secret := s.secrets()
	payload, ok := verifySigned(signingKey(secret, "challenge"), value)
	if !ok {
		return 0, false
	}
	fields := strings.Split(strings.TrimPrefix(payload, challengePrefix), ".")
	if len(fields) != 2 {
		return 0, false
	}
	userID, err1 := strconv.ParseInt(fields[0], 10, 64)
	expiry, err2 := strconv.ParseInt(fields[1], 10, 64)
	if err1 != nil || err2 != nil || userID <= 0 {
		return 0, false
	}
	if time.Now().After(time.Unix(expiry, 0)) {
		return 0, false
	}
	return userID, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, userID, epoch int64, expiry time.Time) {
	_, secret := s.secrets()
	// HttpOnly and SameSite are set, and Secure follows the connection; it is
	// left off on purpose for a homelab reached over plain HTTP.
	// codeql[go/cookie-secure-not-set]
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: explained above
		Name:     sessionCookie,
		Value:    signSession(secret, userID, epoch, expiry),
		Path:     "/",
		Expires:  expiry,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		// Secure follows the connection. A homelab install is commonly reached
		// over plain HTTP on a LAN, where a Secure cookie would simply never be
		// sent and nobody could sign in; behind a TLS proxy the header is set.
		Secure: requestIsHTTPS(r),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	// Same deliberate rule as above; the cookie is being expired, so it carries
	// no session either way.
	// codeql[go/cookie-secure-not-set]
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: explained above
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   requestIsHTTPS(r),
	})
}

// requestIsHTTPS reports whether the browser reached ProbeGlass over TLS,
// either directly or through a reverse proxy that says so. The header is read
// for the cookie's Secure flag only; it is not used to make a trust decision.
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// sessionUser resolves a session cookie to the account it belongs to.
//
// The account row is read on every request, and the token epoch in the cookie is
// compared with the one stored. That read is the whole reason a role change, a
// disable or a deletion takes effect on the next click instead of in thirty days.
// It is one indexed lookup in a local SQLite file, next to a bcrypt comparison or
// a network probe it is nothing.
//
// "No session" and "the database is not answering" are kept apart deliberately.
// Both used to come back as a plain false, which meant an unreadable database
// looked to the dashboard exactly like a signed-out browser: the operator was
// bounced to the login form and typed a password that could not possibly work,
// with nothing on screen saying the disk was the problem. The error travels up so
// that the request can fail as the server fault it is.
func (s *Server) sessionUser(r *http.Request) (*model.User, bool, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, false, nil
	}
	_, secret := s.secrets()
	userID, epoch, ok := verifySession(secret, c.Value)
	if !ok {
		return nil, false, nil
	}
	u, err := s.store.GetUser(r.Context(), userID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		// The account was deleted while the cookie was still out there. That is
		// not a failure of the installation, it is the deletion working.
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	if u.Disabled || u.TokenEpoch != epoch {
		return nil, false, nil
	}
	return &u, true, nil
}

// presentedKey is the key a request carries, in either of the two headers.
func presentedKey(r *http.Request) string {
	presented := r.Header.Get("X-API-Key")
	if presented == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			presented = strings.TrimPrefix(auth, "Bearer ")
		}
	}
	return strings.TrimSpace(presented)
}

// apiKeyValid reports whether the request carries the configured API key.
func (s *Server) apiKeyValid(r *http.Request) bool {
	key, _ := s.secrets()
	if key == "" {
		return false
	}
	presented := presentedKey(r)
	if presented == "" {
		return false
	}
	return hmac.Equal([]byte(presented), []byte(key))
}

// readKey returns the read-only key the request presented, if it is one that
// exists. The error is the store failing to answer.
func (s *Server) readKey(r *http.Request) (*model.ReadKey, error) {
	presented := presentedKey(r)
	if !strings.HasPrefix(presented, model.ReadKeyPrefix) {
		return nil, nil
	}
	k, err := s.store.ReadKeyBySecret(r.Context(), presented)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.store.TouchReadKey(r.Context(), k, time.Now()); err != nil {
		// Losing "last used" is not a reason to refuse a read.
		s.log.Warn("could not record a read-only key's use", "key", k.Name, "err", err)
	}
	return &k, nil
}

// authenticate resolves the request's identity, by API key first and cookie
// second. The error is the store failing to answer, which the caller must not
// mistake for a missing session.
func (s *Server) authenticate(r *http.Request) (principal, bool, error) {
	if s.apiKeyValid(r) {
		return principal{ByKey: true}, true, nil
	}
	if k, err := s.readKey(r); err != nil {
		return principal{}, false, err
	} else if k != nil {
		return principal{ByKey: true, ReadKey: k}, true, nil
	}
	u, ok, err := s.sessionUser(r)
	if err != nil {
		return principal{}, false, err
	}
	if !ok {
		return principal{}, false, nil
	}
	if err := s.store.TouchUserSeen(r.Context(), *u, time.Now()); err != nil {
		// "Last active" is a courtesy; it never costs anybody a request.
		s.log.Warn("could not record the account's activity", "user", u.ID, "err", err)
	}
	return principal{User: u}, true, nil
}

// requireAuth wraps a handler with authentication, an authorization floor and a
// cross-site request check for cookie-authenticated writes.
//
// min is the least role that may reach the handler. Everything is expressed as a
// comparison against the role order rather than as a list of allowed roles, so a
// new route is a one-word decision and a role added later does not silently gain
// access to routes nobody revisited.
func (s *Server) requireAuth(min model.Role, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok, err := s.authenticate(r)
		if err != nil {
			s.fail(w, err, http.StatusInternalServerError, "authentication could not be checked")
			return
		}
		if !ok {
			if s.setupRequired() {
				writeError(w, http.StatusConflict, "setup required")
				return
			}
			// A key that was presented and refused is worth a line: that is
			// what somebody trying keys looks like. A browser whose session
			// ran out is not, and it presents no key.
			if r.Header.Get("X-API-Key") != "" || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				s.audit(r, store.AuditEntry{Action: auditBadKey, Target: r.Pattern, Outcome: store.AuditFailed,
					Detail: "a key was presented that matches no key"})
			}
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if p.ReadKey != nil && isMutating(r.Method) {
			s.auditChange(w, r, p, http.StatusForbidden, "read-only key")
			writeError(w, http.StatusForbidden, "this is a read-only key; it cannot change anything")
			return
		}
		if p.Role().Rank() < min.Rank() {
			if isMutating(r.Method) {
				s.auditChange(w, r, p, http.StatusForbidden, "needs the "+string(min)+" role")
			}
			writeError(w, http.StatusForbidden,
				"this action needs the %s role; you are signed in as %s", min, p.Role())
			return
		}

		// A cookie is sent automatically by the browser, so writes must be
		// proven to originate from this dashboard. Strict SameSite already
		// blocks cross-site sends; this is the second lock on the door.
		if !p.ByKey && isMutating(r.Method) && !sameOrigin(r) {
			s.auditChange(w, r, p, http.StatusForbidden, "cross-site request")
			writeError(w, http.StatusForbidden, "cross-site request rejected")
			return
		}
		next(w, r.WithContext(withPrincipal(r.Context(), p)))
		// Every change is recorded with who made it and how it ended.
		if isMutating(r.Method) {
			s.auditChange(w, r, p, 0, "")
		}
	})
}

func isMutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// sameOrigin compares the Origin (or Referer) header against the Host header.
// Requests without either header (curl, scripts) are allowed through: they
// carry no ambient cookie and are already covered by the API key path.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		if ref := r.Header.Get("Referer"); ref != "" {
			if i := strings.Index(ref, "://"); i >= 0 {
				rest := ref[i+3:]
				if j := strings.IndexByte(rest, '/'); j >= 0 {
					origin = ref[:i+3] + rest[:j]
				} else {
					origin = ref
				}
			}
		}
	}
	if origin == "" {
		return true
	}
	host := r.Host
	// Compare scheme-less authorities, tolerating an http/https mismatch on
	// reverse-proxied setups where the browser sees TLS but the proxy strips it.
	trimmed := origin
	if i := strings.Index(trimmed, "://"); i >= 0 {
		trimmed = trimmed[i+3:]
	}
	return strings.EqualFold(trimmed, host)
}

// ---------------------------------------------------------------------------
// session and sign-in handlers
// ---------------------------------------------------------------------------

// sessionAccount is the signed-in user as the dashboard sees them. It is
// separate from model.User so that the response cannot accidentally grow a field
// nobody meant to publish.
type sessionAccount struct {
	ID       int64      `json:"id"`
	Username string     `json:"username"`
	Role     model.Role `json:"role"`
	// TOTPEnabled and RecoveryCodesLeft drive the Two-factor panel, which has to
	// know whether to offer enrolment or removal.
	TOTPEnabled       bool `json:"totp_enabled"`
	RecoveryCodesLeft int  `json:"recovery_codes_left"`
}

type sessionResponse struct {
	Authenticated bool   `json:"authenticated"`
	SetupRequired bool   `json:"setup_required"`
	Version       string `json:"version"`
	BaseURL       string `json:"base_url,omitempty"`
	// DocsURL is where the documentation for this build starts: the released one, or
	// the one being written for a build that is ahead of it.
	DocsURL         string            `json:"docs_url"`
	UI              map[string]string `json:"ui"`
	User            *sessionAccount   `json:"user,omitempty"`
	RetentionRaw    int               `json:"retention_raw_hours"`
	RetentionHourly int               `json:"retention_hourly_hours"`
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	// Unlike every other route, an unreadable store is not reported as an error
	// here. This is what the dashboard asks before it draws anything, and a 500
	// would leave it with a blank page and no way forward. Answering "not signed
	// in" at least gets the login form on screen, where the next attempt — a real
	// request against the same broken store — says what is actually wrong.
	p, authenticated, _ := s.authenticate(r)
	resp := sessionResponse{
		Authenticated: authenticated,
		SetupRequired: s.setupRequired(),
		Version:       model.Version,
		BaseURL:       s.cfg.BaseURL,
		DocsURL:       model.DocsURL(""),
		UI:            uiSettings(p.User),
	}
	if p.User != nil {
		left, err := s.store.CountRecoveryCodes(r.Context(), p.User.ID)
		if err != nil {
			left = 0
		}
		resp.User = &sessionAccount{
			ID:                p.User.ID,
			Username:          p.User.Username,
			Role:              p.User.Role,
			TOTPEnabled:       p.User.TOTPEnabled,
			RecoveryCodesLeft: left,
		}
	}
	raw, hourly := s.store.Retention()
	resp.RetentionRaw = int(raw.Hours())
	resp.RetentionHourly = int(hourly.Hours())
	writeJSON(w, http.StatusOK, resp)
}

// uiSettings renders the interface preferences. With no account behind the
// request — an API key, or nobody at all — it yields the defaults.
func uiSettings(u *model.User) map[string]string {
	prefs := model.DefaultPrefs()
	if u == nil {
		return prefs
	}
	for _, k := range model.PrefKeys {
		prefs[k] = u.Pref(k)
	}
	return prefs
}

// commitContext detaches a write from the client's connection, but not from
// time.
//
// Both callers hash a password with bcrypt first, which takes the better part of a
// second on a desktop and several on a small box, and a window that size is one an
// impatient reload lands in. Writing with r.Context() after that means the work is
// thrown away at the last moment: the password the user chose is not stored, nothing
// tells them so, and the next page load shows the form again as if they had
// never filled it in. That is a silent loss of the one piece of state they
// explicitly asked to set.
//
// Detaching keeps the outcome. The timeout keeps a stalled disk from pinning
// the connection open, and it is generous, because the write is a few bytes into
// a local SQLite file.
func commitContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if !s.setupRequired() {
		writeError(w, http.StatusConflict, "an account already exists")
		return
	}
	// Mode is the interface mode chosen on the step after the password. It is
	// optional so that a script driving /api/setup keeps working without knowing
	// about it; an omitted mode leaves the preference unwritten, and the dashboard
	// then reads the fallback, which shows everything.
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Mode     string `json:"mode"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if err := validUsername(in.Username); err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	if in.Mode != "" {
		valid := false
		for _, m := range allowedUIValues[model.PrefMode] {
			if m == in.Mode {
				valid = true
				break
			}
		}
		if !valid {
			writeError(w, http.StatusBadRequest, "invalid mode %q", in.Mode)
			return
		}
	}
	hash, err := hashPassword(in.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	// The password change itself is detached from the request, for the reason
	// spelled out on commitContext; the account creation happens inside the same
	// detached window because the two are one operation.
	ctx, cancel := commitContext(r)
	defer cancel()

	u := &model.User{Username: in.Username, PasswordHash: hash, Role: model.RoleAdmin}
	if err := s.store.CreateFirstUser(ctx, u); err != nil {
		if errors.Is(err, store.ErrSetupTaken) {
			writeError(w, http.StatusConflict, "an account already exists")
			return
		}
		if errors.Is(err, store.ErrUserExists) {
			writeError(w, http.StatusConflict, "that username is already taken")
			return
		}
		s.fail(w, err, http.StatusInternalServerError, "could not create the account")
		return
	}

	// The account exists, which is the thing the user asked for; everything below
	// is a courtesy and must not be able to turn a successful setup into a failed
	// one. Each failure is logged and otherwise ignored.
	if in.Mode != "" {
		if err := s.store.SetUserPref(ctx, u.ID, model.PrefMode, in.Mode); err != nil {
			s.log.Error("could not store the interface mode", "error", err)
		}
	}
	s.setSessionCookie(w, r, u.ID, u.TokenEpoch, time.Now().Add(sessionTTL))
	s.log.Info("first user account created", "username", u.Username)
	s.audit(r, store.AuditEntry{Actor: u.Username, UserID: &u.ID, Action: auditSetup, Outcome: store.AuditOK,
		Detail: "first administrator created"})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.setupRequired() {
		writeError(w, http.StatusConflict, "setup required")
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Two keys: where the attempt comes from, and which account it is for. The
	// account key is the name as typed, whether or not such an account exists,
	// so a lockout says nothing about which names are real.
	key := s.clientKey(r)
	accountKey := "user:" + strings.ToLower(strings.TrimSpace(in.Username))
	for _, check := range []struct {
		l *loginLimiter
		k string
	}{{s.logins, key}, {s.accountLogins, accountKey}} {
		if ok, wait := check.l.allowed(check.k); !ok {
			s.audit(r, store.AuditEntry{Actor: in.Username, Action: auditLogin, Outcome: store.AuditDenied,
				Detail: "locked out for " + wait.Round(time.Second).String()})
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests,
				"too many failed attempts, try again in %s", wait.Round(time.Second))
			return
		}
	}

	user, err := s.store.GetUserByName(r.Context(), in.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err, http.StatusInternalServerError, "could not look up the account")
		return
	}
	hash := user.PasswordHash
	if hash == "" {
		// No such account. Compare against the dummy hash anyway, so that the
		// answer takes as long as a wrong password does. If generating it failed
		// the comparison below returns immediately, which is a slightly faster
		// refusal and nothing worse.
		if dummy, err := dummyHash(); err == nil {
			hash = dummy
		}
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		s.audit(r, store.AuditEntry{Actor: in.Username, Action: auditLogin, Outcome: store.AuditFailed,
			Detail: "wrong username or password"})
		if lock := s.logins.fail(key); lock > 0 {
			s.log.Warn("login locked out after repeated failures", "client", key, "for", lock)
			s.audit(r, store.AuditEntry{Action: auditLockout, Target: "address " + key, Outcome: store.AuditDenied,
				Detail: "too many failed sign-ins from this address; locked for " + lock.String()})
		}
		if lock := s.accountLogins.fail(accountKey); lock > 0 {
			s.log.Warn("sign-ins to one account locked out after repeated failures",
				"username", in.Username, "client", key, "for", lock)
			s.audit(r, store.AuditEntry{Actor: in.Username, Action: auditLockout, Target: "account " + in.Username,
				Outcome: store.AuditDenied, Detail: "too many failed sign-ins to this account; locked for " + lock.String()})
		}
		// One message for both "no such user" and "wrong password": which of the
		// two it was is not something an unauthenticated caller needs to know.
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if user.Disabled {
		s.logins.fail(key)
		s.accountLogins.fail(accountKey)
		s.audit(r, store.AuditEntry{Actor: user.Username, UserID: &user.ID, Action: auditLogin,
			Outcome: store.AuditDenied, Detail: "the account is disabled"})
		writeError(w, http.StatusForbidden, "this account is disabled")
		return
	}

	s.logins.succeed(key)
	s.accountLogins.succeed(accountKey)

	if user.TOTPEnabled {
		s.audit(r, store.AuditEntry{Actor: user.Username, UserID: &user.ID, Action: auditLogin,
			Outcome: store.AuditOK, Detail: "password right; second factor asked for"})
		// The password is right, but it is only half of the credential. The
		// challenge says so, and expires on its own.
		writeJSON(w, http.StatusOK, map[string]any{
			"totp_required": true,
			"challenge":     s.signChallenge(user.ID),
		})
		return
	}

	s.recordLogin(r, user.ID)
	s.audit(r, store.AuditEntry{Actor: user.Username, UserID: &user.ID, Action: auditLogin,
		Outcome: store.AuditOK, Detail: "signed in"})
	s.setSessionCookie(w, r, user.ID, user.TokenEpoch, time.Now().Add(sessionTTL))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleLoginTOTP is the second step: it trades a challenge and a code for a
// session. The code may also be one of the account's recovery codes.
func (s *Server) handleLoginTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	userID, ok := s.verifyChallenge(in.Challenge)
	if !ok {
		writeError(w, http.StatusUnauthorized, "this sign-in attempt has expired; start again")
		return
	}

	// Throttled per account, not per client address: the challenge has already
	// proved that whoever holds it knows the password, so the thing being guessed
	// at is this account's six digits.
	key := "totp:" + strconv.FormatInt(userID, 10)
	if ok, wait := s.totpLogins.allowed(key); !ok {
		uid := userID
		s.audit(r, store.AuditEntry{UserID: &uid, Action: auditTOTP, Outcome: store.AuditDenied,
			Detail: "locked out for " + wait.Round(time.Second).String()})
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests,
			"too many failed attempts, try again in %s", wait.Round(time.Second))
		return
	}

	user, err := s.store.GetUser(r.Context(), userID)
	if err != nil || user.Disabled || !user.TOTPEnabled {
		writeError(w, http.StatusUnauthorized, "this sign-in attempt has expired; start again")
		return
	}

	now := time.Now()
	step, codeOK := totp.Verify(user.TOTPSecret, in.Code, now)
	// A code from a step this account has already spent is not a wrong code, it is
	// a replayed one, and the two have different fixes — so they get different
	// answers. Recognising it costs nothing: Verify has already done the work.
	// The store decides, not the account read above: two requests with one code can
	// both have read it before either was recorded.
	replayed := false
	if codeOK {
		fresh, err := s.store.RecordTOTPStep(r.Context(), user.ID, step)
		if err != nil {
			s.fail(w, err, http.StatusInternalServerError, "could not record the sign-in")
			return
		}
		replayed = !fresh
	}

	if !codeOK || replayed {
		used, err := s.store.ConsumeRecoveryCode(r.Context(), user.ID, in.Code, now)
		if err != nil {
			s.fail(w, err, http.StatusInternalServerError, "could not check the recovery code")
			return
		}
		if !used {
			s.audit(r, store.AuditEntry{Actor: user.Username, UserID: &user.ID, Action: auditTOTP,
				Outcome: store.AuditFailed, Detail: "wrong code"})
			if lock := s.totpLogins.fail(key); lock > 0 {
				s.log.Warn("second factor locked out after repeated wrong codes",
					"user", user.ID, "client", s.clientKey(r), "for", lock)
				s.audit(r, store.AuditEntry{Actor: user.Username, UserID: &user.ID, Action: auditLockout,
					Target: "second factor of " + user.Username, Outcome: store.AuditDenied,
					Detail: "too many wrong codes; locked for " + lock.String()})
			}
			if replayed {
				writeError(w, http.StatusUnauthorized,
					"that code has already been used; wait for the next one")
				return
			}
			writeError(w, http.StatusUnauthorized, "wrong code")
			return
		}
	}

	s.totpLogins.succeed(key)
	s.recordLogin(r, user.ID)
	s.audit(r, store.AuditEntry{Actor: user.Username, UserID: &user.ID, Action: auditTOTP,
		Outcome: store.AuditOK, Detail: "signed in with the second factor"})
	s.setSessionCookie(w, r, user.ID, user.TokenEpoch, time.Now().Add(sessionTTL))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if p, ok, err := s.authenticate(r); err == nil && ok && p.User != nil {
		s.audit(r, store.AuditEntry{Actor: p.User.Username, UserID: &p.User.ID, Action: auditLogout, Outcome: store.AuditOK})
	}
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// recordLogin stamps the last successful sign-in. It is a courtesy to whoever
// reads the user list, so a failure is logged and otherwise ignored.
func (s *Server) recordLogin(r *http.Request, userID int64) {
	if err := s.store.RecordUserLogin(context.WithoutCancel(r.Context()), userID, time.Now().UTC()); err != nil {
		s.log.Error("could not record the sign-in", "error", err, "user", userID)
	}
}

// ---------------------------------------------------------------------------
// the signed-in user's own credentials
// ---------------------------------------------------------------------------

// passwordChange is the body of PUT /api/password.
type passwordChange struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, ok := principalOf(r)
	if !ok || p.User == nil {
		// The API key has no password. Saying which credential is missing is more
		// useful than a bare refusal.
		writeError(w, http.StatusBadRequest, "the API key has no password to change")
		return
	}
	var in passwordChange
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(p.User.PasswordHash), []byte(in.Current)) != nil {
		writeError(w, http.StatusUnauthorized, "current password is wrong")
		return
	}
	newHash, err := hashPassword(in.New)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	// Detached from the request for the same reason as in handleSetup: the new
	// password has already been hashed, the user typed it, and abandoning the
	// write here would leave the old password in place while they believe it
	// was changed.
	ctx, cancel := commitContext(r)
	defer cancel()
	if err := s.store.SetUserPassword(ctx, p.User.ID, newHash); err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not store the password")
		return
	}
	// The write bumped this account's token epoch, so every session of it — this
	// one included — is now stale. Signing in again means re-issuing the cookie
	// under the new epoch, which is cheaper and quieter than making the user do
	// it. Only this account's sessions are affected: other people's are not.
	u, err := s.store.GetUser(ctx, p.User.ID)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not re-read the account")
		return
	}
	s.setSessionCookie(w, r, u.ID, u.TokenEpoch, time.Now().Add(sessionTTL))
	s.log.Info("password changed", "username", u.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRotateAPIKey(w http.ResponseWriter, r *http.Request) {
	key, err := store.NewToken(24)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not generate a key")
		return
	}
	if err := s.store.SetSetting(r.Context(), model.SettingAPIKey, key); err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not store the key")
		return
	}
	s.authMu.Lock()
	s.apiKey = key
	s.authMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"api_key": key})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteSetting(r.Context(), model.SettingAPIKey); err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not delete the key")
		return
	}
	s.authMu.Lock()
	s.apiKey = ""
	s.authMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
