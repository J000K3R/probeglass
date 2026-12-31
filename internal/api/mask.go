package api

import (
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
)

// secretOptionKeys lists the sensor options that hold credentials. They are
// replaced by notify.StoredMarker on the way out and restored from the stored
// sensor on the way back in, so a credential the dashboard is allowed to keep
// but never has to display.
//
// A sensor's own options are a lower-risk surface than a channel's config — the
// dashboard user is the administrator — but probe credentials are commonly
// reused elsewhere (a router password, a registry token), so they get the same
// treatment.
var secretOptionKeys = map[model.SensorType][]string{
	model.SensorHTTP: {"bearer_token", "basic_auth_pass", "api_key"},
	// SNMP credentials are shared passwords, and they are the only thing standing
	// between a stranger on the LAN and a device's whole MIB. A v2c community
	// travels unencrypted; a v3 passphrase is the key to an authenticated session.
	// There is no reason for either to sit in clear text in an API response.
	model.SensorSNMP: {"community", "auth_pass", "priv_pass"},
	// The Duplicati password opens the whole backup server, restores included.
	model.SensorDuplicati: {"password", "preauth_token"},
	model.SensorNUT:       {"nut_password"},
	// The MOS API token reads the whole NAS — disks, pools, shares, sensors —
	// and is minted in its web UI, so it is a credential like any other.
	model.SensorMOS: {"token"},
}

func sensorSecretKeys(t model.SensorType) []string { return secretOptionKeys[t] }

// maskSensor hides the credentials in a sensor's options.
func maskSensor(c model.Sensor) model.Sensor {
	keys := sensorSecretKeys(c.Type)
	if len(keys) == 0 || len(c.Options) == 0 {
		return c
	}
	options := make(model.Options, len(c.Options))
	for k, v := range c.Options {
		options[k] = v
	}
	for _, key := range keys {
		if s, ok := options[key].(string); ok && s != "" {
			options[key] = notify.StoredMarker
		}
	}
	c.Options = options
	return c
}

// maskSensors maps maskSensor over a slice.
func maskSensors(sensors []model.Sensor) []model.Sensor {
	out := make([]model.Sensor, len(sensors))
	for i, c := range sensors {
		out[i] = maskSensor(c)
	}
	return out
}

// sensorFor is what an account of this role may read of a sensor.
//
// An administrator gets the sensor with its secret options masked, and with the
// request headers and the address as they are, because the form edits those.
// Headers and an address may carry a credential too, and nobody below
// administrator can edit either, so for them the header values are masked and
// a password in the address is left out.
func sensorFor(role model.Role, c model.Sensor) model.Sensor {
	c = maskSensor(c)
	if role.Rank() >= model.RoleAdmin.Rank() {
		return c
	}
	c.Target = model.RedactTarget(c.Target)
	headers := c.Options.StrMap("headers")
	if len(headers) == 0 {
		return c
	}
	options := make(model.Options, len(c.Options))
	for k, v := range c.Options {
		options[k] = v
	}
	masked := make(map[string]any, len(headers))
	for name := range headers {
		masked[name] = notify.StoredMarker
	}
	options["headers"] = masked
	c.Options = options
	return c
}

// sensorsFor maps sensorFor over a slice.
func sensorsFor(role model.Role, sensors []model.Sensor) []model.Sensor {
	out := make([]model.Sensor, len(sensors))
	for i, c := range sensors {
		out[i] = sensorFor(role, c)
	}
	return out
}

// unmaskSensor swaps the marker back for the value already stored. An empty
// value is honoured as a deliberate clear.
func unmaskSensor(incoming, existing model.Sensor) model.Sensor {
	keys := sensorSecretKeys(incoming.Type)
	if len(keys) == 0 {
		return incoming
	}
	if incoming.Options == nil {
		incoming.Options = model.Options{}
	}
	for _, key := range keys {
		if s, ok := incoming.Options[key].(string); ok && s == notify.StoredMarker {
			if previous, ok := existing.Options[key].(string); ok {
				incoming.Options[key] = previous
			} else {
				delete(incoming.Options, key)
			}
		}
	}
	return incoming
}
