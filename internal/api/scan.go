package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/scan"
)

// handleScanNetwork looks at a private IPv4 range and returns the hosts that
// answered with sensors to suggest. It is an administrator's action — it dials
// addresses the caller chose — and the scan package refuses anything that is not
// a private, loopback or link-local range of at most 256 addresses.
func (s *Server) handleScanNetwork(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CIDR string        `json:"cidr"`
		SNMP model.Options `json:"snmp"`
		// Deep asks for the longer port list on hosts that look like servers.
		Deep bool `json:"deep"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if r.URL.Query().Get("stream") == "1" {
		s.streamScan(ctx, w, in.CIDR, in.SNMP, in.Deep)
		return
	}
	hosts, notes, err := scan.Scan(ctx, in.CIDR, in.SNMP, in.Deep)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": hosts, "notes": notes})
}

// handleScanNetworks offers the home network to fill into the scan dialog:
// the daemon's own LAN, the address the dashboard was opened on, or the DNS
// server the host handed down, never a Docker network.
func (s *Server) handleScanNetworks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"networks": scan.HomeNetworks(r.Host)})
}

// streamScan answers with one JSON object per line: {"progress": …} while
// the scan runs, then {"hosts": …, "notes": …} or {"error": "…"}. The scan
// dialog draws its progress bar from it; a scan of a /24 takes a while.
func (s *Server) streamScan(ctx context.Context, w http.ResponseWriter, cidr string, snmp model.Options, deep bool) {
	if _, err := scan.ValidateCIDR(cidr); err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	var mu sync.Mutex
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(v)
		_ = rc.Flush()
	}
	last := time.Time{}
	hosts, notes, err := scan.ScanWithProgress(ctx, cidr, snmp, deep, func(p scan.Progress) {
		// A line per address would be 256 lines in a second at the start;
		// four a second is enough for a bar.
		if p.Done < p.Total && p.Stage == "hosts" && time.Since(last) < 250*time.Millisecond {
			return
		}
		last = time.Now()
		send(map[string]any{"progress": p})
	})
	if err != nil {
		send(map[string]any{"error": err.Error()})
		return
	}
	send(map[string]any{"hosts": hosts, "notes": notes})
}
