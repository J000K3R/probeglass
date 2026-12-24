package mos

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Get performs one authenticated GET against the MOS API and decodes the JSON
// response into out.
//
// address is the NAS as somebody typed it: a host, host:port, or either with an
// http:// or https:// prefix — https when the prefix says so, plain HTTP
// otherwise, which is what a NAS on the LAN usually answers. path is relative
// to the API root and starts with a slash ("/disks", "/mos/sensors"); query
// parameters belong to the caller and are appended as given. The token travels
// as a Bearer credential.
//
// Callers should give ctx a deadline — the scheduler and the Test button both
// do. Without one, Get falls back to 15 seconds so that a NAS which stopped
// answering cannot hang the caller forever.
func Get(ctx context.Context, address, token, path string, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	return get(ctx, &http.Client{}, apiBase(address)+path, token, out)
}

// apiBase turns an address into the root of the MOS API. It is the URL half of
// what Discover does inline: cleanAddress strips a scheme prefix and anything
// behind the first slash, and the scheme the prefix named is the scheme used.
func apiBase(address string) string {
	a := strings.TrimSpace(address)
	scheme := "http"
	if rest, ok := strings.CutPrefix(a, "https://"); ok {
		scheme, a = "https", rest
	} else if rest, ok := strings.CutPrefix(a, "http://"); ok {
		a = rest
	}
	a = cleanAddress(a)
	// A bare IPv6 target ("::1" rather than "[::1]") needs brackets to become a
	// legal URL host. One colon or fewer means a plain host or host:port, which
	// are already fine as they are.
	if !strings.HasPrefix(a, "[") && strings.Count(a, ":") > 1 {
		a = "[" + a + "]"
	}
	return scheme + "://" + a + "/api/v1"
}
