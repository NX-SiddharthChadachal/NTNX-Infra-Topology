package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A left click on an Inventory row must open the Config pane for that entity,
// while a click below the list is a no-op.
func TestInventoryRowClickOpensConfig(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)

	rows := flattenInventory(m.state.Inventory, m.collapsed)
	if len(rows) == 0 {
		t.Fatal("synthetic inventory has no rows")
	}
	first := rows[0]

	// The first list row is painted at y=2 (border + title above it).
	next, _ := m.Update(tea.MouseClickMsg{X: 2, Y: 2, Button: tea.MouseLeft})
	m = next.(TUIModel)
	if !m.configOpen {
		t.Fatal("clicking an inventory row did not open the Config pane")
	}
	if m.configRef.ID != first.ID {
		t.Errorf("config opened for %q, want the clicked row %q", m.configRef.ID, first.ID)
	}
	if m.selectedID != first.ID {
		t.Errorf("selection = %q, want the clicked row %q", m.selectedID, first.ID)
	}

	// A click past the end of the list must not change the open entity.
	fresh := auditModel(t, syntheticState(), 120, 40)
	listH := fresh.bodyHeight() - 3
	next, _ = fresh.Update(tea.MouseClickMsg{X: 2, Y: 2 + listH + 1, Button: tea.MouseLeft})
	fresh = next.(TUIModel)
	if fresh.configOpen {
		t.Error("a click below the inventory list must not open Config")
	}
}
