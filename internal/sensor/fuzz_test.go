package sensor

import "testing"

// Banners, NUT replies, SNMP values and targets come from devices or from a
// form; none of them may make a parser panic.

func FuzzSSHSoftware(f *testing.F) {
	f.Add("SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13")
	f.Add("SSH-")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		_ = sshSoftware(s)
		_ = greetingText(s, "up")
	})
}

func FuzzNutFields(f *testing.F) {
	f.Add(`VAR ups battery.charge "100"`)
	f.Add(`VAR ups ups.status "OL \"CHRG\""`)
	f.Add(`ERR ACCESS-DENIED`)
	f.Add(`"`)
	f.Fuzz(func(t *testing.T, line string) {
		_ = nutFields(line)
		_ = nutErr(line)
		_, _ = nutNum(line)
	})
}

func FuzzSNMPInput(f *testing.F) {
	f.Add("udp://10.0.0.1:161", ".1.3.6.1.2.1.1.3.0", []byte("text"))
	f.Add("[::1]:99999", "1..3", []byte{0, 1, 2, 0xff})
	f.Add("", "", []byte{})
	f.Fuzz(func(t *testing.T, target, oid string, value []byte) {
		_, _, _ = snmpTarget(target)
		if validOID(oid) {
			_ = normaliseOID(oid)
		}
		_, _ = snmpKnownFor(oid)
		_ = printableOrHex(value)
	})
}
