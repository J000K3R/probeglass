package sensor

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/syslog"
)

// SyslogProber judges the syslog messages a device sent instead of probing it.
//
// It runs on the sensor's interval like every other sensor, so outages, alerts,
// reminders and uptime work unchanged. Each run looks at what the receiver kept:
//
//   - A problem is a message at or above the "severity" threshold (err by default,
//     "none" switches it off), or one matching the "match" pattern.
//   - The sensor stays down for "hold" minutes after the last problem (15 by
//     default), or until a message matching "recover" arrives after it.
//   - With "silence" set, no message at all for that many minutes is a problem
//     too: the device, or its logging, has stopped.
//
// Target is the sender: its IP address, or the host name its messages carry.
type SyslogProber struct{}

// syslogSource is where the prober reads from; a test swaps it.
var syslogSource = syslog.Default

func (SyslogProber) Type() model.SensorType { return model.SensorSyslog }

func (SyslogProber) Validate(c model.Sensor) error {
	t := strings.TrimSpace(c.Target)
	if t == "" {
		return errors.New("the sender is required: its IP address or host name")
	}
	if strings.ContainsAny(t, "/ \t:") && !strings.Contains(t, "::") && strings.Count(t, ":") < 2 {
		return errors.New("the sender is an IP address or a host name, without a port or a path")
	}
	if sev := c.Options.Str("severity", "err"); sev != "none" {
		if _, ok := syslog.ParseSeverity(sev); !ok {
			return fmt.Errorf("unknown severity %q", sev)
		}
	}
	for _, key := range []string{"match", "recover"} {
		if p := c.Options.Str(key, ""); p != "" {
			if _, err := regexp.Compile("(?i)" + p); err != nil {
				return fmt.Errorf("%s is not a valid pattern: %v", key, err)
			}
		}
	}
	if n := c.Options.Int("hold", 15); n < 1 || n > 1440 {
		return errors.New("hold must be between 1 and 1440 minutes")
	}
	if n := c.Options.Int("silence", 0); n < 0 || n > 10080 {
		return errors.New("silence must be between 0 (off) and 10080 minutes")
	}
	return nil
}

func (SyslogProber) Run(_ context.Context, c model.Sensor) Outcome {
	return judgeSyslog(c, syslogSource.Listening(), syslogSource.Messages(c.Target), time.Now())
}

// judgeSyslog is the decision, apart from the receiver, so it can be tested with
// a list of messages and a clock.
func judgeSyslog(c model.Sensor, listening bool, msgs []syslog.Message, now time.Time) Outcome {
	if !listening {
		return Errf(0, "the syslog receiver is off; set PROBEGLASS_SYSLOG_LISTEN (for example :5514) and restart")
	}
	threshold := -1
	if sev, ok := syslog.ParseSeverity(c.Options.Str("severity", "err")); ok && c.Options.Str("severity", "err") != "none" {
		threshold = sev
	}
	var match, recover *regexp.Regexp
	if p := c.Options.Str("match", ""); p != "" {
		match, _ = regexp.Compile("(?i)" + p)
	}
	if p := c.Options.Str("recover", ""); p != "" {
		recover, _ = regexp.Compile("(?i)" + p)
	}
	hold := time.Duration(c.Options.Int("hold", 15)) * time.Minute
	silence := time.Duration(c.Options.Int("silence", 0)) * time.Minute

	var problem *syslog.Message
	var recovered bool
	for i := range msgs {
		m := msgs[i]
		isProblem := (threshold >= 0 && m.Severity <= threshold) || (match != nil && match.MatchString(m.Text))
		if recover != nil && recover.MatchString(m.Text) {
			recovered, problem = true, nil
			continue
		}
		if isProblem {
			problem, recovered = &m, false
		}
	}
	if problem != nil && !recovered && now.Sub(problem.Received) < hold {
		return Errf(0, "%s %s: %s", ago(now, problem.Received), syslog.SeverityName(problem.Severity), clip(problem.Text))
	}
	if len(msgs) == 0 {
		if silence > 0 {
			return Errf(0, "no message from %s yet", c.Target)
		}
		return Outcome{Success: true, Message: "no messages yet"}
	}
	last := msgs[len(msgs)-1]
	if silence > 0 && now.Sub(last.Received) > silence {
		return Errf(0, "no message for %s", ago(now, last.Received))
	}
	return Outcome{Success: true, Message: fmt.Sprintf("%s: %s", ago(now, last.Received), clip(last.Text))}
}

func ago(now, t time.Time) string {
	d := now.Sub(t).Round(time.Minute)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%.0f h ago", d.Hours())
	}
}

func clip(s string) string {
	if r := []rune(s); len(r) > 160 {
		return string(r[:157]) + "…"
	}
	return s
}
