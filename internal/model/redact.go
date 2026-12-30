package model

import (
	"net/url"
	"strings"
)

// RedactTarget returns a sensor's address without the password it may carry
// ("http://user:secret@host/"), for every place that shows the address to
// somebody who does not edit the sensor: a search result, a message, a viewer's
// dashboard. An address without one is returned exactly as it is.
func RedactTarget(target string) string {
	if !strings.Contains(target, "@") {
		return target
	}
	u, err := url.Parse(target)
	if err != nil || u.User == nil {
		return target
	}
	if _, ok := u.User.Password(); !ok {
		return target
	}
	return u.Redacted()
}
