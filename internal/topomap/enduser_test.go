package topomap

import (
	"reflect"
	"testing"
)

// A laptop or a phone nobody placed is not "unplaced" equipment: it stands on
// no map (ADR 0073). One a person put in a room is shown there.
func TestEndUserDevicesAreNotUnplaced(t *testing.T) {
	w := lab()
	for _, role := range []string{"laptop", "desktop", "phone", "tablet"} {
		w.dev("eu-"+role, "", map[string]any{"role": role})
	}
	w.dev("placed-laptop", "", map[string]any{"role": "laptop"})
	w.rel("located_in", "placed-laptop", "A1")
	ix := newIndex(w.snap())
	for _, role := range []string{"laptop", "desktop", "phone", "tablet"} {
		if p := ix.path["eu-"+role]; p != nil {
			t.Errorf("an unplaced %s has a path %v", role, p)
		}
	}
	if got := ix.path["placed-laptop"]; len(got) == 0 || got[0] == UnplacedID {
		t.Errorf("a laptop a person placed in a room: %v", got)
	}
	// The same rule leaves a server alone: it is still unplaced.
	w.dev("lost-server", "", map[string]any{"role": "server"})
	if got := newIndex(w.snap()).path["lost-server"]; !reflect.DeepEqual(got, []string{UnplacedID, "lost-server"}) {
		t.Errorf("an unplaced server: %v", got)
	}
	// And the counts of the map do not move for them.
	base := run(t, lab(), LevelGlobal, "", nil)
	with := run(t, w, LevelGlobal, "", nil)
	if with.Notes.UnplacedDevices != base.Notes.UnplacedDevices+1 { // only lost-server
		t.Errorf("unplaced devices %d, want %d", with.Notes.UnplacedDevices, base.Notes.UnplacedDevices+1)
	}
}
