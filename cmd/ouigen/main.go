// Command ouigen turns the IEEE's MA-L registry (oui.csv) into the compressed
// vendor table the network scan embeds: one "AABBCC<TAB>Name" line per prefix,
// with the company name shortened to what a person would call it.
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

func main() {
	in := flag.String("in", "oui.csv", "the IEEE MA-L registry as CSV")
	out := flag.String("out", "internal/scan/oui/oui.tsv.gz", "where to write the table")
	flag.Parse()
	if err := run(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, "ouigen:", err)
		os.Exit(1)
	}
}

func run(inPath, outPath string) error {
	f, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer f.Close()
	table, err := read(f)
	if err != nil {
		return err
	}
	if len(table) < 1000 {
		return fmt.Errorf("only %d prefixes in %s: is it the IEEE CSV?", len(table), inPath)
	}
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	o, err := os.Create(outPath)
	if err != nil {
		return err
	}
	zw, _ := gzip.NewWriterLevel(o, gzip.BestCompression)
	w := bufio.NewWriter(zw)
	for _, k := range keys {
		fmt.Fprintf(w, "%s\t%s\n", k, table[k])
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	fmt.Printf("ouigen: %d prefixes written to %s\n", len(keys), outPath)
	return o.Close()
}

func read(r io.Reader) (map[string]string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	table := map[string]string{}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return table, nil
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 3 || len(rec[1]) != 6 || rec[1] == "Assignment" {
			continue
		}
		if name := shorten(rec[2]); name != "" {
			table[strings.ToUpper(rec[1])] = name
		}
	}
}

// overrides name the makers whose registered name says little to a reader.
var overrides = map[string]string{
	"avm audiovisuelles marketing und computersysteme": "AVM (FRITZ!)",
	"avm gmbh":                   "AVM (FRITZ!)",
	"hon hai precision":          "Foxconn",
	"espressif":                  "Espressif (ESP32/ESP8266)",
	"raspberry pi":               "Raspberry Pi",
	"american power conversion":  "APC",
	"shenzhen ittead":            "Sonoff (iTead)",
	"allterco robotics":          "Shelly",
	"signify":                    "Philips Hue (Signify)",
	"proxmox server solutions":   "Proxmox (VM)",
	"hewlett packard enterprise": "HPE",
	"hp inc":                     "HP",
	"hewlett packard":            "HP",
	"intel corporate":            "Intel",
	"realtek semiconductor":      "Realtek",
	"micro-star":                 "MSI",
	"giga-byte":                  "Gigabyte",
	"asustek computer":           "ASUS",
	"tp-link":                    "TP-Link",
	"ubiquiti":                   "Ubiquiti",
	"samsung electronics":        "Samsung",
	"lg electronics":             "LG",
	"sony interactive":           "Sony PlayStation",
	"nintendo":                   "Nintendo",
	"amazon technologies":        "Amazon",
	"google":                     "Google",
	"sonos":                      "Sonos",
	"synology":                   "Synology",
	"qnap":                       "QNAP",
	"apple":                      "Apple",
	"seiko epson":                "Epson",
	"brother industries":         "Brother",
	"xiaomi":                     "Xiaomi",
	"murata manufacturing":       "Murata",
	"azurewave":                  "AzureWave",
	"liteon":                     "Lite-On",
	"tuya smart":                 "Tuya",
	"vmware":                     "VMware (VM)",
	"microsoft":                  "Microsoft",
	"dell":                       "Dell",
	"lenovo":                     "Lenovo",
	"cisco systems":              "Cisco",
	"netgear":                    "Netgear",
	"zyxel":                      "Zyxel",
	"d-link":                     "D-Link",
	"devolo":                     "devolo",
	"eq-3":                       "eQ-3 (Homematic)",
	"routerboard.com":            "MikroTik", //nolint:misspell // MikroTik
	"mikrotikls":                 "MikroTik", //nolint:misspell // MikroTik
	"bosch":                      "Bosch",
	"nuki":                       "Nuki",
	"tado":                       "tado",
	"canon":                      "Canon",
	"kyocera":                    "Kyocera",
	"ring":                       "Ring",
	"roku":                       "Roku",
	"huawei":                     "Huawei",
	"oneplus":                    "OnePlus",
	"motorola":                   "Motorola",
	"guangdong oppo":             "Oppo",
	"vivo mobile":                "vivo",
}

var suffixes = []string{
	" co., ltd.", " co.,ltd.", " co., ltd", " co.,ltd", " co. ltd", " co ltd", " corporation",
	" corp.", " corp", " incorporated", " inc.", " inc", " gmbh & co. kg", " gmbh & co kg",
	" gmbh", " ag", " limited", " ltd.", " ltd", " llc", " l.l.c.", " s.a.", " sa", " b.v.",
	" bv", " oy", " ab", " a/s", " s.r.l.", " srl", " s.p.a.", " spa", " pty", " plc",
	" sas", " se", " kg", " co.", ",",
}

// shorten maps a registered company name to a readable one.
func shorten(raw string) string {
	name := strings.Join(strings.Fields(raw), " ")
	lower := strings.ToLower(name)
	// The longest matching prefix wins, so HPE is not filed under HP.
	best := ""
	for prefix := range overrides {
		if strings.HasPrefix(lower, prefix) && len(prefix) > len(best) {
			best = prefix
		}
	}
	if best != "" {
		return overrides[best]
	}
	for changed := true; changed; {
		changed = false
		lower = strings.ToLower(name)
		for _, s := range suffixes {
			if strings.HasSuffix(lower, s) && len(name) > len(s)+1 {
				name = strings.TrimSpace(name[:len(name)-len(s)])
				changed = true
				break
			}
		}
	}
	return name
}
