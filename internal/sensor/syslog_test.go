package sensor

import (
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/syslog"
)

func syslogSensor(opts model.Options) model.Sensor {
	return model.Sensor{Name: "router", Type: model.SensorSyslog, Target: "10.0.0.1", Interval: 60, Timeout: 5, Retries: 1, Options: opts}
}

func msg(at time.Time, sev int, text string) syslog.Message {
	return syslog.Message{Received: at, Source: "10.0.0.1", Severity: sev, Text: text}
}

func TestSyslogJudgement(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	cases := []struct {
		name string
		opts model.Options
		msgs []syslog.Message
		ok   bool
		want string
	}{
		{"quiet is fine", nil, nil, true, "no messages"},
		{"an error is down", nil, []syslog.Message{msg(ago(3), 3, "disk failure")}, false, "disk failure"},
		{"an old error has passed", nil, []syslog.Message{msg(ago(20), 3, "disk failure")}, true, ""},
		{"info is not a problem", nil, []syslog.Message{msg(ago(1), 6, "all good")}, true, "all good"},
		{"a pattern catches info", model.Options{"match": "link down"}, []syslog.Message{msg(ago(1), 6, "eth0: LINK DOWN")}, false, "LINK DOWN"},
		{"severity none ignores errors", model.Options{"severity": "none"}, []syslog.Message{msg(ago(1), 2, "crit thing")}, true, ""},
		{"recovery clears", model.Options{"match": "link down", "recover": "link up"},
			[]syslog.Message{msg(ago(5), 6, "link down"), msg(ago(2), 6, "link up")}, true, "link up"},
		{"silence is down", model.Options{"silence": 30}, []syslog.Message{msg(ago(45), 6, "hello")}, false, "no message for"},
		{"silence with nothing yet", model.Options{"silence": 30}, nil, false, "no message from"},
	}
	for _, c := range cases {
		out := judgeSyslog(syslogSensor(c.opts), true, c.msgs, now)
		if out.Success != c.ok || !strings.Contains(out.Message, c.want) {
			t.Errorf("%s: %+v", c.name, out)
		}
	}
	if out := judgeSyslog(syslogSensor(nil), false, nil, now); out.Success || !strings.Contains(out.Message, "PROBEGLASS_SYSLOG_LISTEN") {
		t.Errorf("receiver off: %+v", out)
	}
}

func TestSyslogValidation(t *testing.T) {
	good := syslogSensor(model.Options{"match": "fail(ed)?", "hold": 10})
	if err := Validate(good); err != nil {
		t.Fatalf("valid sensor refused: %v", err)
	}
	for _, bad := range []model.Sensor{
		func() model.Sensor { s := good; s.Target = ""; return s }(),
		func() model.Sensor { s := good; s.Target = "router:514"; return s }(),
		syslogSensor(model.Options{"match": "("}),
		syslogSensor(model.Options{"severity": "loud"}),
		syslogSensor(model.Options{"hold": 0}),
	} {
		if Validate(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	v6 := good
	v6.Target = "fd00::1"
	if err := Validate(v6); err != nil {
		t.Errorf("IPv6 sender refused: %v", err)
	}
}
