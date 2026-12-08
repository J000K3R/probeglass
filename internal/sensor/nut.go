package sensor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// NUTProber asks a Network UPS Tools server (upsd, port 3493) how a UPS is doing:
// on mains or on battery, how full the battery is, how long it would last and
// how much load is on it.
//
// The target is a host, host:port, or NUT's own ups@host[:port]. Without a UPS
// name the first one upsd lists is used, which is the right one on the usual
// box with a single UPS.
//
// Options:
//
//	ups                name of the UPS on the server (overrides the ups@ in the target)
//	nut_user           upsd user, only when the server requires a login for reading
//	nut_password       its password
//	min_charge         problem below this battery charge, in percent (0 = off)
//	min_runtime        problem below this runtime, in minutes (0 = off)
//	ignore_on_battery  a power cut alone is no problem; low battery still is
type NUTProber struct{}

// Type implements Prober.
func (NUTProber) Type() model.SensorType { return model.SensorNUT }

// Validate implements Prober.
func (NUTProber) Validate(c model.Sensor) error {
	if _, _, err := nutTarget(c); err != nil {
		return err
	}
	if n := c.Options.Int("min_charge", 0); n < 0 || n > 100 {
		return errors.New("min_charge must be between 0 and 100")
	}
	if n := c.Options.Int("min_runtime", 0); n < 0 || n > 1440 {
		return errors.New("min_runtime must be between 0 and 1440 minutes")
	}
	if c.Options.Str("nut_user", "") != "" && c.Options.Str("nut_password", "") == "" {
		return errors.New("a NUT user needs a password")
	}
	return nil
}

// nutTarget splits the target into the UPS name (possibly empty) and the address.
func nutTarget(c model.Sensor) (ups, addr string, err error) {
	target := strings.TrimSpace(c.Target)
	if i := strings.LastIndex(target, "@"); i >= 0 {
		ups, target = target[:i], target[i+1:]
	}
	if o := c.Options.Str("ups", ""); o != "" {
		ups = o
	}
	if strings.ContainsAny(ups, " \t\r\n\"") {
		return "", "", errors.New("the UPS name must not contain spaces or quotes")
	}
	_, addr, err = hostPortDefault(target, "3493")
	return ups, addr, err
}

// Run implements Prober.
func (NUTProber) Run(ctx context.Context, c model.Sensor) Outcome {
	ups, addr, err := nutTarget(c)
	if err != nil {
		return Errf(0, "%v", err)
	}
	start := time.Now()
	vars, ups, err := nutRead(ctx, addr, ups, c.Options.Str("nut_user", ""), c.Options.Str("nut_password", ""))
	latency := time.Since(start)
	if err != nil {
		return Errf(latency, "%s", err)
	}
	return judgeNUT(ups, vars, latency,
		c.Options.Int("min_charge", 0), c.Options.Int("min_runtime", 0),
		c.Options.Bool("ignore_on_battery", false))
}

// nutRead connects, optionally logs in, finds the UPS and lists its variables.
func nutRead(ctx context.Context, addr, ups, user, pass string) (map[string]string, string, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, ups, errors.New(describeRequestError(err))
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	r := bufio.NewReaderSize(conn, 8192)
	cmd := func(line string) (string, error) {
		if _, err := fmt.Fprintf(conn, "%s\n", line); err != nil {
			return "", err
		}
		reply, err := r.ReadString('\n')
		return strings.TrimRight(reply, "\r\n"), err
	}
	defer fmt.Fprint(conn, "LOGOUT\n")

	if user != "" {
		for _, line := range []string{"USERNAME " + user, "PASSWORD " + pass} {
			reply, err := cmd(line)
			if err != nil {
				return nil, ups, fmt.Errorf("login: %s", describeRequestError(err))
			}
			if !strings.HasPrefix(reply, "OK") {
				return nil, ups, fmt.Errorf("login refused: %s", nutErr(reply))
			}
		}
	}

	if ups == "" {
		lines, err := nutList(conn, r, "UPS")
		if err != nil {
			return nil, ups, err
		}
		for _, l := range lines {
			if f := nutFields(l); len(f) >= 2 && f[0] == "UPS" {
				ups = f[1]
				break
			}
		}
		if ups == "" {
			return nil, ups, errors.New("the NUT server lists no UPS")
		}
	}

	lines, err := nutList(conn, r, "VAR "+ups)
	if err != nil {
		return nil, ups, err
	}
	vars := map[string]string{}
	for _, l := range lines {
		// VAR <ups> <name> "<value>"
		if f := nutFields(l); len(f) >= 4 && f[0] == "VAR" {
			vars[f[2]] = f[3]
		}
	}
	if len(vars) == 0 {
		return nil, ups, fmt.Errorf("UPS %q reported no values", ups)
	}
	return vars, ups, nil
}

// nutList sends LIST <what> and returns the lines between BEGIN and END.
func nutList(conn net.Conn, r *bufio.Reader, what string) ([]string, error) {
	if _, err := fmt.Fprintf(conn, "LIST %s\n", what); err != nil {
		return nil, errors.New(describeRequestError(err))
	}
	var out []string
	begun := false
	for i := 0; i < 2000; i++ {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("reading the NUT reply: %s", describeRequestError(err))
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "ERR "):
			return nil, errors.New(nutErr(line))
		case strings.HasPrefix(line, "BEGIN LIST"):
			begun = true
		case strings.HasPrefix(line, "END LIST"):
			return out, nil
		case begun:
			out = append(out, line)
		}
	}
	return nil, errors.New("the NUT reply never ended")
}

// nutErr turns "ERR UNKNOWN-UPS" into a sentence.
func nutErr(line string) string {
	code := strings.TrimSpace(strings.TrimPrefix(line, "ERR"))
	switch strings.Fields(code + " x")[0] {
	case "UNKNOWN-UPS":
		return "the NUT server does not know this UPS name"
	case "ACCESS-DENIED":
		return "the NUT server denied access (check user and password, or upsd.users)"
	case "DATA-STALE":
		return "the NUT driver has lost contact with the UPS (data stale)"
	case "DRIVER-NOT-CONNECTED":
		return "the NUT driver for this UPS is not running"
	case "INVALID-USERNAME", "INVALID-PASSWORD":
		return "the NUT server rejected the login"
	}
	if code == "" {
		return truncate(line, 100)
	}
	return "NUT error " + truncate(code, 80)
}

// nutFields splits a reply line on spaces, keeping a quoted value together and
// undoing NUT's backslash escapes.
func nutFields(line string) []string {
	var out []string
	var cur strings.Builder
	inQuote, esc, have := false, false, false
	for _, r := range line {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\' && inQuote:
			esc = true
		case r == '"':
			inQuote = !inQuote
			have = true
		case r == ' ' && !inQuote:
			if have || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if have || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// judgeNUT decides from the variables whether the UPS is in order.
func judgeNUT(ups string, v map[string]string, latency time.Duration, minCharge, minRuntime int, ignoreOnBattery bool) Outcome {
	flags := map[string]bool{}
	for _, f := range strings.Fields(strings.ToUpper(v["ups.status"])) {
		flags[f] = true
	}
	charge, hasCharge := nutNum(v["battery.charge"])
	runtime, hasRuntime := nutNum(v["battery.runtime"])
	load, hasLoad := nutNum(v["ups.load"])

	var facts []string
	switch {
	case flags["OB"]:
		facts = append(facts, "on battery")
	case flags["OL"]:
		facts = append(facts, "on mains")
	case v["ups.status"] != "":
		facts = append(facts, "status "+v["ups.status"])
	}
	if hasCharge {
		facts = append(facts, fmt.Sprintf("battery %.0f%%", charge))
	}
	if hasRuntime {
		facts = append(facts, "runtime "+nutMinutes(runtime))
	}
	if hasLoad {
		facts = append(facts, fmt.Sprintf("load %.0f%%", load))
	}
	if flags["CHRG"] {
		facts = append(facts, "charging")
	}
	summary := strings.Join(facts, " · ")
	if summary == "" {
		summary = "no status reported"
	}

	var problems []string
	switch {
	case flags["FSD"]:
		problems = append(problems, "forced shutdown in progress")
	case flags["LB"]:
		problems = append(problems, "battery low")
	case flags["OB"] && !ignoreOnBattery:
		problems = append(problems, "power cut, running on battery")
	}
	if flags["OVER"] {
		problems = append(problems, "overloaded")
	}
	if flags["RB"] {
		problems = append(problems, "battery needs replacing")
	}
	if flags["OFF"] {
		problems = append(problems, "output is off")
	}
	if minCharge > 0 && hasCharge && charge < float64(minCharge) {
		problems = append(problems, fmt.Sprintf("battery %.0f%% is below %d%%", charge, minCharge))
	}
	if minRuntime > 0 && hasRuntime && runtime < float64(minRuntime*60) {
		problems = append(problems, fmt.Sprintf("runtime %s is below %d min", nutMinutes(runtime), minRuntime))
	}
	if v["ups.status"] == "" {
		problems = append(problems, "the UPS reports no status")
	}

	name := ups
	if m := strings.TrimSpace(v["device.model"]); m != "" {
		name = m
	} else if m := strings.TrimSpace(v["ups.model"]); m != "" {
		name = m
	}
	code := 0
	if hasCharge {
		code = int(charge)
	}
	metrics := nutMetrics(v)
	if len(problems) > 0 {
		msg := fmt.Sprintf("%s: %s (%s)", name, strings.Join(problems, ", "), summary)
		return Outcome{Success: false, Latency: latency, StatusCode: code, Message: msg, Err: errors.New(problems[0]), Metrics: metrics}
	}
	return Outcome{Success: true, Latency: latency, StatusCode: code, Message: name + ": " + summary, Metrics: metrics}
}

// nutMetricVars maps the NUT variables worth charting to the short names the
// results store them under. Not every UPS reports every one; a missing variable
// is simply not stored.
var nutMetricVars = map[string]string{
	"battery.charge":      "charge",
	"battery.runtime":     "runtime",
	"battery.voltage":     "battery_v",
	"ups.load":            "load",
	"ups.realpower":       "realpower",
	"ups.power":           "power",
	"ups.temperature":     "temp",
	"input.voltage":       "input_v",
	"input.frequency":     "input_hz",
	"output.voltage":      "output_v",
	"output.current":      "output_a",
	"output.frequency":    "output_hz",
	"battery.temperature": "battery_temp",
}

// nutMetrics picks the chartable numbers out of a UPS's variables. On mains
// flags are stored too (1 = on battery), so a chart can shade a power cut.
func nutMetrics(v map[string]string) map[string]float64 {
	out := map[string]float64{}
	for nutName, short := range nutMetricVars {
		if f, ok := nutNum(v[nutName]); ok {
			out[short] = f
		}
	}
	// A UPS that reports only the nominal power and the load in percent still
	// gives the watts away.
	if _, ok := out["realpower"]; !ok {
		if nominal, ok := nutNum(v["ups.realpower.nominal"]); ok {
			if load, ok := out["load"]; ok {
				out["realpower"] = math.Round(nominal * load / 100)
			}
		}
	}
	status := strings.Fields(strings.ToUpper(v["ups.status"]))
	if len(status) > 0 {
		out["on_battery"] = 0
		for _, f := range status {
			if f == "OB" {
				out["on_battery"] = 1
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ReadNUT reads every variable a NUT sensor's UPS reports, for the sensor's
// detail window. It returns the UPS name it ended up asking about.
func ReadNUT(ctx context.Context, c model.Sensor) (string, map[string]string, error) {
	ups, addr, err := nutTarget(c)
	if err != nil {
		return "", nil, err
	}
	vars, ups, err := nutRead(ctx, addr, ups, c.Options.Str("nut_user", ""), c.Options.Str("nut_password", ""))
	return ups, vars, err
}

func nutNum(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f, err == nil
}

func nutMinutes(sec float64) string {
	if sec < 60 {
		return fmt.Sprintf("%.0f s", sec)
	}
	m := int(sec / 60)
	if m < 120 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%dh %dmin", m/60, m%60)
}
