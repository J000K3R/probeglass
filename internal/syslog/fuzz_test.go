package syslog

import "testing"

// Anyone who can reach the syslog port can send anything: no message may make
// the parser panic.
func FuzzParse(f *testing.F) {
	f.Add("<34>1 2003-10-11T22:14:15.003Z mymachine.example.com su - ID47 - 'su root' failed")
	f.Add("<13>Feb  5 17:32:18 10.0.0.99 myproc[10]: hello")
	f.Add("<999>")
	f.Add("<")
	f.Add("")
	f.Fuzz(func(t *testing.T, raw string) {
		_ = Parse(raw)
		_, _ = ParseSeverity(raw)
	})
}
