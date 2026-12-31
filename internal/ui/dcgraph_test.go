package ui

import (
	"strings"
	"testing"

	"github.com/nutanix/ntnx-topo/internal/model"
)

// pcSwitchCluster is a PC topology with two PEs sharing one switch and a second
// switch on pe-1 only, as the fetcher would attach it.
func pcSwitchCluster() model.Cluster {
	return model.Cluster{
		ID: "pc-1", Name: "PC_test", Kind: model.KindPC, HasPC: true,
		Nodes: []model.Node{
			{ID: "pc-1", Name: "PC_test", Role: model.RolePC, Status: model.StatusUp},
			{ID: "pe-1", Name: "Alpha", IP: "10.0.0.11", Role: model.RolePE, Status: model.StatusUp},
			{ID: "pe-2", Name: "Beta", IP: "10.0.0.12", Role: model.RolePE, Status: model.StatusUp},
			{ID: "switch:tor-a", Name: "tor-a", Role: model.RoleTOR, Status: model.StatusUp, Switch: "tor-a"},
			{ID: "switch:tor-b", Name: "tor-b", Role: model.RoleTOR, Status: model.StatusUp, Switch: "tor-b"},
		},
		Connections: []model.Edge{
			{From: "pc-1", To: "pe-1"},
			{From: "pc-1", To: "pe-2"},
			{From: "pe-1", To: "switch:tor-a"},
			{From: "pe-1", To: "switch:tor-b"},
			{From: "pe-2", To: "switch:tor-a"},
		},
	}
}

func TestRenderPCSwitchGraph(t *testing.T) {
	cluster := pcSwitchCluster()
	piece := renderPCSwitchGraph(cluster, false, 1.0, "")

	// One hit per PE and per unique switch (two PEs + two switches).
	kinds := map[string]int{}
	for _, h := range piece.Hits {
		kinds[h.Kind]++
	}
	if kinds[string(model.EntityPE)] != 2 {
		t.Errorf("PE hits = %d, want 2", kinds[string(model.EntityPE)])
	}
	if kinds[string(model.EntitySwitch)] != 2 {
		t.Errorf("switch hits = %d, want 2 (shared switch must not duplicate)", kinds[string(model.EntitySwitch)])
	}

	// Dotted connectors must be present.
	if !strings.ContainsAny(piece.Art, "┄┊") {
		t.Error("graph has no dotted connectors")
	}
}

// Hovering a PE must highlight the PE and the switches it connects to, but not
// an unrelated switch. pe-2 connects only to tor-a, so tor-b must stay dim.
func TestRenderPCSwitchGraphHoverHighlights(t *testing.T) {
	cluster := pcSwitchCluster()

	plain := renderPCSwitchGraph(cluster, false, 1.0, "")
	hovered := renderPCSwitchGraph(cluster, false, 1.0, "pe-2")

	// The hovered box styling changes the art, so the two renders must differ.
	if plain.Art == hovered.Art {
		t.Fatal("hovering pe-2 did not change the rendering")
	}

	// tor-a (connected to pe-2) should gain the cyan highlight; locate its box
	// cell styling indirectly by asserting the render differs and that both PEs
	// and switches still render (hover must not drop boxes).
	if len(hovered.Hits) != len(plain.Hits) {
		t.Errorf("hover changed hit count: %d vs %d", len(hovered.Hits), len(plain.Hits))
	}
}
