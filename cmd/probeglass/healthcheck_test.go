package main

import (
	"strings"
	"testing"
)

// The health check has to ask where the daemon listens, not where the environment says.
func TestDaemonFlags(t *testing.T) {
	for _, tc := range []struct{ cmdline, config, listen string }{
		{"/usr/local/bin/probeglass serve --listen :8080", "", ":8080"},
		{"/usr/local/bin/probeglass -listen=:9000 -config /data/own.yaml", "/data/own.yaml", ":9000"},
		{"/sbin/docker-init -- /usr/local/bin/probeglass serve --listen :8080", "", ":8080"},
		{"/usr/local/bin/probeglass serve", "", ""},
		{"/usr/local/bin/probeglass", "", ""},
		{"/usr/local/bin/probeglass serve --unknown", "", ""},
		{"/sbin/init --listen :1", "", ""},
		{"", "", ""},
	} {
		config, over := daemonFlags([]byte(strings.ReplaceAll(tc.cmdline, " ", "\x00") + "\x00"))
		if config != tc.config || over.Listen != tc.listen {
			t.Errorf("%q: config %q and address %q, want %q and %q", tc.cmdline, config, over.Listen, tc.config, tc.listen)
		}
	}
}
