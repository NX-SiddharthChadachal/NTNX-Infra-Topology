package fetcher

import (
	"testing"

	"github.com/nutanix/ntnx-topo/internal/model"
)

// dedupeSwitchGraph must keep one node per distinct switch (even when several
// PEs share it) and one edge per PE/switch pair (even when a PE reports the same
// switch twice), preserving first-seen order.
func TestDedupeSwitchGraph(t *testing.T) {
	peOrder := []string{"pe-1", "pe-2"}
	switchesByPE := map[string][]string{
		// pe-1 cabled to two switches, one listed twice.
		"pe-1": {"tor-a", "tor-b", "tor-a"},
		// pe-2 shares tor-a with pe-1.
		"pe-2": {"tor-a"},
	}

	g := dedupeSwitchGraph(peOrder, switchesByPE)

	if len(g.switches) != 2 {
		t.Fatalf("got %d switch nodes, want 2 unique: %+v", len(g.switches), g.switches)
	}
	if g.switches[0].ID != "switch:tor-a" || g.switches[1].ID != "switch:tor-b" {
		t.Errorf("switch order = %q, %q; want switch:tor-a, switch:tor-b",
			g.switches[0].ID, g.switches[1].ID)
	}
	for _, sw := range g.switches {
		if sw.Role != model.RoleTOR {
			t.Errorf("switch %q role = %q, want TOR", sw.ID, sw.Role)
		}
	}

	want := map[string]bool{
		"pe-1\x00switch:tor-a": true,
		"pe-1\x00switch:tor-b": true,
		"pe-2\x00switch:tor-a": true,
	}
	if len(g.edges) != len(want) {
		t.Fatalf("got %d edges, want %d: %+v", len(g.edges), len(want), g.edges)
	}
	for _, e := range g.edges {
		if !want[e.From+"\x00"+e.To] {
			t.Errorf("unexpected or duplicate edge %s -> %s", e.From, e.To)
		}
	}
}

// SetDatacenterView gates the build: attachPCSwitchGraph must add nothing while
// the view is off and nothing is cached.
func TestAttachPCSwitchGraphGatedByView(t *testing.T) {
	f := &Fetcher{}
	pc := model.PCNode{InventoryItem: model.InventoryItem{
		ID: "pc-1", IP: "10.0.0.1", Reachable: true, CredsOK: true,
	}}
	topo := &model.Cluster{ID: "pc-1", Kind: model.KindPC}

	// View off: no build, no nodes added.
	f.attachPCSwitchGraph(topo, pc)
	if len(topo.Nodes) != 0 || len(topo.Connections) != 0 {
		t.Fatalf("view off must add nothing, got %d nodes %d edges", len(topo.Nodes), len(topo.Connections))
	}

	// A cached graph must be attached regardless of the view flag.
	f.dcMu.Lock()
	f.pcSwitchGraphs = map[string]pcSwitchGraph{"pc-1": {
		switches: []model.Node{{ID: "switch:tor-a", Role: model.RoleTOR, Name: "tor-a"}},
		edges:    []model.Edge{{From: "pe-1", To: "switch:tor-a"}},
	}}
	f.dcMu.Unlock()

	f.attachPCSwitchGraph(topo, pc)
	if len(topo.Nodes) != 1 || len(topo.Connections) != 1 {
		t.Fatalf("cached graph must attach, got %d nodes %d edges", len(topo.Nodes), len(topo.Connections))
	}
}
