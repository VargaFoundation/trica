package intune

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/graalsystems/trica/pkg/sdk"
)

// snapshot is what one run read.
type snapshot struct {
	managed []managedDevice
	entra   []entraDevice
	// haveEntra says the Entra list was read (options.entra_devices and the
	// call answered).
	haveEntra bool
}

type builder struct {
	b        *sdk.Batch
	warnings []string
	people   map[string]bool
}

func (x *builder) warn(format string, a ...any) {
	x.warnings = append(x.warnings, fmt.Sprintf(format, a...))
}

// build turns a snapshot into objects and relations of b: one device per
// Intune record, and one per Entra device Intune does not manage; the two
// views of a device that Intune manages are one object, joined by the Entra
// device id (azureADDeviceId = deviceId).
func build(b *sdk.Batch, s *snapshot) []string {
	x := &builder{b: b, people: map[string]bool{}}

	// One Entra id belongs to one device. Re-enrolling a laptop leaves two
	// Intune records with the same azureADDeviceId: the newest sync keeps the
	// identity, the other is a device of its own (it is stale, and the
	// absence sweep will retire it).
	managed := append([]managedDevice(nil), s.managed...)
	sort.SliceStable(managed, func(i, j int) bool {
		ti, tj := parseTime(string(managed[i].LastSyncDateTime)), parseTime(string(managed[j].LastSyncDateTime))
		return ti.After(tj)
	})
	entraRef := map[string]string{} // entra device id -> ref
	seenIntune := map[string]bool{}
	for i := range managed {
		d := &managed[i]
		id := string(d.ID)
		if id == "" {
			x.warn("a managed device has no id: skipped")
			continue
		}
		if seenIntune[id] {
			continue
		}
		seenIntune[id] = true
		ref := "device/intune/" + id
		eid := plausibleGUID(string(d.AzureADDeviceID))
		if eid != "" {
			if _, dup := entraRef[eid]; dup {
				x.warn("managed device %s shares its Entra device id with a more recently synchronised record: it keeps its Intune identity only", id)
				eid = ""
			} else {
				entraRef[eid] = ref
			}
		}
		x.managedDevice(ref, d, eid)
	}

	for i := range s.entra {
		d := &s.entra[i]
		eid := plausibleGUID(string(d.DeviceID))
		if eid == "" {
			continue
		}
		if p := string(d.ProfileType); p != "" && !strings.EqualFold(p, "RegisteredDevice") {
			continue // a printer, a shared or IoT device, a secure VM: not someone's equipment
		}
		ref, merged := entraRef[eid]
		if !merged {
			ref = "device/entra/" + eid
			if _, dup := x.b.Lookup(ref); dup {
				continue
			}
		}
		x.entraDevice(ref, d, eid, merged)
	}
	return x.warnings
}

func (x *builder) managedDevice(ref string, d *managedDevice, eid string) {
	o := x.b.Object(ref, "device")
	o.Identify("intune_device_id", string(d.ID))
	o.Identify("entra_device_id", eid)
	o.Identify("serial", plausibleSerial(string(d.SerialNumber)))
	o.Identify("name", string(d.DeviceName))
	o.Set("vendor", string(d.Manufacturer))
	o.Set("model", string(d.Model))
	o.Set("os_name", string(d.OperatingSystem))
	o.Set("os_version", string(d.OSVersion))
	if d.PhysicalMemory != nil && *d.PhysicalMemory > 0 {
		o.Set("memory_bytes", *d.PhysicalMemory)
	}
	o.Set("role", roleOf(string(d.OperatingSystem), string(d.Model), string(d.Manufacturer)))
	o.Set("compliance", complianceOf(string(d.ComplianceState)))
	o.Set("ownership", ownershipOf(string(d.OwnerType)))
	if t := parseTime(string(d.LastSyncDateTime)); !t.IsZero() {
		o.Set("last_check_in", t)
	}
	if t := parseTime(string(d.EnrolledDateTime)); !t.IsZero() {
		o.Set("enrolled_at", t)
	}
	if d.IsEncrypted != nil {
		o.Set("encrypted", *d.IsEncrypted)
	}
	o.Set("management", "intune")

	email := strings.ToLower(string(d.EmailAddress))
	if !looksLikeEmail(email) {
		email = strings.ToLower(string(d.UserPrincipalName))
	}
	if looksLikeEmail(email) {
		pref := "person/" + email
		if !x.people[pref] {
			x.people[pref] = true
			p := x.b.Object(pref, "person").Identify("email", email)
			p.Set("name", string(d.UserDisplayName))
		}
		x.b.Relate("used_by", ref, pref)
	}
}

// entraDevice adds what Entra ID knows. When the device is also managed by
// Intune (merged), Intune's values stand and only what it does not say is
// filled in; the object is the same.
func (x *builder) entraDevice(ref string, d *entraDevice, eid string, merged bool) {
	o := x.b.Object(ref, "device")
	if !merged {
		o.Identify("entra_device_id", eid)
		o.Identify("name", string(d.DisplayName))
		o.Set("management", "entra")
		o.Set("role", roleOf(string(d.OperatingSystem), string(d.Model), string(d.Manufacturer)))
		if t := parseTime(string(d.ApproximateLastSignInDateTime)); !t.IsZero() {
			o.Set("last_check_in", t)
		}
		o.Set("compliance", entraCompliance(d))
		o.Set("ownership", ownershipOf(string(d.DeviceOwnership)))
	}
	fill := func(key string, v string) {
		if _, has := o.Attributes[key]; !has {
			o.Set(key, v)
		}
	}
	fill("vendor", string(d.Manufacturer))
	fill("model", string(d.Model))
	fill("os_name", string(d.OperatingSystem))
	fill("os_version", string(d.OperatingSystemVersion))
	if _, has := o.Attributes["enrolled_at"]; !has {
		if t := parseTime(string(d.RegistrationDateTime)); !t.IsZero() {
			o.Set("enrolled_at", t)
		}
	}
}

func entraCompliance(d *entraDevice) string {
	switch {
	case d.IsCompliant != nil && *d.IsCompliant:
		return "compliant"
	case d.IsCompliant != nil && d.IsManaged != nil && *d.IsManaged:
		return "noncompliant"
	}
	return "unknown"
}

func complianceOf(s string) string {
	switch strings.ToLower(s) {
	case "compliant":
		return "compliant"
	case "noncompliant":
		return "noncompliant"
	case "ingraceperiod":
		return "in_grace_period"
	case "configmanager":
		return "config_manager"
	case "conflict":
		return "conflict"
	case "error":
		return "error"
	}
	return "unknown"
}

func ownershipOf(s string) string {
	switch strings.ToLower(s) {
	case "company":
		return "company"
	case "personal":
		return "personal"
	}
	return "unknown"
}

var emailPattern = regexp.MustCompile(`^[^@\s,;]+@[^@\s,;]+\.[^@\s,;]+$`)

func looksLikeEmail(s string) bool { return emailPattern.MatchString(s) }

// parseTime reads a Graph timestamp. Graph writes 0001-01-01T00:00:00Z for
// "never": that, and anything unparsable, is the zero time.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t.UTC()
}

var (
	tabletModel  = regexp.MustCompile(`(?i)ipad|tablet|\btab\b|\bpad\b|\bsm-[tx]\d|mediapad|matepad|\btb-?\d`)
	desktopModel = regexp.MustCompile(`(?i)optiplex|desktop|\btower\b|small form|\bsff\b|\bmini pc\b|all-in-one|\baio\b|prodesk|elitedesk|thinkcentre|thinkstation|veriton|\bimac\b|mac ?mini|mac studio|mac pro\b|chromebox|chromebase|\bnuc\b`)
	virtualModel = regexp.MustCompile(`(?i)virtual machine|vmware|virtualbox|\bkvm\b|qemu|hyper-v|cloud ?pc|parallels`)
)

// roleOf derives a device role. The v1.0 managed device has no chassis type
// (the beta one has), so the role comes from the operating system and the
// model, never from the name:
//   - iOS, iPadOS and Android: a phone, unless the model says tablet;
//   - Windows, macOS, Linux and ChromeOS: a desktop when the model says so
//     (Mac mini, iMac, OptiPlex, ThinkCentre, ...), a virtual machine is
//     "other", and everything else is a laptop: most managed Windows and
//     macOS machines are, and a wrong guess only costs a word on a page,
//     where a wrong "other" would hide the device from the laptop filter;
//   - anything else (HoloLens, Surface Hub, unknown): other.
func roleOf(os, model, _ string) string {
	o := strings.ToLower(os)
	switch {
	case strings.HasPrefix(o, "ipados"):
		return "tablet"
	case strings.HasPrefix(o, "ios"), strings.HasPrefix(o, "iphone"):
		if tabletModel.MatchString(model) {
			return "tablet"
		}
		return "phone"
	case strings.HasPrefix(o, "android"):
		if tabletModel.MatchString(model) {
			return "tablet"
		}
		return "phone"
	case strings.HasPrefix(o, "windows"), strings.HasPrefix(o, "mac"), strings.HasPrefix(o, "linux"), strings.HasPrefix(o, "chrome"):
		switch {
		case virtualModel.MatchString(model):
			return "other"
		case strings.Contains(strings.ToLower(model), "hololens"), strings.Contains(strings.ToLower(model), "surface hub"):
			return "other"
		case desktopModel.MatchString(model):
			return "desktop"
		}
		return "laptop"
	}
	return "other"
}
