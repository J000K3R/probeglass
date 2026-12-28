package model

import "time"

// What a MOS NAS said about one disk's power state and SMART health.
const (
	MOSDiskActive   = "active"
	MOSDiskSleeping = "sleeping"
	MOSDiskUnknown  = "unknown" // MOS could not tell

	MOSSmartOK      = "ok"
	MOSSmartWarning = "warning"
	MOSSmartFailed  = "failed"
)

// MOSDisk is one disk of a MOS NAS as the last probe saw it. A sleeping disk is
// listed like any other; it only has no readings, because it is never woken.
type MOSDisk struct {
	Name  string `json:"name"`
	Model string `json:"model,omitempty"`
	Kind  string `json:"kind,omitempty"` // hdd, ssd, nvme, emmc
	Size  int64  `json:"size,omitempty"`
	State string `json:"state"`
	// Smart is empty when it was not read: the disk sleeps, SMART is switched
	// off for this sensor, or MOS had no answer.
	Smart        string   `json:"smart,omitempty"`
	Temperature  *float64 `json:"temperature,omitempty"`
	Errors       *float64 `json:"errors,omitempty"`
	PowerOnHours *float64 `json:"power_on_hours,omitempty"`
}

// MOSPool is one storage pool of a MOS NAS. The sizes are zero while it is not
// mounted.
type MOSPool struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind,omitempty"` // btrfs, mergerfs, zfs, …
	Raid    string   `json:"raid,omitempty"`
	Mounted bool     `json:"mounted"`
	Total   int64    `json:"total,omitempty"`
	Used    int64    `json:"used,omitempty"`
	Data    []string `json:"data,omitempty"`   // devices that hold data
	Parity  []string `json:"parity,omitempty"` // devices that hold parity
}

// MOSReport is what a MOS sensor read on its last complete probe. A nil list is
// an area the sensor does not watch; an empty one is a NAS that has none.
type MOSReport struct {
	Checked time.Time `json:"checked"`
	Disks   []MOSDisk `json:"disks"`
	Pools   []MOSPool `json:"pools"`
}
