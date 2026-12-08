package demo

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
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
	hour := float64(time.Now().Add(-age).Hour())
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
