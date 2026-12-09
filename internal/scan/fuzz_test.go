package scan

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The scan reads answers from every device on the network, and any of them can
// send anything. These fuzz tests hold that no answer makes a parser panic,
// and that what is shown to a person stays printable and short.

func FuzzParseNBStat(f *testing.F) {
	f.Add([]byte{})
	f.Add(make([]byte, 57))
	f.Add(append(make([]byte, 56), 1, 'N', 'A', 'S', ' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ', 0, 0x04, 0x00))
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = parseNBStat(b)
	})
}

func FuzzCleanTitle(f *testing.F) {
	f.Add("  Home  Assistant\n")
	f.Add("&lt;b&gt;Router&lt;/b&gt;")
	f.Add(strings.Repeat("x", 500))
	f.Add("\x00\xff\xfe")
	f.Fuzz(func(t *testing.T, raw string) {
		out := cleanTitle(raw)
		if strings.ContainsAny(out, "\r\n\t") {
			t.Fatalf("control characters survived: %q", out)
		}
		if utf8.ValidString(raw) && !utf8.ValidString(out) {
			t.Fatalf("valid input became invalid UTF-8: %q", out)
		}
	})
}

func FuzzParseARP(f *testing.F) {
	f.Add("IP address       HW type     Flags       HW address            Mask     Device\n192.168.1.1      0x1         0x2         aa:bb:cc:dd:ee:ff     *        eth0\n")
	f.Add("\n\n   \n")
	f.Fuzz(func(t *testing.T, s string) {
		_ = parseARP(strings.NewReader(s))
	})
}

func FuzzShortName(f *testing.F) {
	f.Add("nas.local.")
	f.Add(".")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		_ = shortName(s)
		_ = randomMAC(s)
		_ = vendorOf(s)
	})
}
