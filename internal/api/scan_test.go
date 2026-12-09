package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestScanRefusesPublicRanges(t *testing.T) {
	h := newHarness(t)
	h.setup()

	for _, cidr := range []string{"", "8.8.8.0/24", "10.0.0.0/8"} {
		resp := h.do(http.MethodPost, "/api/scan", map[string]any{"cidr": cidr}, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("scan %q: status = %d, want 400", cidr, resp.StatusCode)
		}
		resp.Body.Close()
	}

	resp := h.do(http.MethodPost, "/api/scan", map[string]any{"cidr": "127.0.0.1/32"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback scan: status = %d, body = %s", resp.StatusCode, readBody(t, resp))
	}
	if body := readBody(t, resp); !strings.Contains(body, `"hosts"`) {
		t.Errorf("the scan answer has no hosts: %s", body)
	}
}

func TestScanStreamsProgressThenTheResult(t *testing.T) {
	h := newHarness(t)
	h.setup()

	resp := h.do(http.MethodPost, "/api/scan?stream=1", map[string]any{"cidr": "8.8.8.0/24"}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a public range with stream=1: status = %d, want 400 before any line", resp.StatusCode)
	}
	resp.Body.Close()

	resp = h.do(http.MethodPost, "/api/scan?stream=1", map[string]any{"cidr": "127.0.0.1/32"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback scan: status = %d, body = %s", resp.StatusCode, readBody(t, resp))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Errorf("Content-Type = %q", ct)
	}
	lines := strings.Split(strings.TrimSpace(readBody(t, resp)), "\n")
	if len(lines) < 2 {
		t.Fatalf("want progress lines and a result, got %q", lines)
	}
	if !strings.Contains(lines[0], `"progress"`) || !strings.Contains(lines[0], `"total":1`) {
		t.Errorf("first line is not progress: %s", lines[0])
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, `"hosts"`) {
		t.Errorf("last line is not the result: %s", last)
	}
}
