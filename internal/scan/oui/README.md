# MAC vendor table

`oui.tsv.gz` maps the first three bytes of a MAC address to the company the
IEEE assigned them to, one `AABBCC<TAB>Name` line each. The network scan uses
it to name a device's maker. It is generated from the IEEE registry:

    curl -o /tmp/oui.csv https://standards-oui.ieee.org/oui/oui.csv
    go run ./cmd/ouigen -in /tmp/oui.csv -out internal/scan/oui/oui.tsv.gz

Without the file the scan still works; it shows the MAC address without a maker.
