package graph_test

import (
	"context"
	"testing"
	"time"

	"github.com/VargaFoundation/trica/internal/graph"
	"github.com/VargaFoundation/trica/internal/reconcile"
	"github.com/VargaFoundation/trica/internal/schema"
	"github.com/VargaFoundation/trica/internal/testdb"
	"github.com/VargaFoundation/trica/pkg/sdk"
)

// The snapshot holds what exists (ADR 0011, amendment of 2026-12-08): an
// absent object, and the relations that touch it, are not loaded, while the
// store still has them (history, export).
func TestCacheLoadsOnlyWhatExists(t *testing.T) {
	ctx := context.Background()
	s := testdb.New(t)
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	reg := schema.Builtin()
	e := &reconcile.Engine{Store: s, Schema: func() *schema.Registry { return reg }, Now: func() time.Time { return now }}

	lab := func(withE2 bool) *sdk.Batch {
		b := sdk.NewBatch("arista:sw1", sdk.ScopeFull)
		b.ObservedAt = now
		b.Object("sw", "device").Identify("serial", "JPE111").Identify("name", "sw-a1").Set("role", "switch")
		b.Object("e1", "interface").Identify("name", "Ethernet1").In("sw")
		if withE2 {
			b.Object("e2", "interface").Identify("name", "Ethernet2").In("sw")
			b.Relate("cabled_to", "e1", "e2")
		}
		return b
	}
	res, err := e.Apply(ctx, lab(true), "", "")
	if err != nil {
		t.Fatal(err)
	}
	e1, e2 := res.Objects["e1"], res.Objects["e2"]

	c := graph.NewCache(s, schema.Builtin)
	snap, err := c.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Node(e2) == nil || len(snap.Out[e1]) == 0 {
		t.Fatalf("precondition: a seen object and its cable are in the snapshot (%v, %v)", snap.Node(e2), snap.Out[e1])
	}

	// Ethernet2 vanishes (an optic removed) and the sweep marks it absent.
	now = now.Add(20 * time.Minute)
	if _, err := e.Apply(ctx, lab(false), "", ""); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	if _, err := e.Apply(ctx, lab(false), "", ""); err != nil {
		t.Fatal(err)
	}
	if gone, err := e.SweepAbsent(ctx); err != nil || len(gone) != 1 || gone[0] != e2 {
		t.Fatalf("precondition: only Ethernet2 goes absent: %v, %v", gone, err)
	}
	all, err := s.AllObjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var stored bool
	for _, o := range all {
		stored = stored || (o.ID == e2 && o.Status == graph.StatusAbsent)
	}
	if !stored {
		t.Fatal("the store keeps the absent object")
	}

	c.Invalidate()
	snap, err = c.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Node(e2) != nil {
		t.Error("an absent object is not in the snapshot")
	}
	for _, ed := range snap.Out[e1] {
		t.Errorf("a relation to an absent object is not in the snapshot: %+v", ed)
	}
	if snap.Node(e1) == nil || snap.Node(e1).Status == graph.StatusAbsent {
		t.Error("the objects that exist are still there")
	}
	for id, n := range snap.Nodes {
		if n.Status == graph.StatusAbsent {
			t.Errorf("absent node %s in the snapshot", id)
		}
	}
	rels, err := s.PresentRelations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rels {
		if r.FromID == e2 || r.ToID == e2 {
			t.Errorf("PresentRelations returned a relation that touches an absent object: %+v", r)
		}
	}
}
