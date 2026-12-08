# MAC vendor table

`oui.tsv.gz` maps the first three bytes of a MAC address to the company the
IEEE assigned them to, one `AABBCC<TAB>Name` line each. The network scan uses
it to name a device's maker. It is generated from the IEEE registry. The IEEE site turns scripted downloads
away, so fetch https://standards-oui.ieee.org/oui/oui.csv in a browser, then:

    go run ./cmd/ouigen -in ~/Downloads/oui.csv -out internal/scan/oui/oui.tsv.gz

The registry grows by a few hundred prefixes a year; refreshing it before a
release now and then is plenty.

Without the file the scan still works; it shows the MAC address without a maker.
