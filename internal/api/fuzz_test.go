package api

import (
	"net"
	"testing"
)

// The forwarded-for header and the session cookie come from the client and
// decide who is counted and who is signed in.

func FuzzLastForwardedFor(f *testing.F) {
	f.Add("203.0.113.7, 10.0.0.1")
	f.Add("unknown, ,")
	f.Add("")
	f.Fuzz(func(t *testing.T, header string) {
		out := lastForwardedFor([]string{header})
		if out != "" && net.ParseIP(out) == nil {
			t.Fatalf("not an address: %q", out)
		}
	})
}

func FuzzVerifySession(f *testing.F) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	f.Add("")
	f.Add(sessionPrefix + "1.1.1.abc")
	f.Add(sessionPrefix + "....")
	f.Fuzz(func(t *testing.T, value string) {
		// A forged cookie must never verify.
		if _, _, ok := verifySession(secret, value); ok {
			t.Fatalf("an unsigned value was accepted: %q", value)
		}
		if _, ok := verifySigned(secret, value); ok {
			t.Fatalf("an unsigned value was accepted: %q", value)
		}
	})
}
