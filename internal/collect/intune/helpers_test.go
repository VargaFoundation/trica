package intune

import (
	"encoding/json"
	"testing"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/collect/collecttest"
	"github.com/graalsystems/trica/pkg/sdk"
)

func newFake(t *testing.T) *FakeIntune {
	t.Helper()
	f, err := NewFake(SetSynthesised)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

// runTarget runs the collector and returns the single batch it emits, checked
// against the schema and the descriptor by collecttest.
func runTarget(t *testing.T, tg collect.Target) *sdk.Batch {
	t.Helper()
	c, err := collect.New(tg)
	if err != nil {
		t.Fatal(err)
	}
	bs := collecttest.Run(t, c)
	if len(bs) != 1 {
		t.Fatalf("got %d batches, want 1", len(bs))
	}
	return bs[0]
}

func device(t *testing.T, b *sdk.Batch, key, value string) *sdk.Object {
	t.Helper()
	o := collecttest.Find([]*sdk.Batch{b}, "device", key, value)
	if o == nil {
		t.Fatalf("no device with %s=%q", key, value)
	}
	return o
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
