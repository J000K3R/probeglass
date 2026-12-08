package main

import (
	"strings"
	"testing"
)

func TestShorten(t *testing.T) {
	cases := map[string]string{
		"Synology Incorporated":                                 "Synology",
		"AVM Audiovisuelles Marketing und Computersysteme GmbH": "AVM (FRITZ!)",
		"Hewlett Packard Enterprise":                            "HPE",
		"Hewlett Packard":                                       "HP",
		"Shenzhen Something Technology Co.,Ltd":                 "Shenzhen Something Technology",
		"Raspberry Pi Trading Ltd":                              "Raspberry Pi",
	}
	for in, want := range cases {
		if got := shorten(in); got != want {
			t.Errorf("shorten(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRead(t *testing.T) {
	table, err := read(strings.NewReader("Registry,Assignment,Organization Name,Organization Address\n" + //nolint:misspell // the IEEE header is American
		"MA-L,0011D8,\"Synology Incorporated\",\"Taipei TW\"\n"))
	if err != nil || table["0011D8"] != "Synology" {
		t.Fatalf("table=%v err=%v", table, err)
	}
}
