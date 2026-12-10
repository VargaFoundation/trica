package main

import (
	"net/url"
	"testing"
)

// The fleet board asks for devices without the end-user roles (ADR 0073): the
// mock must honour the exclusion, or the home page shows no device at all.
func TestListHonoursRoleExclusion(t *testing.T) {
	a := &api{inv: buildInventory()}
	a.inv.add(object(0x7fff, "device", "laptop-01", 0, 0, obj{"role": "laptop"}))
	q := url.Values{"type": {"device"}, "q": {"-role:laptop,desktop,phone,tablet"}}
	items := a.list(q)["items"].([]obj)
	seen := map[string]bool{}
	for _, o := range items {
		seen[o["display"].(string)] = true
	}
	if !seen["srv-01"] {
		t.Errorf("srv-01 is missing from %v", seen)
	}
	if seen["laptop-01"] {
		t.Errorf("laptop-01 is listed although its role is excluded")
	}
}

func TestWithoutRoleExclusion(t *testing.T) {
	text, ex := withoutRoleExclusion("Srv -role:laptop,phone ")
	if text != "srv" || !ex["laptop"] || !ex["phone"] || len(ex) != 2 {
		t.Fatalf("got %q %v", text, ex)
	}
}
