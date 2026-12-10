package intune

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/collect/collecttest"
	"github.com/graalsystems/trica/pkg/sdk"
)

func attrEq(t *testing.T, o *sdk.Object, want map[string]any) {
	t.Helper()
	for k, w := range want {
		if got := o.Attributes[k]; got != w {
			t.Errorf("%v: %s = %v (%T), want %v", o.Identity, k, got, got, w)
		}
	}
}

func TestIntuneOnlyMapping(t *testing.T) {
	f := newFake(t)
	b := runTarget(t, f.Target("contoso", nil))
	if b.Scope != sdk.ScopeFull || b.Confidence != sdk.Observed || b.Source != "intune:contoso" {
		t.Fatalf("batch %s %s %s", b.Source, b.Scope, b.Confidence)
	}
	if !b.Health.OK {
		t.Fatalf("health %+v", b.Health)
	}
	if n := len(collecttest.Objects([]*sdk.Batch{b}, "device")); n != 6 {
		t.Fatalf("%d devices, want 6 (three pages)", n)
	}

	lt := device(t, b, "intune_device_id", "11111111-0000-4000-8000-000000000001")
	if lt.Identity["serial"] != "CTSOLT0001" || lt.Identity["entra_device_id"] != "aaaaaaaa-0000-4000-8000-000000000001" || lt.Identity["name"] != "CONTOSO-LT-001" {
		t.Errorf("identity %v", lt.Identity)
	}
	attrEq(t, lt, map[string]any{
		"role": "laptop", "vendor": "Dell Inc.", "model": "Latitude 7440", "os_name": "Windows", "os_version": "10.0.26100.2314",
		"compliance": "compliant", "ownership": "company", "encrypted": true, "management": "intune", "memory_bytes": int64(17179869184),
		"last_check_in": time.Date(2026, 12, 9, 7, 30, 0, 0, time.UTC), "enrolled_at": time.Date(2026, 3, 2, 8, 15, 0, 0, time.UTC),
	})

	mac := device(t, b, "intune_device_id", "11111111-0000-4000-8000-000000000002")
	attrEq(t, mac, map[string]any{"role": "laptop", "compliance": "in_grace_period"})
	if _, has := mac.Attributes["memory_bytes"]; has {
		t.Error("memory_bytes set from a 0 reading")
	}

	// A placeholder serial is no identity: two such machines must not merge.
	dt := device(t, b, "intune_device_id", "11111111-0000-4000-8000-000000000003")
	if _, has := dt.Identity["serial"]; has {
		t.Errorf("placeholder serial became an identity: %v", dt.Identity)
	}
	attrEq(t, dt, map[string]any{"role": "desktop", "compliance": "noncompliant", "encrypted": false})
	lt6 := device(t, b, "intune_device_id", "11111111-0000-4000-8000-000000000006")
	if _, has := lt6.Identity["serial"]; has {
		t.Errorf("'Default string' became an identity: %v", lt6.Identity)
	}
	for _, k := range []string{"last_check_in", "enrolled_at", "encrypted"} {
		if _, has := lt6.Attributes[k]; has {
			t.Errorf("%s set from a Graph 'never' or null", k)
		}
	}

	// The all-zero Entra id is not an identity either; the iPhone is personal.
	ph := device(t, b, "intune_device_id", "11111111-0000-4000-8000-000000000004")
	if _, has := ph.Identity["entra_device_id"]; has {
		t.Errorf("all-zero GUID became an identity: %v", ph.Identity)
	}
	attrEq(t, ph, map[string]any{"role": "phone", "ownership": "personal"})
	attrEq(t, device(t, b, "intune_device_id", "11111111-0000-4000-8000-000000000005"), map[string]any{"role": "tablet", "compliance": "config_manager"})

	// People: lower-cased e-mail, the UPN when the e-mail is empty, none
	// when there is neither; Alice has two devices and is one person.
	if n := len(collecttest.Objects([]*sdk.Batch{b}, "person")); n != 3 {
		t.Errorf("%d people, want 3", n)
	}
	alice := collecttest.Find([]*sdk.Batch{b}, "person", "email", "alice.martin@contoso.example")
	if alice == nil || alice.Attributes["name"] != "Alice Martin" {
		t.Fatalf("alice: %+v", alice)
	}
	if collecttest.Find([]*sdk.Batch{b}, "person", "email", "bob.durand@contoso.example") == nil {
		t.Error("the UPN was not used when emailAddress is empty")
	}
	used := collecttest.Relations([]*sdk.Batch{b}, "used_by")
	if len(used) != 5 {
		t.Errorf("%d used_by relations, want 5 (the device with no user has none)", len(used))
	}
	for _, r := range used {
		if r.To.Ref == "" || !strings.HasPrefix(r.To.Ref, "person/") || r.Confidence != "" {
			t.Errorf("relation %+v", r)
		}
	}

	// Entra was not asked for.
	for _, r := range f.Requests() {
		if strings.HasPrefix(r.Path, "/v1.0/devices") {
			t.Errorf("entra_devices off, yet %s was read", r.Path)
		}
	}
}

func TestEntraDevicesMergeWithIntune(t *testing.T) {
	f := newFake(t)
	b := runTarget(t, f.Target("contoso", map[string]any{"entra_devices": true}))
	// 6 Intune + 1 Entra-only (BYOD07); the printer is left out; 001 and 002
	// are one object each, not two.
	if n := len(collecttest.Objects([]*sdk.Batch{b}, "device")); n != 7 {
		t.Fatalf("%d devices, want 7", n)
	}
	lt := device(t, b, "entra_device_id", "aaaaaaaa-0000-4000-8000-000000000001")
	if lt.Identity["intune_device_id"] != "11111111-0000-4000-8000-000000000001" {
		t.Errorf("the Entra view of 001 is not its Intune object: %v", lt.Identity)
	}
	attrEq(t, lt, map[string]any{"management": "intune", "compliance": "compliant", "os_version": "10.0.26100.2314"})

	only := device(t, b, "entra_device_id", "aaaaaaaa-0000-4000-8000-000000000007")
	if _, has := only.Identity["intune_device_id"]; has {
		t.Errorf("entra-only device has an intune id: %v", only.Identity)
	}
	attrEq(t, only, map[string]any{
		"management": "entra", "ownership": "personal", "compliance": "unknown", "role": "laptop",
		"vendor": "LENOVO", "model": "ThinkPad T14", "last_check_in": time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC),
	})
	if used := collecttest.Relations([]*sdk.Batch{b}, "used_by"); len(used) != 5 {
		t.Errorf("an Entra-only device has no user in this view, got %d relations", len(used))
	}
	if collecttest.Find([]*sdk.Batch{b}, "device", "entra_device_id", "aaaaaaaa-0000-4000-8000-000000000008") != nil {
		t.Error("a Printer profile became a device")
	}
}

// A failed Entra list leaves the Intune view whole but withdraws nothing.
func TestEntraFailureIsPartial(t *testing.T) {
	f := newFake(t)
	f.Status("/v1.0/devices", 403)
	b := runTarget(t, f.Target("contoso", map[string]any{"entra_devices": true}))
	if b.Scope != sdk.ScopePartial || b.Health.OK {
		t.Fatalf("scope %s, health %+v", b.Scope, b.Health)
	}
	if !strings.Contains(b.Health.Error, "Device.Read.All") {
		t.Errorf("health error does not name the permission: %q", b.Health.Error)
	}
	if n := len(collecttest.Objects([]*sdk.Batch{b}, "device")); n != 6 {
		t.Errorf("%d devices, want the 6 of Intune", n)
	}
}

func TestTwoRecordsOneEntraID(t *testing.T) {
	f := newFake(t)
	f.Body("/v1.0/deviceManagement/managedDevices", `{"value":[
	 {"id":"old","deviceName":"A","serialNumber":"CTSO0000A1","azureADDeviceId":"aaaaaaaa-0000-4000-8000-0000000000ff","lastSyncDateTime":"2026-01-01T00:00:00Z"},
	 {"id":"new","deviceName":"A","serialNumber":"CTSO0000A1","azureADDeviceId":"aaaaaaaa-0000-4000-8000-0000000000ff","lastSyncDateTime":"2026-12-01T00:00:00Z"}]}`)
	b := runTarget(t, f.Target("contoso", nil))
	if device(t, b, "intune_device_id", "new").Identity["entra_device_id"] == "" {
		t.Error("the newest record lost the Entra identity")
	}
	if _, has := device(t, b, "intune_device_id", "old").Identity["entra_device_id"]; has {
		t.Error("two Intune records claim the same Entra identity")
	}
	if len(b.Health.Warnings) != 1 {
		t.Errorf("warnings %v", b.Health.Warnings)
	}
}

func TestRunHealthFailures(t *testing.T) {
	t.Run("wrong secret", func(t *testing.T) {
		f := newFake(t)
		f.RejectSecret()
		b := runTarget(t, f.Target("contoso", nil))
		if b.Health.OK || !strings.Contains(b.Health.Error, "AADSTS7000215") || !strings.Contains(b.Health.Error, "invalid_client") {
			t.Fatalf("health %+v", b.Health)
		}
		if len(b.Objects) != 0 || b.Scope != sdk.ScopePartial {
			t.Error("a failed run must withdraw nothing")
		}
		for _, leak := range []string{FakeSecret, FakeToken, "SECRET-BODY-MARKER", "Trace ID"} {
			if strings.Contains(b.Health.Error, leak) {
				t.Errorf("health error leaks %q: %s", leak, b.Health.Error)
			}
		}
	})
	t.Run("403 names the permission", func(t *testing.T) {
		f := newFake(t)
		f.Status("/v1.0/deviceManagement/managedDevices", 403)
		b := runTarget(t, f.Target("contoso", nil))
		if b.Health.OK || !strings.Contains(b.Health.Error, "DeviceManagementManagedDevices.Read.All") || !strings.Contains(b.Health.Error, "admin consent") {
			t.Fatalf("health %+v", b.Health)
		}
		if strings.Contains(b.Health.Error, "SECRET-BODY-MARKER") {
			t.Error("the response body reached the health message")
		}
	})
	t.Run("401", func(t *testing.T) {
		f := newFake(t)
		f.Status("/v1.0/deviceManagement/managedDevices", 401)
		b := runTarget(t, f.Target("contoso", nil))
		if b.Health.OK || !strings.Contains(b.Health.Error, "HTTP 401") {
			t.Fatalf("health %+v", b.Health)
		}
	})
	t.Run("secret file missing", func(t *testing.T) {
		f := newFake(t)
		tg := f.Target("contoso", nil)
		tg.Password = "file:/nonexistent/secret"
		if b := runTarget(t, tg); b.Health.OK {
			t.Fatal("ok without a secret")
		}
	})
	t.Run("empty secret", func(t *testing.T) {
		f := newFake(t)
		tg := f.Target("contoso", nil)
		t.Setenv("INTUNE_TEST_EMPTY", "")
		tg.Password = "env:INTUNE_TEST_EMPTY"
		if b := runTarget(t, tg); b.Health.OK || !strings.Contains(b.Health.Error, "empty") {
			t.Fatalf("health %+v", b.Health)
		}
	})
}

func TestThrottledThenSuccess(t *testing.T) {
	f := newFake(t)
	f.Throttle("/v1.0/deviceManagement/managedDevices", 2, "0")
	b := runTarget(t, f.Target("contoso", nil))
	if !b.Health.OK || len(collecttest.Objects([]*sdk.Batch{b}, "device")) != 6 {
		t.Fatalf("health %+v", b.Health)
	}
	n := 0
	for _, r := range f.Requests() {
		if r.Path == "/v1.0/deviceManagement/managedDevices" {
			n++
		}
	}
	if n != 2+3 { // two throttled and the first page, then pages 2 and 3
		t.Errorf("%d requests to the list, want 5", n)
	}
}

func TestOnlyReadsAndNeverLeaksTheSecret(t *testing.T) {
	f := newFake(t)
	runTarget(t, f.Target("contoso", map[string]any{"entra_devices": true}))
	posts := 0
	for _, r := range f.Requests() {
		if r.HasSecret {
			t.Errorf("the secret travelled in the URL or a header of %s %s", r.Method, r.Path)
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.Path, "/oauth2/v2.0/token"):
			posts++
		case r.Method != http.MethodGet:
			t.Errorf("%s %s: the collector sends GET only, besides the token request", r.Method, r.Path)
		case !r.TokenOK:
			t.Errorf("GET %s without the token", r.Path)
		case !strings.HasPrefix(r.Path, "/v1.0/deviceManagement/managedDevices") && !strings.HasPrefix(r.Path, "/v1.0/devices"):
			t.Errorf("GET %s is not an endpoint the collector reads", r.Path)
		}
	}
	if posts != 1 {
		t.Errorf("%d token requests, want 1 per run", posts)
	}
}

// What identifies a person's phone is never decoded, so never emitted.
func TestPrivacyAllowList(t *testing.T) {
	f := newFake(t)
	f.Body("/v1.0/deviceManagement/managedDevices", `{"value":[{"id":"x1","deviceName":"P","serialNumber":"CTSOPRIV01","operatingSystem":"iOS","model":"iPhone 15",
	  "imei":"IMEI-MARKER-1","phoneNumber":"+330000PHONE-MARKER","wiFiMacAddress":"WIFI-MARKER","udid":"UDID-MARKER","iccid":"ICCID-MARKER","meid":"MEID-MARKER",
	  "activationLockBypassCode":"BYPASS-MARKER","subscriberCarrier":"CARRIER-MARKER","notes":"NOTES-MARKER","ethernetMacAddress":"ETH-MARKER"}]}`)
	b := runTarget(t, f.Target("contoso", nil))
	doc := fmt.Sprintf("%+v", b.Objects)
	for _, m := range []string{"IMEI-MARKER", "PHONE-MARKER", "WIFI-MARKER", "UDID-MARKER", "ICCID-MARKER", "MEID-MARKER", "BYPASS-MARKER", "CARRIER-MARKER", "NOTES-MARKER", "ETH-MARKER"} {
		if strings.Contains(doc, m) {
			t.Errorf("%s reached the batch", m)
		}
	}
	for _, field := range []string{"imei", "phoneNumber", "wiFiMacAddress", "udid", "iccid", "meid", "activationLockBypassCode", "ethernetMacAddress", "notes"} {
		if strings.Contains(selectManaged, field) {
			t.Errorf("$select asks for %s", field)
		}
	}
}

func TestDescriptor(t *testing.T) {
	d, ok := collect.Lookup(Kind)
	if !ok {
		t.Fatal("not registered")
	}
	fields, err := d.OptionFields()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range fields {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "tenant_id,client_id,login_address,entra_devices,page_size" {
		t.Errorf("options %v", names)
	}
}
