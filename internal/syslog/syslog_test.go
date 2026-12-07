package syslog

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestParseUnderstandsBothFormats(t *testing.T) {
	cases := []struct {
		raw           string
		sev           int
		host, app, tx string
	}{
		{"<27>Dec  7 17:01:02 router kernel: eth0: link down", 3, "router", "kernel", "eth0: link down"},
		{"<30>Dec 17 17:01:02 nas sshd[812]: Accepted publickey for admin", 6, "nas", "sshd", "Accepted publickey for admin"},
		{"<11>1 2026-12-07T17:01:02.000Z fw.lan filterlog 123 - [meta seq=\"1\"] block in on igb0", 3, "fw.lan", "filterlog", "block in on igb0"},
		{"<14>1 2026-12-07T17:01:02Z switch - - - - port 3 up", 6, "switch", "", "port 3 up"},
		{"just some text", 5, "", "", "just some text"},
	}
	for _, c := range cases {
		m := Parse(c.raw)
		if m.Severity != c.sev || m.Host != c.host || m.App != c.app || m.Text != c.tx {
			t.Errorf("Parse(%q) = %+v; want sev %d host %q app %q text %q", c.raw, m, c.sev, c.host, c.app, c.tx)
		}
	}
}

func TestReceiverKeepsMessagesBySourceAndHost(t *testing.T) {
	r := New(nil)
	for i := 0; i < perSender+5; i++ {
		r.Add("10.0.0.1", "<30>Dec  7 17:01:02 router app: hello")
	}
	if got := len(r.Messages("10.0.0.1")); got != perSender {
		t.Fatalf("kept %d, want %d", got, perSender)
	}
	if got := len(r.Messages("ROUTER")); got != perSender {
		t.Fatalf("by host name: %d", got)
	}
	if r.Messages("10.0.0.2") != nil {
		t.Fatal("messages for a sender that sent nothing")
	}
}

func TestReceiverListensOnUDPAndTCP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := New(nil)
	if err := r.Start(ctx, "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	addr := r.Addr()
	u, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = u.Write([]byte("<27>Dec  7 17:01:02 box app: over udp"))
	u.Close()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("<27>Dec  7 17:01:02 box app: over tcp\n19 <27>octet counted!!"))
	c.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.Messages("box")) >= 2 && len(r.Messages("127.0.0.1")) >= 3 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("got %+v", r.Messages("127.0.0.1"))
}
