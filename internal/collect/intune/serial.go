package intune

import "strings"

// placeholderSerials are what firmware and virtualisation report when nobody
// set a serial number, lower-cased. Two machines that share one must never
// become one device, so none of them is an identity.
var placeholderSerials = map[string]bool{
	"none": true, "n/a": true, "na": true, "null": true, "nil": true, "unknown": true,
	"default": true, "default string": true, "system serial number": true,
	"system serial#": true, "chassis serial number": true, "serial number": true,
	"serialnumber": true, "not specified": true, "not available": true,
	"not applicable": true, "unspecified": true, "to be filled by o.e.m.": true,
	"to be filled by oem": true, "oem": true, "o.e.m.": true, "123456789": true,
	"1234567890": true, "0123456789": true, "0123456789abcdef": true,
	"123456789012": true, "xxxxxxxxxx": true, "sn": true, "tbd": true,
}

// plausibleSerial returns the serial number to use as an identity, or "" when
// the value is empty or a placeholder: too short, all the same character,
// made of zeros and separators only, or a known default of a BIOS.
func plausibleSerial(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return ""
	}
	l := strings.ToLower(s)
	if placeholderSerials[l] || strings.HasPrefix(l, "to be filled") || strings.Contains(l, "o.e.m") {
		return ""
	}
	distinct := map[rune]bool{}
	for _, r := range l {
		switch r {
		case '0', '-', '.', ' ', '_', '/', '#':
		default:
			distinct[r] = true
		}
	}
	if len(distinct) <= 1 { // empty, zeros and separators, or one repeated character
		return ""
	}
	return s
}

// plausibleGUID returns the lower-cased GUID, or "" for an empty or all-zero
// one (Intune writes 00000000-0000-0000-0000-000000000000 for a device that
// is not registered in Entra ID).
func plausibleGUID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || strings.Trim(s, "0-") == "" {
		return ""
	}
	return s
}
