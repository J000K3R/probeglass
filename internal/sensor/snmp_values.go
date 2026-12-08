package sensor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/j000k3r/probeglass/internal/model"
)

// ---------------------------------------------------------------------------
// what an SNMP value means
// ---------------------------------------------------------------------------

// snmpKnown is what ProbeGlass knows about an object the templates ask for: the
// unit it is in, or the words its numbers stand for. A sensor's own "unit"
// option wins over it.
type snmpKnown struct {
	unit   string
	states map[string]string
}

// snmpKnownExact and snmpKnownPrefix are the objects of the catalogue.
var snmpKnownExact = map[string]snmpKnown{
	uptimeOIDText:                   {unit: "duration"},
	"1.3.6.1.2.1.25.3.3.1.2.1":      {unit: "%"},  // hrProcessorLoad
	"1.3.6.1.4.1.6574.1.2.0":        {unit: "°C"}, // Synology system temperature
	"1.3.6.1.4.1.6574.1.1.0":        {states: map[string]string{"1": "Normal", "2": "Failed"}},
	"1.3.6.1.4.1.24681.1.3.5.0":     {unit: "°C"}, // QNAP CPU temperature
	"1.3.6.1.4.1.24681.1.3.6.0":     {unit: "°C"}, // QNAP system temperature
	"1.3.6.1.4.1.318.1.1.1.2.2.1.0": {unit: "%"},  // APC battery capacity
	"1.3.6.1.4.1.318.1.1.1.2.2.2.0": {unit: "°C"}, // APC battery temperature
	"1.3.6.1.4.1.318.1.1.1.4.2.3.0": {unit: "%"},  // APC output load
	"1.3.6.1.4.1.14988.1.1.3.14.0":  {unit: "%"},  // MikroTik CPU load
	"1.3.6.1.4.1.14988.1.1.3.10.0":  {unit: "°C"}, // MikroTik temperature
	"1.3.6.1.4.1.41112.1.4.8.4.0":   {unit: "°C"}, // airMAX temperature
	"1.3.6.1.2.1.43.10.2.1.4.1.1":   {unit: "pages"},
	"1.3.6.1.4.1.6574.2.1.1.6":      {unit: "°C"}, // Synology disk temperature, by prefix below
	"1.3.6.1.4.1.24681.1.3.11.1.3":  {unit: "°C"}, // QNAP disk temperature, by prefix below
	"1.3.6.1.2.1.43.11.1.1.9":       {unit: "%"},  // printer supply level, read with percent_of
}

// uptimeOIDText is sysUpTime.
const uptimeOIDText = "1.3.6.1.2.1.1.3.0"

func snmpKnownFor(oid string) (snmpKnown, bool) {
	oid = normaliseOID(oid)
	if k, ok := snmpKnownExact[oid]; ok {
		return k, true
	}
	// A table column: the same unit for every row.
	for i := strings.LastIndex(oid, "."); i > 0; i = strings.LastIndex(oid[:i], ".") {
		if k, ok := snmpKnownExact[oid[:i]]; ok {
			return k, true
		}
	}
	return snmpKnown{}, false
}

// SNMPUnit is the unit a sensor's measured value is shown in (an SNMP object,
// or a number an HTTP sensor reads out of JSON). For SNMP it is: its own "unit"
// option, or what ProbeGlass knows about the object, or nothing. "duration"
// marks a TimeTicks uptime; a UPS profile answers "ups".
func SNMPUnit(c model.Sensor) string {
	if c.Type == model.SensorHTTP {
		// An HTTP sensor that reads a number out of JSON and was given its unit.
		if strings.TrimSpace(c.Options.Str("json_path", "")) != "" {
			return strings.TrimSpace(c.Options.Str("unit", ""))
		}
		return ""
	}
	if c.Type != model.SensorSNMP {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(c.Options.Str("profile", "")), snmpProfileAPC) {
		return "ups"
	}
	if u := strings.TrimSpace(c.Options.Str("unit", "")); u != "" {
		return u
	}
	if strings.TrimSpace(c.Options.Str("percent_of", "")) != "" {
		return "%"
	}
	k, _ := snmpKnownFor(c.Options.Str("oid", ""))
	return k.unit
}

// snmpDisplay is a value as a person reads it: "41 °C", "87%", "up 12d 3h 4m",
// "Normal".
func snmpDisplay(text string, number float64, numeric, ticks bool, unit, oid string) string {
	if ticks {
		if numeric {
			return "up " + ticksText(uint64(math.Max(number, 0)))
		}
		return text
	}
	if k, ok := snmpKnownFor(oid); ok && k.states != nil {
		if word, ok := k.states[text]; ok {
			return word
		}
	}
	if !numeric || unit == "" || unit == "duration" {
		return text
	}
	n := fmtNum(number)
	switch unit {
	case "%":
		return n + "%"
	default:
		return n + " " + unit
	}
}

// fmtNum writes a number without trailing zeros and with at most one decimal.
func fmtNum(f float64) string {
	if f == math.Trunc(f) {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64)
}

// ---------------------------------------------------------------------------
// an APC UPS over SNMP
// ---------------------------------------------------------------------------

// snmpProfileAPC is the profile option that reads a whole APC UPS (PowerNet
// MIB) in one request and judges it the way the NUT sensor judges a UPS, so
// both kinds of UPS share one window.
const snmpProfileAPC = "apc-ups"

const apcBase = "1.3.6.1.4.1.318.1.1.1."

// apcVars maps PowerNet objects to the NUT variable names the UPS window reads.
var apcVars = []struct{ oid, name string }{
	{"1.1.1.0", "ups.model"},
	{"1.1.2.0", "ups.id"},
	{"1.2.1.0", "ups.firmware"},
	{"1.2.2.0", "ups.mfr.date"},
	{"1.2.3.0", "ups.serial"},
	{"2.1.1.0", "apc.battery.status"},
	{"2.1.3.0", "battery.date"},
	{"2.2.1.0", "battery.charge"},
	{"2.2.2.0", "battery.temperature"},
	{"2.2.3.0", "battery.runtime"},
	{"2.2.4.0", "apc.battery.replace"},
	{"2.2.7.0", "battery.voltage.nominal"},
	{"2.2.8.0", "battery.voltage"},
	{"3.2.1.0", "input.voltage"},
	{"3.2.4.0", "input.frequency"},
	{"3.2.5.0", "input.transfer.reason"},
	{"4.1.1.0", "apc.output.status"},
	{"4.2.1.0", "output.voltage"},
	{"4.2.2.0", "output.frequency"},
	{"4.2.3.0", "ups.load"},
	{"4.2.4.0", "output.current"},
	{"4.2.8.0", "ups.realpower"},
	{"7.2.3.0", "apc.test.result"},
	{"7.2.4.0", "ups.test.date"},
}

// apcTransferReasons are upsAdvInputLineFailCause's values.
var apcTransferReasons = map[string]string{
	"1": "no transfer", "2": "high line voltage", "3": "brownout", "4": "blackout",
	"5": "small momentary sag", "6": "deep momentary sag", "7": "small momentary spike",
	"8": "large momentary spike", "9": "self test", "10": "rate of voltage change",
}

// apcTestResults are upsAdvTestDiagnosticsResults, in NUT's words.
var apcTestResults = map[string]string{
	"1": "Done and passed", "2": "Done and error", "3": "Aborted", "4": "In progress",
}

// apcStatus turns upsBasicOutputStatus and the battery objects into NUT's
// status flags.
func apcStatus(v map[string]string) string {
	var flags []string
	switch v["apc.output.status"] {
	case "2", "13":
		flags = append(flags, "OL")
	case "3":
		flags = append(flags, "OB", "DISCHRG")
	case "4":
		flags = append(flags, "OL", "BOOST")
	case "12":
		flags = append(flags, "OL", "TRIM")
	case "6", "9", "10":
		flags = append(flags, "BYPASS")
	case "5", "7", "8", "11":
		flags = append(flags, "OFF")
	case "":
	default:
		flags = append(flags, "OL")
	}
	if v["apc.battery.status"] == "3" {
		flags = append(flags, "LB")
	}
	if v["apc.battery.replace"] == "2" {
		flags = append(flags, "RB")
	}
	if c, ok := nutNum(v["battery.charge"]); ok && c < 100 && len(flags) > 0 && flags[0] == "OL" {
		flags = append(flags, "CHRG")
	}
	return strings.Join(flags, " ")
}

// readAPC asks for every object of apcVars in one request and writes the
// answers under NUT's names.
func readAPC(ctx context.Context, c model.Sensor) (map[string]string, time.Duration, error) {
	client, _, start, fail := openSNMP(ctx, c, len(apcVars))
	if fail != nil {
		return nil, fail.Latency, fail.Err
	}
	defer func() { _ = client.Conn.Close() }()
	oids := make([]string, len(apcVars))
	for i, a := range apcVars {
		oids[i] = apcBase + a.oid
	}
	packet, err := client.Get(oids)
	latency := time.Since(start)
	if err != nil {
		return nil, latency, errors.New(describeSNMPError(err, c.Target, client.Timeout))
	}
	if packet.Error != gosnmp.NoError {
		return nil, latency, fmt.Errorf("the agent refused the request: %s", packet.Error)
	}
	v := map[string]string{"ups.mfr": "APC"}
	for i, pdu := range packet.Variables {
		if i >= len(apcVars) {
			break
		}
		switch pdu.Type {
		case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
			continue
		default:
		}
		text, number, numeric := snmpValue(pdu)
		name := apcVars[i].name
		switch {
		case pdu.Type == gosnmp.TimeTicks && numeric:
			text = fmtNum(number / 100) // seconds, as NUT reports runtime
		case numeric:
			text = fmtNum(number)
		}
		v[name] = strings.TrimSpace(text)
	}
	if v["apc.output.status"] == "" && v["battery.charge"] == "" {
		return nil, latency, errors.New("the agent answered, but not with the APC PowerNet MIB; is this an APC UPS with a network card?")
	}
	if r, ok := apcTransferReasons[v["input.transfer.reason"]]; ok {
		v["input.transfer.reason"] = r
	}
	if r, ok := apcTestResults[v["apc.test.result"]]; ok {
		v["ups.test.result"] = r
	}
	v["ups.status"] = apcStatus(v)
	return v, latency, nil
}

// runAPCUPS is the probe of an SNMP sensor with the APC profile.
func runAPCUPS(ctx context.Context, c model.Sensor) Outcome {
	v, latency, err := readAPC(ctx, c)
	if err != nil {
		return Errf(latency, "%s", err)
	}
	return judgeNUT(c.Target, v, latency,
		c.Options.Int("min_charge", 0), c.Options.Int("min_runtime", 0),
		c.Options.Bool("ignore_on_battery", false))
}

// ReadUPS reads a UPS's variables for its window: over NUT, or over SNMP for
// an APC UPS. The name is the UPS's, for the window's heading.
func ReadUPS(ctx context.Context, c model.Sensor) (string, map[string]string, error) {
	if c.Type == model.SensorSNMP {
		v, _, err := readAPC(ctx, c)
		if err != nil {
			return c.Target, nil, err
		}
		return v["ups.model"], v, nil
	}
	return ReadNUT(ctx, c)
}

// IsUPS says whether a sensor reads a whole UPS.
func IsUPS(c model.Sensor) bool {
	return c.Type == model.SensorNUT || SNMPUnit(c) == "ups"
}
