package intune

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/collect/runner"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
	"github.com/graalsystems/trica/pkg/sdk"
)

// These tests run the collector through the runner into the real reconcile
// engine on PostgreSQL: the batches are only worth something if the engine
// accepts them as they are, and the identities do what ADR 0073 says.

type pipeline struct {
	t      *testing.T
	f      *FakeIntune
	e      *reconcile.Engine
	st     *store.Store
	now    time.Time
	target collect.Target
}

func newPipeline(t *testing.T, options map[string]any) *pipeline {
	t.Helper()
	reg := schema.Builtin()
	st := testdb.New(t)
	f := newFake(t)
	p := &pipeline{t: t, f: f, st: st, now: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), target: f.Target("contoso", options)}
	p.e = &reconcile.Engine{Store: st, Schema: func() *schema.Registry { return reg }, Now: func() time.Time { return p.now }}
	return p
}

func (p *pipeline) run() *reconcile.Result {
	p.t.Helper()
	var results []*reconcile.Result
	r, err := runner.New(runner.Config{
		Targets: []collect.Target{p.target},
		Emitter: sdk.EmitterFunc(func(ctx context.Context, b *sdk.Batch) error {
			b.ObservedAt = p.now
			res, err := p.e.Apply(ctx, b, "", "")
			if err != nil {
				return err
			}
			results = append(results, res)
			return nil
		}),
		Jitter: -1,
	})
	if err != nil {
		p.t.Fatal(err)
	}
	r.RunOnce(context.Background())
	if len(results) != 1 {
		p.t.Fatalf("%d results, want 1", len(results))
	}
	return results[0]
}

func (p *pipeline) objects(typ string) []*store.Object {
	p.t.Helper()
	all, err := p.st.AllObjects(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	var out []*store.Object
	for _, o := range all {
		if o.Type == typ {
			out = append(out, o)
		}
	}
	return out
}

func (p *pipeline) device(display string) *store.Object {
	p.t.Helper()
	for _, o := range p.objects("device") {
		if o.Display == display {
			return o
		}
	}
	p.t.Fatalf("no device %q", display)
	return nil
}

func (p *pipeline) person(email string) *store.Object {
	p.t.Helper()
	for _, o := range p.objects("person") {
		if o.Attrs["email"] == email {
			return o
		}
	}
	p.t.Fatalf("no person %q", email)
	return nil
}

func (p *pipeline) related(typ, from, to string) bool {
	p.t.Helper()
	rels, err := p.st.CurrentRelations(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	for _, r := range rels {
		if r.Type == typ && r.FromID == from && r.ToID == to {
			return true
		}
	}
	return false
}

func (p *pipeline) relationCount(typ string) int {
	p.t.Helper()
	rels, err := p.st.CurrentRelations(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	n := 0
	for _, r := range rels {
		if r.Type == typ {
			n++
		}
	}
	return n
}

func TestEngineAcceptsTheBatch(t *testing.T) {
	p := newPipeline(t, nil)
	res := p.run()
	if len(res.Warnings) != 0 {
		t.Fatalf("engine warnings (a gap between the collector and the schema): %v", res.Warnings)
	}
	if got := len(p.objects("device")); got != 6 {
		t.Fatalf("%d devices, want 6", got)
	}
	if got := len(p.objects("person")); got != 3 {
		t.Errorf("%d people, want 3", got)
	}
	if n := p.relationCount("used_by"); n != 5 {
		t.Errorf("%d used_by, want 5", n)
	}
	lt := p.device("CONTOSO-LT-001")
	if lt.Attrs["role"] != "laptop" || lt.Attrs["compliance"] != "compliant" || lt.Attrs["serial"] != "CTSOLT0001" || lt.Attrs["encrypted"] != true {
		t.Errorf("laptop attributes %v", lt.Attrs)
	}
	if !p.related("used_by", lt.ID, p.person("alice.martin@contoso.example").ID) {
		t.Error("the laptop is not used by Alice")
	}
	// The two placeholder-serial devices stay two devices.
	for _, n := range []string{"CONTOSO-DT-003", "CONTOSO-LT-006"} {
		if _, has := p.device(n).Attrs["serial"]; has {
			t.Errorf("%s has a serial", n)
		}
	}
	var ok bool
	if err := p.st.Pool.QueryRow(context.Background(), `SELECT ok FROM source_health WHERE source = 'intune:contoso'`).Scan(&ok); err != nil || !ok {
		t.Errorf("source_health ok=%v err=%v", ok, err)
	}
	// Neither the secret nor the token reaches the store.
	all, _ := p.st.AllObjects(context.Background())
	for _, o := range all {
		doc, _ := json.Marshal(o)
		for _, s := range []string{FakeSecret, FakeToken} {
			if strings.Contains(string(doc), s) {
				t.Errorf("%s %s stores a credential", o.Type, o.Display)
			}
		}
	}
}

func TestSecondRunChangesNothing(t *testing.T) {
	for _, opts := range []map[string]any{nil, {"entra_devices": true}} {
		p := newPipeline(t, opts)
		p.run()
		res := p.run()
		if res.Created != 0 || res.ValuesChanged != 0 || res.RelationsOpened != 0 || res.RelationsClosed != 0 || len(res.Warnings) != 0 {
			t.Errorf("options %v, second run: %+v", opts, res)
		}
	}
}

// Intune alone, then Entra added: the Entra view of a managed device is the
// same object, and the Entra-only device is a new one.
func TestIntuneAndEntraAreOneDevice(t *testing.T) {
	p := newPipeline(t, nil)
	p.run()
	before := p.device("CONTOSO-LT-001").ID
	nBefore := len(p.objects("device"))

	p.target = p.f.Target("contoso", map[string]any{"entra_devices": true})
	p.now = p.now.Add(5 * time.Minute)
	res := p.run()
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings %v", res.Warnings)
	}
	if got := p.device("CONTOSO-LT-001").ID; got != before {
		t.Fatal("the Entra view created a second laptop")
	}
	if got := len(p.objects("device")); got != nBefore+1 {
		t.Errorf("%d devices, want %d (only the Entra-only one is new)", got, nBefore+1)
	}
	only := p.device("DESKTOP-BYOD07")
	if only.Attrs["management"] != "entra" || only.Attrs["entra_device_id"] != "aaaaaaaa-0000-4000-8000-000000000007" {
		t.Errorf("entra-only device %v", only.Attrs)
	}
}

// A person the catalog declares and Intune observes is one object.
func TestPersonDeclaredByTheCatalogIsTheObservedOne(t *testing.T) {
	p := newPipeline(t, nil)
	b := sdk.NewBatch("catalog:people", sdk.ScopeFull)
	b.Confidence = sdk.Declared
	b.ObservedAt = p.now
	b.Object("person/alice.martin@contoso.example", "person").Identify("email", "alice.martin@contoso.example").Set("phone", "+33 0 00 00 00 00")
	if _, err := p.e.Apply(context.Background(), b, "", ""); err != nil {
		t.Fatal(err)
	}
	declared := p.person("alice.martin@contoso.example").ID

	p.run()
	people := p.objects("person")
	if len(people) != 3 {
		t.Fatalf("%d people, want 3: the declared Alice must be the observed one", len(people))
	}
	alice := p.person("alice.martin@contoso.example")
	if alice.ID != declared {
		t.Fatal("Intune created a second Alice")
	}
	if alice.Attrs["name"] != "Alice Martin" || alice.Attrs["phone"] == nil {
		t.Errorf("alice %v: the declared phone and the observed name should both stand", alice.Attrs)
	}
	for _, dn := range []string{"CONTOSO-LT-001", "Alice iPhone"} {
		if !p.related("used_by", p.device(dn).ID, alice.ID) {
			t.Errorf("%s is not used by Alice", dn)
		}
	}
}

// A device that leaves Intune is not deleted: the normal sweep marks it
// absent, and the person stays.
func TestDeviceGoneFromIntuneBecomesAbsent(t *testing.T) {
	p := newPipeline(t, nil)
	p.run()
	gone := p.device("CONTOSO-MAC-002").ID

	p.f.Body("/v1.0/deviceManagement/managedDevices", `{"value":[{"id":"11111111-0000-4000-8000-000000000001","deviceName":"CONTOSO-LT-001","serialNumber":"CTSOLT0001","operatingSystem":"Windows","model":"Latitude 7440","azureADDeviceId":"aaaaaaaa-0000-4000-8000-000000000001","userPrincipalName":"alice.martin@contoso.example"}]}`)
	p.now = p.now.Add(time.Hour)
	p.run()
	swept, err := p.e.SweepAbsent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, id := range swept {
		found = found || id == gone
	}
	if !found {
		t.Fatalf("the Mac was not swept: %v", swept)
	}
	for _, o := range p.objects("device") {
		switch {
		case o.ID == gone && o.Status != "absent":
			t.Errorf("the Mac is %s, want absent", o.Status)
		case o.Display == "CONTOSO-LT-001" && o.Status != "active":
			t.Errorf("the laptop is %s", o.Status)
		}
	}
	if len(p.objects("device")) != 6 {
		t.Error("a device was deleted")
	}
}

// A failed run withdraws nothing and sweeps nothing it should not.
func TestFailedRunKeepsTheInventory(t *testing.T) {
	p := newPipeline(t, nil)
	p.run()
	p.f.Status("/v1.0/deviceManagement/managedDevices", 403)
	p.now = p.now.Add(time.Minute)
	res := p.run()
	if res.RelationsClosed != 0 || res.ValuesChanged != 0 {
		t.Errorf("a failed run changed the inventory: %+v", res)
	}
	var ok bool
	var lastErr string
	if err := p.st.Pool.QueryRow(context.Background(), `SELECT ok, last_error FROM source_health WHERE source = 'intune:contoso'`).Scan(&ok, &lastErr); err != nil {
		t.Fatal(err)
	}
	if ok || !strings.Contains(lastErr, "DeviceManagementManagedDevices.Read.All") {
		t.Errorf("source_health ok=%v error=%q", ok, lastErr)
	}
}
