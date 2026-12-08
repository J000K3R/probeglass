package sensor

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/model"
)

// fakeUPSD answers LIST UPS and LIST VAR like upsd does.
func fakeUPSD(t *testing.T, vars map[string]string, needLogin bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				loggedIn := !needLogin
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					f := strings.Fields(line)
					switch {
					case len(f) == 0:
					case f[0] == "USERNAME":
						fmt.Fprint(c, "OK\n")
					case f[0] == "PASSWORD":
						loggedIn = len(f) > 1 && f[1] == "pw"
						if loggedIn {
							fmt.Fprint(c, "OK\n")
						} else {
							fmt.Fprint(c, "ERR INVALID-PASSWORD\n")
						}
					case !loggedIn:
						fmt.Fprint(c, "ERR ACCESS-DENIED\n")
					case f[0] == "LIST" && f[1] == "UPS":
						fmt.Fprint(c, "BEGIN LIST UPS\nUPS eaton \"Eaton 5E\"\nEND LIST UPS\n")
					case f[0] == "LIST" && f[1] == "VAR":
						if f[2] != "eaton" {
							fmt.Fprint(c, "ERR UNKNOWN-UPS\n")
							continue
						}
						fmt.Fprint(c, "BEGIN LIST VAR eaton\n")
						for k, v := range vars {
							fmt.Fprintf(c, "VAR eaton %s \"%s\"\n", k, v)
						}
						fmt.Fprint(c, "END LIST VAR eaton\n")
					case f[0] == "LOGOUT":
						fmt.Fprint(c, "OK Goodbye\n")
						return
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func nutSensor(target string, opts model.Options) model.Sensor {
	return model.Sensor{Type: model.SensorNUT, Target: target, Timeout: 5, Options: opts}
}

func TestNUTOnMains(t *testing.T) {
	addr := fakeUPSD(t, map[string]string{
		"ups.status": "OL CHRG", "battery.charge": "97", "battery.runtime": "2520",
		"ups.load": "18", "device.model": "5E 850i",
	}, false)
	out := NUTProber{}.Run(context.Background(), nutSensor(addr, nil))
	if !out.Success || out.Message != "5E 850i: on mains · battery 97% · runtime 42 min · load 18% · charging" {
		t.Fatalf("got %v %q", out.Success, out.Message)
	}
	if out.StatusCode != 97 {
		t.Errorf("status code = %d", out.StatusCode)
	}
}

func TestNUTOnBattery(t *testing.T) {
	addr := fakeUPSD(t, map[string]string{"ups.status": "OB DISCHRG", "battery.charge": "60", "battery.runtime": "300"}, false)
	out := NUTProber{}.Run(context.Background(), nutSensor("eaton@"+addr, nil))
	if out.Success || !strings.Contains(out.Message, "power cut, running on battery") {
		t.Fatalf("got %v %q", out.Success, out.Message)
	}
	// Ignoring the power cut leaves the thresholds in force.
	out = NUTProber{}.Run(context.Background(), nutSensor(addr, model.Options{"ignore_on_battery": true}))
	if !out.Success {
		t.Fatalf("an ignored power cut still failed: %q", out.Message)
	}
	out = NUTProber{}.Run(context.Background(), nutSensor(addr, model.Options{"ignore_on_battery": true, "min_runtime": 10}))
	if out.Success || !strings.Contains(out.Message, "runtime 5 min is below 10 min") {
		t.Fatalf("got %v %q", out.Success, out.Message)
	}
}

func TestNUTLowBatteryAndErrors(t *testing.T) {
	addr := fakeUPSD(t, map[string]string{"ups.status": "OB LB RB", "battery.charge": "8"}, true)
	out := NUTProber{}.Run(context.Background(), nutSensor(addr, model.Options{"nut_user": "mon", "nut_password": "pw"}))
	if out.Success || !strings.Contains(out.Message, "battery low, battery needs replacing") {
		t.Fatalf("got %v %q", out.Success, out.Message)
	}
	out = NUTProber{}.Run(context.Background(), nutSensor(addr, nil))
	if out.Success || !strings.Contains(out.Message, "denied access") {
		t.Fatalf("got %v %q", out.Success, out.Message)
	}
	out = NUTProber{}.Run(context.Background(), nutSensor("other@"+addr, model.Options{"nut_user": "mon", "nut_password": "pw"}))
	if out.Success || !strings.Contains(out.Message, "does not know this UPS") {
		t.Fatalf("got %v %q", out.Success, out.Message)
	}
}

func TestNUTValidateAndFields(t *testing.T) {
	p := NUTProber{}
	if err := p.Validate(nutSensor("ups@nas", nil)); err != nil {
		t.Errorf("ups@nas rejected: %v", err)
	}
	if p.Validate(nutSensor("nas", model.Options{"min_charge": 120})) == nil {
		t.Error("min_charge 120 accepted")
	}
	if p.Validate(nutSensor("nas", model.Options{"nut_user": "x"})) == nil {
		t.Error("user without password accepted")
	}
	got := nutFields(`VAR ups ups.mfr "Eaton \"Corp\" A"`)
	if len(got) != 4 || got[3] != `Eaton "Corp" A` {
		t.Errorf("fields = %q", got)
	}
}

func TestNUTMetrics(t *testing.T) {
	addr := fakeUPSD(t, map[string]string{
		"ups.status": "OB DISCHRG", "battery.charge": "80", "battery.runtime": "1200",
		"ups.load": "20", "ups.realpower.nominal": "1000", "input.voltage": "0",
		"ups.temperature": "25.0",
	}, false)
	out := NUTProber{}.Run(context.Background(), nutSensor(addr, model.Options{"ignore_on_battery": true}))
	m := out.Metrics
	want := map[string]float64{"charge": 80, "runtime": 1200, "load": 20, "realpower": 200, "input_v": 0, "temp": 25, "on_battery": 1}
	for k, v := range want {
		if got, ok := m[k]; !ok || got != v {
			t.Errorf("metric %s = %v (%v), want %v", k, got, ok, v)
		}
	}
	if _, ok := m["output_v"]; ok {
		t.Error("a variable the UPS does not report must not become a metric")
	}
}
