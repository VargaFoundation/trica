package mcp_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/VargaFoundation/trica/pkg/sdk"
)

// The dependency graph holds what exists (ADR 0011, amendment of 2026-12-08).
// An absent object is not in it: impact_analysis and network_path say that it
// is absent instead of "not in the graph yet", and object_summary, which reads
// the store, still shows it.
func TestAbsentObjectsAreRefusedByTheGraphToolsAndStillReadable(t *testing.T) {
	e := newEnv(t, proposeMCP, true)
	e.graph.impact = e.impactOf()

	seen := sdk.NewBatch("discovery:gone", sdk.ScopeFull)
	seen.Object("old", "site").Identify("code", "OLD1").Set("name", "old-site")
	e.apply(seen)
	e.clk.advance(30 * 24 * time.Hour) // nobody sees it any more: the sweep marks it absent
	e.fixtures()                       // while the rest of the lab is seen again
	if _, err := e.eng.SweepAbsent(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := e.ids["old"]
	cs := e.connect(e.as(tokReader))

	if a := ok(t, cs, "object_summary", m{"object": id}); str(t, a.Data, "summary", "status") != "absent" {
		t.Fatalf("object_summary must still show an absent object: %v", dig(t, a.Data, "summary"))
	}
	for name, args := range map[string]m{
		"impact failed": {"objects": []string{id}},
		"impact anchor": {"objects": []string{"sw-a1"}, "anchors": []string{id}},
		"path from":     {"from": id, "to": "sw-a1"},
		"path to":       {"from": "sw-a1", "to": id},
	} {
		tool := "impact_analysis"
		if strings.HasPrefix(name, "path") {
			tool = "network_path"
		}
		denied(t, cs, tool, args, "invalid-request")
		if r := call(t, cs, tool, args); !strings.Contains(r.Text, "absent") {
			t.Errorf("%s: the error must say the object is absent: %s", name, r.Text)
		}
	}
}
