package model

import "testing"

func TestRedactTarget(t *testing.T) {
	for in, want := range map[string]string{
		"http://user:secret@host:8080/a?b=c": "http://user:xxxxx@host:8080/a?b=c",
		"http://user@host/":                  "http://user@host/",
		"https://host/path@v1":               "https://host/path@v1",
		"192.168.1.5:22":                     "192.168.1.5:22",
		"ups@192.168.1.5":                    "ups@192.168.1.5",
	} {
		if got := RedactTarget(in); got != want {
			t.Errorf("RedactTarget(%q) = %q, want %q", in, got, want)
		}
	}
}
