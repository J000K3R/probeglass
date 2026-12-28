package demo

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	probe "github.com/j000k3r/probeglass/internal/sensor"
	"github.com/j000k3r/probeglass/internal/store"
)

// The UPS in the dataset loses mains power once, nine hours ago — inside the 24 hours the window opens on — for long
// enough that the charts in its window have a shaded stretch with the battery
// running down in it and charging back up afterwards.
const (
	upsCutBefore = 9 * time.Hour
	upsCutLength = 14 * time.Minute
	// upsRecharge is how long the battery takes to fill up again after the cut.
	upsRecharge = 2 * time.Hour
)

// upsMetrics invents the numbers one probe of the demo UPS stores. The load
// follows the day — a homelab that works harder in the evening — and the runtime
// follows the load, as it does on a real one.
func upsMetrics(age time.Duration, rng *rand.Rand) map[string]float64 {
	hour := demoHour(age)
	load := 16 + 5*math.Sin((hour-14)/24*2*math.Pi) + rng.Float64()*2
	charge := 100.0
	onBattery := 0.0
	input := 231 + rng.NormFloat64()*0.7
	cutStart, cutEnd := upsCutBefore, upsCutBefore-upsCutLength
	switch {
	case age <= cutStart && age > cutEnd:
		// Into the cut: the battery runs down while the load stays.
		done := float64(cutStart-age) / float64(upsCutLength)
		charge = 100 - 19*done
		onBattery = 1
		input = 0
	case age <= cutEnd && age > cutEnd-upsRecharge:
		// After it: charging back up, quickly at first.
		back := float64(cutEnd-age) / float64(upsRecharge)
		charge = 81 + 19*math.Sqrt(back)
	}
	runtime := 2520 * (18 / load) * (charge / 100)
	output := input
	if onBattery > 0 {
		output = 230
	}
	return map[string]float64{
		"charge":     math.Round(charge),
		"runtime":    math.Round(runtime/10) * 10,
		"load":       math.Round(load),
		"realpower":  math.Round(load * 8.5),
		"power":      math.Round(load * 8.5 / 0.72),
		"input_v":    math.Round(input*10) / 10,
		"input_hz":   50,
		"output_v":   math.Round(output*10) / 10,
		"output_hz":  50,
		"battery_v":  math.Round((13.2+0.4*charge/100)*10) / 10,
		"temp":       math.Round((24+rng.Float64()*2)*10) / 10,
		"on_battery": onBattery,
	}
}

// UPSVars is what the demo UPS reports when its window asks for every value:
// the live read a real NUT sensor makes, answered from here so that a recording
// of the dashboard shows the overview rather than an error.
func UPSVars(ctx context.Context, c model.Sensor) (string, map[string]string, error) {
	if c.Type == model.SensorSNMP && probe.IsUPS(c) {
		return apcVars()
	}
	if c.Type != model.SensorNUT {
		return "", nil, fmt.Errorf("%q is not a UPS sensor", c.Name)
	}
	today := time.Now().UTC().AddDate(0, 0, -2).Format("2006-01-02")
	return "ups", map[string]string{
		"battery.charge":          "100",
		"battery.charge.low":      "20",
		"battery.runtime":         "2520",
		"battery.voltage":         "13.6",
		"battery.voltage.nominal": "12",
		"battery.type":            "PbAc",
		"device.mfr":              "EATON",
		"device.model":            "Eaton 5E 850i",
		"device.serial":           "G355M27059",
		"device.type":             "ups",
		"driver.name":             "usbhid-ups",
		"driver.version":          "2.8.1",
		"input.voltage":           "231.4",
		"input.frequency":         "50.0",
		"input.voltage.nominal":   "230",
		"input.transfer.high":     "285",
		"input.transfer.low":      "165",
		"output.voltage":          "231.4",
		"output.frequency":        "50.0",
		"ups.beeper.status":       "enabled",
		"ups.firmware":            "03.08.0018",
		"ups.load":                "18",
		"ups.mfr":                 "EATON",
		"ups.model":               "Eaton 5E 850i",
		"ups.power.nominal":       "850",
		"ups.realpower":           "153",
		"ups.realpower.nominal":   "480",
		"ups.status":              "OL CHRG",
		"ups.temperature":         "25.0",
		"ups.test.result":         "Done and passed",
		"ups.test.date":           today,
		"ups.type":                "line-interactive",
	}, nil
}

// demoJob is one Duplicati backup job of the dataset.
type demoJob struct {
	id, name, schedule string
	// hour is when it starts each day, local time.
	hour int
	// size is the source size; files how many files it holds.
	size, files int64
	// minutes is how long a run takes, roughly.
	minutes float64
	// failDay and warnDays are the runs, by days before today, that went wrong.
	failDay  int
	warnDays []int
}

var demoJobs = []demoJob{
	{id: "1", name: "Photos → Storage Box", schedule: "1D", hour: 2, size: 412 << 30, files: 86412, minutes: 23,
		failDay: 3},
	{id: "2", name: "Documents → OneDrive", schedule: "1D", hour: 23, size: 18 << 30, files: 24107, minutes: 4},
	{id: "3", name: "Appdata → NAS 2", schedule: "1D", hour: 4, size: 64 << 30, files: 152230, minutes: 11,
		warnDays: []int{0, 5}},
}

// seedDuplicati writes the backup jobs and their runs that the demo Duplicati
// sensor shows: three jobs, a month of nightly runs each, one failed run that was
// fixed the night after, and a job that warns now and then about a file in use.
func seedDuplicati(ctx context.Context, st *store.Store, sensor model.Sensor, now time.Time) error {
	rng := rand.New(rand.NewSource(77)) //nolint:gosec // demo data, not security
	var jobs []model.DuplicatiJob
	var runs []model.DuplicatiRun
	logID := int64(1000)
	for _, j := range demoJobs {
		day := time.Date(now.Year(), now.Month(), now.Day(), j.hour, 0, 0, 0, time.Local)
		if day.After(now) {
			day = day.AddDate(0, 0, -1)
		}
		stored := float64(j.size) * 0.6
		var last model.DuplicatiRun
		for d := 29; d >= 0; d-- {
			start := day.AddDate(0, 0, -d).Add(time.Duration(rng.Intn(90)) * time.Second)
			dur := j.minutes * 60 * (0.8 + rng.Float64()*0.5)
			added := int64(rng.Intn(120))
			uploaded := int64((0.002 + rng.Float64()*0.004) * float64(j.size))
			stored += float64(uploaded) * 0.6
			run := model.DuplicatiRun{
				JobID: j.id, LogID: logID, Started: start.UTC(),
				Finished:    start.Add(time.Duration(dur) * time.Second).UTC(),
				DurationSec: math.Round(dur), Result: "Success",
				ExaminedFiles: j.files + int64(29-d)*added/4, ExaminedSize: j.size,
				AddedFiles: added, ModifiedFiles: int64(rng.Intn(40)), DeletedFiles: int64(rng.Intn(6)),
				UploadedSize: uploaded, StoredSize: int64(stored), Versions: int64(30 - d),
			}
			logID++
			if d == j.failDay && j.failDay > 0 {
				run.Result = "Error"
				run.Errors = 1
				run.UploadedSize = 0
				run.Messages = []model.DuplicatiMessage{{Level: "error",
					Text: "The remote server returned an error: (530) Not logged in."}}
			}
			for _, w := range j.warnDays {
				if d == w {
					run.Result = "Warning"
					run.Warnings = 1
					run.Messages = []model.DuplicatiMessage{{Level: "warning",
						Text: "Failed to process path: /appdata/nextcloud/data/nextcloud.log (file is in use)"}}
				}
			}
			runs = append(runs, run)
			last = run
		}
		started, finished := last.Started, last.Finished
		next := day.AddDate(0, 0, 1).UTC()
		jobs = append(jobs, model.DuplicatiJob{
			JobID: j.id, Name: j.name, State: "ok",
			LastStarted: &started, LastFinished: &finished, DurationSec: last.DurationSec,
			SourceSize: j.size, SourceFiles: last.ExaminedFiles, StoredSize: last.StoredSize,
			Versions: last.Versions, Schedule: j.schedule, NextRun: &next, UpdatedAt: now,
		})
		if last.Result == "Warning" {
			jobs[len(jobs)-1].State = "warning"
		}
	}
	return st.SaveDuplicati(ctx, sensor.ID, jobs, runs)
}

// apcVars is the demo APC UPS as the SNMP profile reads it, under NUT's names.
func apcVars() (string, map[string]string, error) {
	test := time.Now().UTC().AddDate(0, 0, -9).Format("01/02/2006")
	return "Smart-UPS 1500", map[string]string{
		"ups.mfr":                 "APC",
		"ups.model":               "Smart-UPS 1500",
		"ups.id":                  "rack-ups",
		"ups.firmware":            "UPS 15.5 (ID18)",
		"ups.mfr.date":            "03/14/2022",
		"ups.serial":              "AS2211123456",
		"ups.status":              "OL",
		"ups.load":                "23",
		"ups.realpower":           "207",
		"ups.test.result":         "Done and passed",
		"ups.test.date":           test,
		"battery.charge":          "100",
		"battery.runtime":         "3240",
		"battery.temperature":     "27",
		"battery.voltage":         "27.3",
		"battery.voltage.nominal": "24",
		"battery.date":            "03/14/2022",
		"input.voltage":           "232",
		"input.frequency":         "50",
		"input.transfer.reason":   "small momentary sag",
		"output.voltage":          "230",
		"output.frequency":        "50",
		"output.current":          "1.1",
	}, nil
}

// apcMetrics is the demo APC UPS: a bigger box with a heavier, steadier load
// than the NUT one, and no power cut of its own.
func apcMetrics(age time.Duration, rng *rand.Rand) map[string]float64 {
	hour := demoHour(age)
	load := 22 + 3*math.Sin((hour-14)/24*2*math.Pi) + rng.Float64()*1.5
	input := 232 + rng.NormFloat64()*0.8
	return map[string]float64{
		"charge":     100,
		"runtime":    math.Round(3240*(23/load)/10) * 10,
		"load":       math.Round(load),
		"realpower":  math.Round(load * 9),
		"input_v":    math.Round(input*10) / 10,
		"input_hz":   50,
		"output_v":   230,
		"output_hz":  50,
		"battery_v":  27.3,
		"temp":       math.Round((26+rng.Float64()*1.5)*10) / 10,
		"on_battery": 0,
	}
}

// valueMetrics is one measured value that follows the day: base, swinging by
// amp with its peak at peakHour, and noise on top.
func valueMetrics(base, amp, noise float64, peakHour int) func(time.Duration, *rand.Rand) map[string]float64 {
	return func(age time.Duration, rng *rand.Rand) map[string]float64 {
		hour := demoHour(age)
		v := base + amp*math.Cos((hour-float64(peakHour))/24*2*math.Pi) + rng.NormFloat64()*noise
		return map[string]float64{"value": math.Max(0, math.Round(v))}
	}
}

// tonerMetrics is a toner cartridge going down by a few percent a week.
func tonerMetrics(age time.Duration, _ *rand.Rand) map[string]float64 {
	return map[string]float64{"value": math.Round(42 + age.Hours()/24*0.9)}
}

// unitMessage writes a value the way the SNMP sensor does.
func unitMessage(unit string) func(map[string]float64) string {
	return func(m map[string]float64) string {
		n := strconv.FormatFloat(m["value"], 'f', -1, 64)
		if unit == "%" {
			return n + "%"
		}
		return n + " " + unit
	}
}

// upsMessage writes a UPS's summary the way the NUT sensor does.
func upsMessage(name string) func(map[string]float64) string {
	return func(m map[string]float64) string {
		state := "on mains"
		if m["on_battery"] > 0 {
			state = "on battery"
		}
		return fmt.Sprintf("%s: %s · battery %.0f%% · runtime %.0f min · load %.0f%%",
			name, state, m["charge"], math.Round(m["runtime"]/60), m["load"])
	}
}

// mosMetrics invents the numbers one probe of the demo MOS NAS stores: the
// temperature of its hottest disk and of the system around it, which follow the
// day, and a power draw that peaks in the evening. The rest are steady: no SMART
// warning, no reported errors, both pools mounted. One of the four disks (sdb)
// is asleep — a backup disk that spins down when idle — and the prober names it
// in the message instead of asking for its temperatures, which the message below
// does too.
func mosMetrics(age time.Duration, rng *rand.Rand) map[string]float64 {
	hour := demoHour(age)
	temp := 38 + 3*math.Cos((hour-16)/24*2*math.Pi) + rng.NormFloat64()*0.6
	sysTemp := 34 + 1.5*math.Cos((hour-15)/24*2*math.Pi) + rng.NormFloat64()*0.3
	power := 36 + 7*math.Cos((hour-19)/24*2*math.Pi) + rng.NormFloat64()*2
	return map[string]float64{
		"temp":           math.Max(0, math.Round(temp)),
		"sys_temp":       math.Round(sysTemp*10) / 10,
		"power":          math.Max(0, math.Round(power)),
		"smart_warning":  0,
		"smart_failed":   0,
		"errors":         0,
		"power_on_hours": 23104,
		"pool_problem":   0,
	}
}

// mosMessage writes a MOS NAS's summary the way the sensor does: the numbers in
// the text agree with the ones beside it, and the sleeping disk is named the way
// the prober names it. The story around the numbers — four disks, two pools, one
// of them asleep — belongs to the dataset, not to this probe.
func mosMessage(m map[string]float64) string {
	return fmt.Sprintf("4 disks · hottest %.0f °C · SMART ok · system %.0f °C · %.0f W · 2/2 pools mounted (sdb sleeping)",
		m["temp"], m["sys_temp"], m["power"])
}

// mosReport is the disks and pools behind the demo MOS NAS's message: four
// disks, one of them asleep, in two mounted pools.
func mosReport(now time.Time) model.MOSReport {
	num := func(v float64) *float64 { return &v }
	const tb = 1_000_000_000_000
	awake := func(name, disk, kind string, size int64, temp, hours float64) model.MOSDisk {
		return model.MOSDisk{Name: name, Model: disk, Kind: kind, Size: size,
			State: model.MOSDiskActive, Smart: model.MOSSmartOK,
			Temperature: num(temp), Errors: num(0), PowerOnHours: num(hours)}
	}
	return model.MOSReport{
		Checked: now.UTC(),
		Disks: []model.MOSDisk{
			awake("sda", "WDC WD80EFZZ", "hdd", 8*tb, 38, 23104),
			{Name: "sdb", Model: "WDC WD80EFZZ", Kind: "hdd", Size: 8 * tb, State: model.MOSDiskSleeping},
			awake("sdc", "WDC WD80EFZZ", "hdd", 8*tb, 37, 23098),
			awake("nvme0n1", "Samsung SSD 980 1TB", "nvme", tb, 36, 9120),
		},
		Pools: []model.MOSPool{
			{Name: "storage", Kind: "mergerfs", Mounted: true, Total: 16 * tb, Used: 10 * tb,
				Data: []string{"sda", "sdc"}, Parity: []string{"sdb"}},
			{Name: "cache", Kind: "btrfs", Mounted: true, Total: tb, Used: tb / 5, Data: []string{"nvme0n1"}},
		},
	}
}

// speedMetrics invents one speed test: a 250/40 line that slows down a little when
// everybody is home in the evening.
func speedMetrics(age time.Duration, rng *rand.Rand) map[string]float64 {
	evening := math.Max(0, math.Cos((demoHour(age)-20.5)/24*2*math.Pi))
	return map[string]float64{
		"download": math.Round((246-38*evening+rng.NormFloat64()*5)*10) / 10,
		"upload":   math.Round((39.5-3*evening+rng.NormFloat64()*0.8)*10) / 10,
		"ping":     math.Round((11.5+4*evening+rng.Float64()*1.5)*10) / 10,
		"jitter":   math.Round((0.8+1.2*evening+rng.Float64()*0.5)*10) / 10,
		"data_mb":  35,
	}
}

// speedMessage writes the summary the way the sensor does.
func speedMessage(m map[string]float64) string {
	return fmt.Sprintf("down %.1f Mbit/s · up %.1f Mbit/s · ping %.1f ms", m["download"], m["upload"], m["ping"])
}

// containerReport is what the demo container-update sensor found: two images
// with a newer build, one built locally, the rest current.
func containerReport(now time.Time) model.ContainerReport {
	return model.ContainerReport{
		Checked: now.Add(-47 * time.Minute),
		Containers: []model.ContainerImage{
			{Name: "immich-server", Image: "ghcr.io/immich-app/immich-server:release", Status: model.ContainerUpdate,
				Current: "v2.3.1", Available: "v2.4.0",
				CurrentDigest:   "sha256:6f1c0a4e93b2d8c57e0a1f4b9d3c2e7a8b6f5d4c3b2a1908f7e6d5c4b3a29180",
				AvailableDigest: "sha256:b83e2d17a9c4f6e05d1b8a3c7e9f2d4b6a8c0e1f3d5b7a9c2e4f6a8b0d1c3e5f"},
			{Name: "jellyfin", Image: "jellyfin/jellyfin:latest", Status: model.ContainerUpdate,
				Current: "10.11.3", Available: "10.11.4",
				CurrentDigest:   "sha256:2a9d4c6e8f0b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5b7d9f1a3c5e7b9d1f",
				AvailableDigest: "sha256:7c1e3a5d9b2f4e6a8c0d2f4b6e8a0c2e4f6b8d0a2c4e6f8b0d2a4c6e8f0b2d4a"},
			{Name: "mytool", Image: "mytool:latest", Status: model.ContainerSkipped, Note: "built locally, never pulled"},
			{Name: "homeassistant", Image: "ghcr.io/home-assistant/home-assistant:stable", Status: model.ContainerCurrent,
				Current: "2026.12.1", CurrentDigest: "sha256:4d6f8a0c2e4b6d8f0a2c4e6b8d0f2a4c6e8b0d2f4a6c8e0b2d4f6a8c0e2b4d6f"},
			{Name: "nextcloud", Image: "lscr.io/linuxserver/nextcloud:latest", Status: model.ContainerCurrent,
				Current: "32.0.2-ls401", CurrentDigest: "sha256:9e1b3d5f7a9c1e3b5d7f9a1c3e5b7d9f1a3c5e7b9d1f3a5c7e9b1d3f5a7c9e1b"},
			{Name: "pihole", Image: "pihole/pihole:latest", Status: model.ContainerCurrent,
				Current: "2025.11.1", CurrentDigest: "sha256:1f3a5c7e9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5b7d9f1a3c5e7b9d1f3a"},
			{Name: "redis", Image: "redis:7-alpine", Status: model.ContainerCurrent,
				CurrentDigest: "sha256:c5e7b9d1f3a5c7e9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5b7d9f1a3c5e7"},
			{Name: "traefik", Image: "traefik:v3.6", Status: model.ContainerCurrent,
				Current: "v3.6.2", CurrentDigest: "sha256:e9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5b7d9f1a3c5e7b9d1f3a5c7e9b1"},
		},
	}
}

// demoHour is the hour of the day a probe of the given age is drawn at. It is
// counted back from a fixed 14:00 rather than read from the clock: the demo
// that CI regenerates must come out the same at any time of day and in any time
// zone, and a curve that follows the day needs only some day to follow.
func demoHour(age time.Duration) float64 {
	return math.Mod(14-age.Hours()+24*1000, 24)
}
