package model

import "time"

// Container update states.
const (
	ContainerUpdate  = "update"  // the registry has a newer build under the same tag
	ContainerCurrent = "current" // the container runs what the tag points at
	ContainerSkipped = "skipped" // it could not be checked; Note says why
)

// ContainerImage is one container a container-update sensor looked at.
type ContainerImage struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	Status string `json:"status"`
	// Current and Available are versions read from the images' labels, when the
	// image carries one; the digests are always there for a checked container.
	Current         string `json:"current,omitempty"`
	Available       string `json:"available,omitempty"`
	CurrentDigest   string `json:"current_digest,omitempty"`
	AvailableDigest string `json:"available_digest,omitempty"`
	Note            string `json:"note,omitempty"`
}

// ContainerReport is what a container-update sensor found on its last check.
type ContainerReport struct {
	Checked    time.Time        `json:"checked"`
	Containers []ContainerImage `json:"containers"`
}
