package intune

import (
	"testing"
	"time"
)

func TestPlausibleSerial(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"CTSOLT0001", "CTSOLT0001"},
		{" 5CG1234ABC ", "5CG1234ABC"},
		{"R9ABCDEF", "R9ABCDEF"},
		{"", ""}, {"0", ""}, {"None", ""}, {"none", ""}, {"N/A", ""}, {"Default string", ""},
		{"DEFAULT STRING", ""}, {"To be filled by O.E.M.", ""}, {"To Be Filled By O.E.M", ""},
		{"System Serial Number", ""}, {"Not Specified", ""}, {"Chassis Serial Number", ""},
		{"0000000000", ""}, {"00000000-0000", ""}, {"FFFFFFFF", ""}, {"xxxxxxxxxxxx", ""},
		{"abc", ""}, {"1234", "1234"}, {"123456789", ""}, {"0123456789", ""}, {"unknown", ""},
		{"-", ""}, {"....", ""}, {"0000A", ""},
	} {
		if got := plausibleSerial(tc.in); got != tc.want {
			t.Errorf("plausibleSerial(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPlausibleGUID(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "",
		"00000000-0000-0000-0000-000000000000": "",
		"AAAAAAAA-0000-4000-8000-000000000001": "aaaaaaaa-0000-4000-8000-000000000001",
	} {
		if got := plausibleGUID(in); got != want {
			t.Errorf("plausibleGUID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRoleOf(t *testing.T) {
	for _, tc := range []struct{ os, model, want string }{
		{"iOS", "iPhone 15", "phone"},
		{"iOS", "iPad Pro 11-inch", "tablet"},
		{"iPadOS", "", "tablet"},
		{"Android", "Pixel 8", "phone"},
		{"Android", "SM-X710", "tablet"},
		{"Android", "SM-T220", "tablet"},
		{"Android", "Galaxy Tab S9", "tablet"},
		{"Android", "Pixel Tablet", "tablet"},
		{"Android", "SM-S921B", "phone"},
		{"Android (work profile)", "SM-S921B", "phone"},
		{"Windows", "Latitude 7440", "laptop"},
		{"Windows", "OptiPlex 7010 SFF", "desktop"},
		{"Windows", "ThinkCentre M70q", "desktop"},
		{"Windows", "Virtual Machine", "other"},
		{"Windows", "Surface Hub 2S", "other"},
		{"Windows", "", "laptop"},
		{"macOS", "MacBook Pro (14-inch, 2023)", "laptop"},
		{"macOS", "Mac mini (2023)", "desktop"},
		{"macOS", "iMac (24-inch)", "desktop"},
		{"macOS", "Mac Studio", "desktop"},
		{"MacMDM", "MacBook Air", "laptop"},
		{"MacMDM", "Mac mini", "desktop"},
		{"Linux", "XPS 13", "laptop"},
		{"ChromeOS", "Chromebox", "desktop"},
		{"", "", "other"},
		{"HoloLens", "HoloLens 2", "other"},
	} {
		if got := roleOf(tc.os, tc.model, ""); got != tc.want {
			t.Errorf("roleOf(%q, %q) = %q, want %q", tc.os, tc.model, got, tc.want)
		}
	}
}

func TestComplianceAndOwnership(t *testing.T) {
	for in, want := range map[string]string{
		"compliant": "compliant", "noncompliant": "noncompliant", "inGracePeriod": "in_grace_period",
		"configManager": "config_manager", "conflict": "conflict", "error": "error", "unknown": "unknown", "": "unknown", "novel": "unknown",
	} {
		if got := complianceOf(in); got != want {
			t.Errorf("complianceOf(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"Company": "company", "personal": "personal", "": "unknown", "x": "unknown"} {
		if got := ownershipOf(in); got != want {
			t.Errorf("ownershipOf(%q) = %q, want %q", in, got, want)
		}
	}
	yes, no := true, false
	for _, tc := range []struct {
		c, m *bool
		want string
	}{{&yes, &yes, "compliant"}, {&no, &yes, "noncompliant"}, {&no, &no, "unknown"}, {nil, &yes, "unknown"}, {&no, nil, "unknown"}} {
		if got := entraCompliance(&entraDevice{IsCompliant: tc.c, IsManaged: tc.m}); got != tc.want {
			t.Errorf("entraCompliance = %q, want %q", got, tc.want)
		}
	}
}

func TestParseTime(t *testing.T) {
	if !parseTime("0001-01-01T00:00:00Z").IsZero() || !parseTime("").IsZero() || !parseTime("yesterday").IsZero() {
		t.Error("a Graph 'never', an empty or an unparsable time must be the zero time")
	}
	if got := parseTime("2026-12-09T08:30:00+01:00"); !got.Equal(time.Date(2026, 12, 9, 7, 30, 0, 0, time.UTC)) {
		t.Errorf("got %v", got)
	}
}

func TestLooksLikeEmail(t *testing.T) {
	for in, want := range map[string]bool{"a@b.example": true, "": false, "nobody": false, "a b@c.example": false, "a@b": false, "a@b.example;c@d.example": false} {
		if looksLikeEmail(in) != want {
			t.Errorf("looksLikeEmail(%q) != %v", in, want)
		}
	}
}

func TestStrDecoding(t *testing.T) {
	var d managedDevice
	if err := jsonUnmarshal(`{"deviceName":null,"model":{"x":1},"osVersion":14,"serialNumber":" abc "}`, &d); err != nil {
		t.Fatal(err)
	}
	if d.DeviceName != "" || d.Model != "" || d.OSVersion != "14" || d.SerialNumber != "abc" {
		t.Errorf("%+v", d)
	}
}
