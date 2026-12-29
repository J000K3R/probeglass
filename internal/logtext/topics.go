package logtext

import "strings"

// A topic is one kind of trouble. Its name is both the key of the hint in the
// language catalogues ("log.<topic>") and the anchor on the documentation page, so
// renaming one breaks links in the logs of versions already out there.

// Topics lists every topic there is, for the tests and the documentation.
var Topics = []string{
	"startup", "configuration", "port-in-use", "container-user", "docker-socket",
	"database-access", "database-locked", "database-damaged", "disk-full",
	"scratch-folder", "database",
	"alert-delivery", "weekly-report", "syslog-port",
	"backup", "sign-in-locked", "no-account",
	"slow-request", "slow-answer", "request-failed", "internal",
}

// StartFailed is the message of the line that says why the process ended.
const StartFailed = "probeglass"

type rule struct{ text, topic string }

// causes are looked for in the error, whatever failed because of it.
var causes = []rule{
	{"database is locked", "database-locked"},
	{"SQLITE_BUSY", "database-locked"},
	{"disk image is malformed", "database-damaged"},
	{"file is not a database", "database-damaged"},
	{"database or disk is full", "disk-full"},
	{"no space left on device", "disk-full"},
	{"unable to open database file", "database-access"},
	{"readonly database", "database-access"},
	{"not writable by uid", "database-access"},
}

// startCauses only mean what they say here when the process could not start.
var startCauses = []rule{
	{"cannot listen on", "port-in-use"},
	{"PUID", "container-user"},
	{"PGID", "container-user"},
	{"UMASK", "container-user"},
	{"read config ", "configuration"},
	{"parse config ", "configuration"},
	{"invalid log_", "configuration"},
	{"retention.", "configuration"},
	{`sensor "`, "configuration"},
	{`channel "`, "configuration"},
	{`site "`, "configuration"},
}

// messages maps what the program says to a topic, by the start of the message. The
// first match wins. A test holds every one of them against the source.
var messages = []rule{
	{"build notifier", "alert-delivery"},
	{"load alert channels", "database"},
	{"load escalation channels", "database"},
	{"weekly report failed", "weekly-report"},
	{"syslog receiver could not start", "syslog-port"},
	{"scheduled backup failed", "backup"},
	{"could not prune an old backup", "backup"},
	{"backup export truncated", "backup"},
	{"backup download interrupted", "backup"},
	{"could not create a scratch folder", "scratch-folder"},
	{"could not point SQLite", "scratch-folder"},
	{"PUID, PGID", "container-user"},
	{"the Docker socket is mounted, but", "docker-socket"},
	{"login locked out", "sign-in-locked"},
	{"sign-ins to one account locked out", "sign-in-locked"},
	{"second factor locked out", "sign-in-locked"},
	{"no user account yet", "no-account"},
	{"slow request", "slow-request"},
	{"slow answer from a device or service", "slow-answer"},
	{"http request failed", "request-failed"},
	{"store ", "database"},
	{"read ", "database"},
	{"open incident", "database"},
	{"close ", "database"},
	{"could not store", "database"},
	{"could not record", "database"},
	{"could not write the audit log", "database"},
	{"maintenance pass failed", "database"},
}

func topicFor(msg, cause string) string {
	// The error of an alert is what the other side answered, and says nothing about
	// this machine's disk or database.
	if msg == "alert delivery failed" {
		return "alert-delivery"
	}
	for _, r := range causes {
		if strings.Contains(cause, r.text) {
			return r.topic
		}
	}
	if msg == StartFailed {
		for _, r := range startCauses {
			if strings.Contains(cause, r.text) {
				return r.topic
			}
		}
		return "startup"
	}
	for _, r := range messages {
		if strings.HasPrefix(msg, r.text) {
			return r.topic
		}
	}
	return "internal"
}
