package sensor

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/mos"
)

// MOSProber asks a MOS NAS how its storage is doing: the temperature of its
// disks, their SMART health, whether its pools are mounted and — when the
// administrator mapped them in MOS — the system's temperature sensors and its
// power readings.
//
// The target is the NAS's address: a host, host:port, or either with an http://
// or https:// prefix. Every reading goes through the MOS API with the token
// from the "token" option, sent as a Bearer credential.
//
// Options:
//
//	token          MOS API token (required; the NAS web UI's API settings make one)
//	disks          watch disk temperatures (on unless turned off)
//	smart          watch SMART health, error counts and power-on hours (on unless turned off)
//	temperature    watch the temperature sensors mapped in MOS (off)
//	power          watch the power sensors mapped in MOS (off)
//	pools          fail when a pool is not mounted (off)
//
// Sleeping disks are never woken. The disk list is asked with skipStandby=false
// so that sleeping disks stay visible, their SMART is read with wakeUp=false,
// and a disk MOS reports as asleep contributes no values — it is named in the
// message instead. A boot stick, a card and a RAM disk are not watched at all:
// such a device answers neither a temperature nor a SMART, and a sensor for it can only
// ever be red.
type MOSProber struct{}

// Type implements Prober.
func (MOSProber) Type() model.SensorType { return model.SensorMOS }

// Validate implements Prober.
func (MOSProber) Validate(c model.Sensor) error {
	if _, err := mosAddress(c); err != nil {
		return err
	}
	if strings.TrimSpace(c.Options.Str("token", "")) == "" {
		return errors.New("an API token is required")
	}
	if a := mosAreaOptions(c.Options); !a.any() {
		return errors.New("pick at least one area to watch: disks, SMART, temperature, power or pools")
	}
	return nil
}

// Run implements Prober.
func (MOSProber) Run(ctx context.Context, c model.Sensor) Outcome {
	target, err := mosAddress(c)
	if err != nil {
		return Errf(0, "%v", err)
	}
	token := strings.TrimSpace(c.Options.Str("token", ""))
	if token == "" {
		return Errf(0, "an API token is required")
	}
	areas := mosAreaOptions(c.Options)

	start := time.Now()
	var facts, problems, notes []string
	metrics := map[string]float64{}
	report := &model.MOSReport{Checked: start.UTC()}

	// The disk list feeds both the temperature and the SMART areas, so it is
	// read once for whichever of them is on. skipStandby=false keeps sleeping
	// disks in the list — visible, and never woken: MOS reads power status with
	// smartctl -n standby and takes live temperatures from active disks only.
	var disks []mosDisk
	if areas.disks || areas.smart {
		perf := "false"
		if areas.disks {
			perf = "true"
		}
		var listed []mosDisk
		if err := mos.Get(ctx, target, token, "/disks?skipStandby=false&performance="+perf, &listed); err != nil {
			return Errf(time.Since(start), "could not read the disk list: %s", mosReason(err))
		}
		for _, d := range listed {
			if !d.watched() {
				continue
			}
			disks = append(disks, d)
		}
		report.Disks = make([]model.MOSDisk, len(disks))
		unit := "disks"
		if len(disks) == 1 {
			unit = "disk"
		}
		facts = append(facts, fmt.Sprintf("%d %s", len(disks), unit))
	}

	var (
		sleeping []string
		hottest  float64
		haveTemp bool
		warning  bool
		failed   bool
		judged   int
		errSum   float64
		haveErrs bool
		poh      float64
		havePoh  bool
	)
	for i, d := range disks {
		seen := &report.Disks[i]
		*seen = d.report()
		asleep := strings.EqualFold(d.PowerStatus, "standby") || strings.EqualFold(d.PowerStatus, "sleeping")

		// The live temperature from the disk list; sleeping disks have none.
		if areas.disks {
			seen.Temperature = d.Temperature
		}
		if areas.disks && d.Temperature != nil && (!haveTemp || *d.Temperature > hottest) {
			hottest, haveTemp = *d.Temperature, true
		}

		if !areas.smart {
			if asleep {
				sleeping = append(sleeping, d.Name)
			}
			continue
		}
		if asleep {
			// MOS already says the disk is asleep; asking for its SMART would
			// only confirm it. The disk stays visible as a note instead.
			sleeping = append(sleeping, d.Name)
			continue
		}
		var s mosSmart
		if err := mos.Get(ctx, target, token,
			"/disks/"+url.PathEscape(d.Name)+"/smart?wakeUp=false", &s); err != nil {
			notes = append(notes, d.Name+": no SMART data ("+err.Error()+")")
			continue
		}
		if s.Sleeping {
			// The disk fell asleep between the list and this question.
			seen.State = model.MOSDiskSleeping
			sleeping = append(sleeping, d.Name)
			continue
		}
		if s.SmartStatus == "" && !s.Warning {
			// MOS answers with nulls for a device it cannot read, a USB enclosure
			// that does not pass SMART through for one. That is no clean bill.
			notes = append(notes, d.Name+": no SMART data")
			continue
		}
		judged++
		seen.Smart = model.MOSSmartOK
		seen.Errors, seen.PowerOnHours = s.ErrorCount, s.PowerOnHours
		if seen.Temperature == nil && s.Temperature != nil {
			seen.Temperature = s.Temperature.Current
		}
		if s.Warning {
			warning = true
			seen.Smart = model.MOSSmartWarning
			problems = append(problems, d.Name+": SMART warning")
		}
		if strings.EqualFold(strings.TrimSpace(s.SmartStatus), "FAILED") {
			failed = true
			seen.Smart = model.MOSSmartFailed
			problems = append(problems, d.Name+": SMART status FAILED")
		}
		if s.Temperature != nil && s.Temperature.Current != nil &&
			(!haveTemp || *s.Temperature.Current > hottest) {
			hottest, haveTemp = *s.Temperature.Current, true
		}
		if s.ErrorCount != nil {
			haveErrs = true
			errSum += *s.ErrorCount
			if *s.ErrorCount > 0 {
				notes = append(notes, fmt.Sprintf("%s: %d reported errors", d.Name, int(*s.ErrorCount)))
			}
		}
		if s.PowerOnHours != nil && (!havePoh || *s.PowerOnHours > poh) {
			poh, havePoh = *s.PowerOnHours, true
		}
	}

	if haveTemp {
		metrics["temp"] = hottest
		facts = append(facts, fmt.Sprintf("hottest %.0f °C", hottest))
	}
	if len(sleeping) > 0 {
		notes = append(notes, strings.Join(sleeping, ", ")+" sleeping")
	}
	if areas.smart && judged > 0 {
		metrics["smart_warning"] = mosFlag(warning)
		metrics["smart_failed"] = mosFlag(failed)
		if haveErrs {
			metrics["errors"] = errSum
		}
		if havePoh {
			metrics["power_on_hours"] = poh
		}
		if !failed && !warning {
			facts = append(facts, "SMART ok")
		}
	}

	// One request feeds the temperature and the power areas. A NAS without
	// mapped sensors is normal, so a failure here is a note beside what else was
	// read. It is the verdict when nothing else was asked — a NAS that is gone
	// would otherwise be green — and when the NAS refused the token.
	if areas.temperature || areas.power {
		var groups map[string][]mosSensorValue
		if err := mos.Get(ctx, target, token, "/mos/sensors", &groups); err != nil {
			if mosRefused(err) || (!areas.disks && !areas.smart && !areas.pools) {
				return Errf(time.Since(start), "could not read the sensors: %s", mosReason(err))
			}
			notes = append(notes, "sensors: "+err.Error())
		} else {
			if areas.temperature {
				var sysTemp float64
				var have bool
				for _, v := range groups["temperature"] {
					if v.Value != nil && (!have || *v.Value > sysTemp) {
						sysTemp, have = *v.Value, true
					}
				}
				switch {
				case have:
					metrics["sys_temp"] = sysTemp
					facts = append(facts, fmt.Sprintf("system %.0f °C", sysTemp))
				default:
					notes = append(notes, "no temperature sensors mapped in MOS")
				}
			}
			if areas.power {
				var sum float64
				unit := "W"
				var have bool
				for _, v := range groups["power"] {
					if v.Value == nil {
						continue
					}
					if !have && v.Unit != "" {
						unit = v.Unit
					}
					sum += *v.Value
					have = true
				}
				switch {
				case have:
					metrics["power"] = sum
					facts = append(facts, fmt.Sprintf("%.0f %s", sum, unit))
				default:
					notes = append(notes, "no power sensors mapped in MOS")
				}
			}
		}
	}

	if areas.pools {
		var pools []mosPool
		if err := mos.Get(ctx, target, token, "/pools", &pools); err != nil {
			return Errf(time.Since(start), "could not read the pools: %s", mosReason(err))
		}
		mounted := 0
		report.Pools = make([]model.MOSPool, 0, len(pools))
		for _, p := range pools {
			report.Pools = append(report.Pools, p.report(disks))
			if p.Status.Mounted {
				mounted++
				continue
			}
			name := strings.TrimSpace(p.Name)
			if name == "" {
				name = strings.TrimSpace(p.ID)
			}
			if name == "" {
				problems = append(problems, "a pool is not mounted")
				continue
			}
			problems = append(problems, fmt.Sprintf("pool %q is not mounted", name))
		}
		if len(pools) > 0 {
			metrics["pool_problem"] = mosFlag(mounted != len(pools))
			unit := "pools"
			if len(pools) == 1 {
				unit = "pool"
			}
			facts = append(facts, fmt.Sprintf("%d/%d %s mounted", mounted, len(pools), unit))
		} else {
			facts = append(facts, "no pools")
		}
	}

	latency := time.Since(start)
	summary := strings.Join(facts, " · ")
	if summary == "" {
		summary = "nothing to report"
	}
	if len(problems) > 0 {
		return Outcome{
			Success: false, Latency: latency,
			Message: fmt.Sprintf("%s (%s)", strings.Join(problems, ", "), summary),
			Err:     errors.New(problems[0]),
			Metrics: metrics,
			MOS:     report,
		}
	}
	if len(notes) > 0 {
		summary += " (" + strings.Join(notes, ", ") + ")"
	}
	if len(metrics) == 0 {
		metrics = nil
	}
	return Outcome{Success: true, Latency: latency, Message: summary, Metrics: metrics, MOS: report}
}

// mosAddress checks that the target is a host, host:port, or either with an
// http:// or https:// prefix, and returns it trimmed. The scheme stays in place:
// internal/mos reads it back when it builds the request URL, and plain HTTP on
// the LAN is the default.
func mosAddress(c model.Sensor) (string, error) {
	t := strings.TrimSpace(c.Target)
	rest := t
	for _, prefix := range []string{"https://", "http://"} {
		if r, ok := strings.CutPrefix(rest, prefix); ok {
			rest = r
			break
		}
	}
	// The default port only matters for the check; the request itself lets the
	// scheme pick 80 or 443 when the target carries no port.
	if _, _, err := hostPortDefault(rest, "80"); err != nil {
		return "", err
	}
	return t, nil
}

// mosAreas is what the option toggles add up to. Disks and SMART are watched
// unless the administrator turns them off; the rest are opt-in.
type mosAreas struct {
	disks, smart, temperature, power, pools bool
}

func mosAreaOptions(o model.Options) mosAreas {
	return mosAreas{
		disks:       o.Bool("disks", true),
		smart:       o.Bool("smart", true),
		temperature: o.Bool("temperature", false),
		power:       o.Bool("power", false),
		pools:       o.Bool("pools", false),
	}
}

func (a mosAreas) any() bool {
	return a.disks || a.smart || a.temperature || a.power || a.pools
}

// mosFlag turns a yes/no into the 0 or 1 a chart can plot.
func mosFlag(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// mosDisk is one entry of GET /disks. Only the fields the probe judges are
// decoded; the rest of the disk schema is none of its business.
type mosDisk struct {
	Name        string   `json:"name"`
	Model       string   `json:"model"`
	Size        float64  `json:"size"`
	Type        string   `json:"type"`
	Removable   *bool    `json:"removable"`
	PowerStatus string   `json:"powerStatus"`
	Temperature *float64 `json:"temperature"`
}

// mosSmart is GET /disks/{device}/smart. When the disk sleeps, MOS answers with
// sleeping=true and nulls everywhere else; the probe then has no values to
// judge and says so in the message instead.
type mosSmart struct {
	Sleeping     bool     `json:"sleeping"`
	Warning      bool     `json:"warning"`
	SmartStatus  string   `json:"smartStatus"`
	Temperature  *mosTemp `json:"temperature"`
	PowerOnHours *float64 `json:"powerOnHours"`
	ErrorCount   *float64 `json:"errorCount"`
}

type mosTemp struct {
	Current *float64 `json:"current"`
}

// mosPool is one entry of GET /pools. status.mounted is false for a pool that
// is not mounted, and true — with its space figures — for one that is.
type mosPool struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Raid   string `json:"raid_level"`
	Status struct {
		Mounted bool    `json:"mounted"`
		Total   float64 `json:"totalSpace"`
		Used    float64 `json:"usedSpace"`
	} `json:"status"`
	Data   []mosPoolDevice `json:"data_devices"`
	Parity []mosPoolDevice `json:"parity_devices"`
}

type mosPoolDevice struct {
	Device string `json:"device"`
}

// watched says whether a device is one of the NAS's disks. A hard disk in a USB
// case is, and so is one in a hot-swap bay, which Linux may call removable; a
// stick or a card is not, and neither is a RAM disk.
func (d mosDisk) watched() bool {
	switch strings.ToLower(d.Type) {
	case "ramdisk":
		return false
	case "hdd", "ssd", "nvme":
		return d.Name != ""
	case "usb":
		return d.Name != "" && d.Removable != nil && !*d.Removable
	}
	return d.Name != "" && (d.Removable == nil || !*d.Removable)
}

// report is the disk as the detail window lists it, before its SMART is read.
func (d mosDisk) report() model.MOSDisk {
	out := model.MOSDisk{Name: d.Name, Kind: strings.ToLower(d.Type), Size: int64(d.Size), State: model.MOSDiskUnknown}
	// "Unknown" is what MOS writes for a disk that names no model.
	if !strings.EqualFold(d.Model, "unknown") {
		out.Model = strings.TrimSpace(d.Model)
	}
	switch strings.ToLower(d.PowerStatus) {
	case "active":
		out.State = model.MOSDiskActive
	case "standby", "sleeping":
		out.State = model.MOSDiskSleeping
	}
	return out
}

// report is the pool as the detail window lists it. disks are the ones the same
// probe read; a pool's device is written with the name its disk has there.
func (p mosPool) report(disks []mosDisk) model.MOSPool {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = strings.TrimSpace(p.ID)
	}
	out := model.MOSPool{Name: name, Kind: p.Type, Raid: p.Raid, Mounted: p.Status.Mounted,
		Data: mosDeviceNames(p.Data, disks), Parity: mosDeviceNames(p.Parity, disks)}
	if out.Mounted {
		out.Total, out.Used = int64(p.Status.Total), int64(p.Status.Used)
	}
	return out
}

// mosDeviceNames turns "/dev/sda1" into "sda" when that disk is known, and into
// the bare device name when it is not (a mapper device, or disks not watched).
func mosDeviceNames(devices []mosPoolDevice, disks []mosDisk) []string {
	var out []string
	for _, d := range devices {
		name := d.Device[strings.LastIndexByte(d.Device, '/')+1:]
		if name == "" {
			continue
		}
		for _, disk := range disks {
			rest, ok := strings.CutPrefix(name, disk.Name)
			// What is left has to be a partition number: "1" after sda, "p1"
			// after nvme0n1. Without that, sda would claim sdab1.
			if ok && strings.Trim(strings.TrimPrefix(rest, "p"), "0123456789") == "" {
				name = disk.Name
				break
			}
		}
		out = append(out, name)
	}
	return out
}

// mosReason says what a failed request means. A refused token is the mistake
// people make here, and "HTTP 401" does not tell them that.
func mosReason(err error) string {
	switch err.Error() {
	case "HTTP 401", "HTTP 403":
		// MOS answers 403 to a token it does not know as well as to one without
		// the permission, so the message cannot tell the two apart either.
		return "MOS rejected the API token: it is wrong or lacks the permission (" + err.Error() + ")"
	}
	return err.Error()
}

// mosRefused reports whether the NAS answered but would not let the token in.
func mosRefused(err error) bool {
	return err.Error() == "HTTP 401" || err.Error() == "HTTP 403"
}

// mosSensorValue is one mapped sensor of GET /mos/sensors.
type mosSensorValue struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
	Unit  string   `json:"unit"`
}
