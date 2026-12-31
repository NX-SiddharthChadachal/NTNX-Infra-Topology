package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	v3client "github.com/nutanix/ntnx-topo/internal/api/v3"
	"github.com/nutanix/ntnx-topo/internal/config"
	"github.com/nutanix/ntnx-topo/internal/fetcher"
	"github.com/nutanix/ntnx-topo/internal/model"
)

// sampleReports is a loaded overlay to render and drive.
func sampleReports() reportsModel {
	r := newReports("10.161.20.42", "PC_10.161.20.42")
	r.loading = false
	r.configs = []v3client.ReportConfig{
		{UUID: "cfg-1", Name: "Cluster Efficiency Summary", OutOfBox: true},
		{UUID: "cfg-2", Name: "Nightly Ops"},
	}
	r.instances = []v3client.ReportInstance{
		{UUID: "inst-1", Name: "Cluster Efficiency Summary", Formats: []string{"PDF"}, Status: "COMPLETED"},
	}
	return r
}

// Reporting is a Prism Central API, so the overlay must refuse to open on a
// Prism Element row and say why instead.
func TestReportsOnlyOpenForPrismCentral(t *testing.T) {
	st := syntheticState()
	m := auditModel(t, st, 120, 40)

	// Find a PE row and a PC row from the synthetic inventory.
	var peID, pcID string
	for _, pc := range st.Inventory.PCs {
		if pcID == "" && pc.Reachable && pc.CredsOK {
			pcID = pc.ID
		}
		for _, pe := range pc.PEs {
			if peID == "" {
				peID = pe.ID
			}
		}
	}
	if peID == "" || pcID == "" {
		t.Fatalf("synthetic inventory needs a PE and a healthy PC, got pe=%q pc=%q", peID, pcID)
	}

	m.selectedID = peID
	next, _ := m.Update(key("R"))
	m = next.(TUIModel)
	if m.reports != nil {
		t.Error("R on a Prism Element row must not open the Reports overlay")
	}
	if m.state.ReportState != model.ReportFailed {
		t.Error("refusing to open must be explained in the footer, not silent")
	}
	if !strings.Contains(m.state.ReportMessage, "Prism Central") {
		t.Errorf("message = %q, want it to say reports are a Prism Central feature", m.state.ReportMessage)
	}

	// This model's fetcher has no endpoints configured, so a PC row is refused
	// for a different reason: no API client. The positive case needs a fetcher
	// that knows the host, which TestReportsOpenForConfiguredPrismCentral does.
	m.selectedID = pcID
	next, _ = m.Update(key("R"))
	m = next.(TUIModel)
	if m.reports != nil {
		t.Error("with no configured endpoint there is no client, so the overlay cannot open")
	}
	if !strings.Contains(m.state.ReportMessage, "API client") {
		t.Errorf("on a PC the refusal should name the missing client, got %q", m.state.ReportMessage)
	}
}

// With the Prism Central actually configured, R opens the overlay and asks for
// the lists. This is the positive half of the PC-only gate.
func TestReportsOpenForConfiguredPrismCentral(t *testing.T) {
	const host = "10.161.20.42"

	st := model.NewStateSnapshot()
	st.Inventory.PCs = []model.PCNode{
		{
			InventoryItem: model.InventoryItem{
				ID: "pc-1", Name: "PC_" + host, IP: host,
				Kind: model.KindPC, Status: model.StatusUp, Reachable: true, CredsOK: true,
			},
			PEs: []model.PENode{{InventoryItem: model.InventoryItem{
				ID: "pe-1", Name: "kestrel19-3", Kind: model.KindPE,
				Status: model.StatusUp, Reachable: true, CredsOK: true,
			}}},
		},
	}

	ch := make(chan model.StateSnapshot, 8)
	f := fetcher.New(&config.Config{
		PrismCentrals:  []config.PrismEndpoint{{IP: host, Username: "admin", Password: "pw"}},
		PollInterval:   time.Hour,
		RequestTimeout: time.Second,
	}, ch)
	m := NewTUIModel(f)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = next.(TUIModel)
	next, _ = m.Update(stateMsg(st))
	m = next.(TUIModel)

	m.selectedID = "pc-1"
	next, cmd := m.Update(key("R"))
	m = next.(TUIModel)
	if m.reports == nil {
		t.Fatalf("R on a configured Prism Central must open Reports, footer said %q", m.state.ReportMessage)
	}
	if m.reports.host != host {
		t.Errorf("overlay host = %q, want %q", m.reports.host, host)
	}
	if !m.reports.loading {
		t.Error("the overlay should start in its loading state")
	}
	if cmd == nil {
		t.Error("opening Reports must also kick off the list fetch")
	}

	// The PE child of the very same PC is still refused.
	m.closeReports()
	m.selectedID = "pe-1"
	next, _ = m.Update(key("R"))
	m = next.(TUIModel)
	if m.reports != nil {
		t.Error("a PE under a configured PC must still be refused")
	}
	if !strings.Contains(m.state.ReportMessage, "Prism Central") {
		t.Errorf("message = %q, want the PC-only explanation", m.state.ReportMessage)
	}
}

// An unauthenticated or unreachable PC must be refused with its own reason.
func TestReportsRefuseUnusablePrismCentral(t *testing.T) {
	st := model.NewStateSnapshot()
	st.Inventory.PCs = []model.PCNode{
		{InventoryItem: model.InventoryItem{
			ID: "pc-needs-login", Name: "PC-SKADE01-1", IP: "10.48.58.120",
			Kind: model.KindPC, Reachable: true, CredsOK: false,
		}},
		{InventoryItem: model.InventoryItem{
			ID: "pc-down", Name: "PC_10.0.0.9", IP: "10.0.0.9",
			Kind: model.KindPC, Reachable: false, CredsOK: true,
		}},
		{InventoryItem: model.InventoryItem{
			ID: "pc-no-addr", Name: "Unnamed", IP: "",
			Kind: model.KindPC, Reachable: true, CredsOK: true,
		}},
	}

	cases := map[string]string{
		"pc-needs-login": "log in",
		"pc-down":        "unreachable",
		"pc-no-addr":     "no address",
	}
	for id, want := range cases {
		m := auditModel(t, st, 120, 40)
		m.selectedID = id
		next, _ := m.Update(key("R"))
		m = next.(TUIModel)
		if m.reports != nil {
			t.Errorf("%s: overlay must not open", id)
		}
		if !strings.Contains(m.state.ReportMessage, want) {
			t.Errorf("%s: message = %q, want it to mention %q", id, m.state.ReportMessage, want)
		}
	}
}

func TestReportsOverlayKeys(t *testing.T) {
	r := sampleReports()

	if got := r.handleKey(key("down")); got != reportsNone {
		t.Errorf("down returned %v, want no action", got)
	}
	if r.cursor != 1 {
		t.Errorf("cursor = %d, want 1", r.cursor)
	}
	// The cursor must not run past the end of the list.
	r.handleKey(key("down"))
	r.handleKey(key("down"))
	if r.cursor != 1 {
		t.Errorf("cursor = %d, want it clamped to 1", r.cursor)
	}

	// Format cycles PDF -> CSV -> PDF+CSV -> PDF, and is not a side effect.
	if got := r.formats(); len(got) != 1 || got[0] != v3client.FormatPDF {
		t.Errorf("default formats = %v, want [PDF]", got)
	}
	r.handleKey(key("f"))
	if got := r.formats(); len(got) != 1 || got[0] != v3client.FormatCSV {
		t.Errorf("after f, formats = %v, want [CSV]", got)
	}
	r.handleKey(key("f"))
	if got := r.formats(); len(got) != 2 || got[0] != v3client.FormatPDF || got[1] != v3client.FormatCSV {
		t.Errorf("after 2f, formats = %v, want [PDF CSV]", got)
	}
	r.handleKey(key("f"))
	if got := r.formats(); len(got) != 1 || got[0] != v3client.FormatPDF {
		t.Errorf("formats must cycle back to [PDF], got %v", got)
	}

	start := r.window().label
	r.handleKey(key("right"))
	if r.window().label == start {
		t.Error("right must change the data window")
	}
	r.handleKey(key("left"))
	if r.window().label != start {
		t.Error("left must undo right")
	}

	// enter on the Configs tab asks to generate.
	if got := r.handleKey(key("enter")); got != reportsGenerate {
		t.Errorf("enter on configs returned %v, want generate", got)
	}

	// tab switches to Instances, where enter downloads and x deletes.
	if got := r.handleKey(key("tab")); got != reportsNone {
		t.Errorf("tab returned %v, want no action", got)
	}
	if r.tab != reportsTabInstances {
		t.Error("tab did not switch to the instances list")
	}
	if r.cursor != 0 {
		t.Errorf("cursor = %d, want reset to 0 on tab switch", r.cursor)
	}
	if got := r.handleKey(key("enter")); got != reportsDownload {
		t.Errorf("enter on instances returned %v, want download", got)
	}
	if got := r.handleKey(key("x")); got != reportsDelete {
		t.Errorf("x returned %v, want delete", got)
	}
	if got := r.handleKey(key("esc")); got != reportsClose {
		t.Errorf("esc returned %v, want close", got)
	}
}

// The optional name box captures typing only while in edit mode, so list
// shortcuts like 'f' keep working the rest of the time.
func TestReportsNameEditMode(t *testing.T) {
	r := newReports("10.0.0.1", "PC")
	r.loading = false

	// 'n' enters edit mode and is not itself typed into the box.
	if got := r.handleKey(key("n")); got != reportsNone {
		t.Errorf("n returned %v, want no action", got)
	}
	if !r.editingName || r.name != "" {
		t.Fatalf("after n: editing=%v name=%q, want editing with empty name", r.editingName, r.name)
	}

	// Printable keys build the name; 'f' must not change the format here.
	formatBefore := r.formatIdx
	for _, k := range []string{"n", "i", "g", "h", "t", "f"} {
		r.handleKey(key(k))
	}
	if r.name != "nightf" {
		t.Errorf("name = %q, want %q", r.name, "nightf")
	}
	if r.formatIdx != formatBefore {
		t.Error("f while editing the name must not cycle the format")
	}

	// backspace deletes a rune; enter commits and leaves edit mode.
	r.handleKey(key("backspace"))
	if r.name != "night" {
		t.Errorf("after backspace name = %q, want %q", r.name, "night")
	}
	if got := r.handleKey(key("enter")); got != reportsNone || r.editingName {
		t.Errorf("enter should commit edit without an action: got %v editing=%v", got, r.editingName)
	}

	// Back in list mode, 'f' cycles the format again.
	r.handleKey(key("f"))
	if r.formatIdx == formatBefore {
		t.Error("f after committing should cycle the format")
	}
}

// enter must not fire an API call while the lists are still loading, or on an
// empty list.
func TestReportsOverlayGuardsEnter(t *testing.T) {
	loading := newReports("10.0.0.1", "PC")
	if got := loading.handleKey(key("enter")); got != reportsNone {
		t.Errorf("enter while loading returned %v, want no action", got)
	}

	empty := newReports("10.0.0.1", "PC")
	empty.loading = false
	if got := empty.handleKey(key("enter")); got != reportsNone {
		t.Errorf("enter on an empty list returned %v, want no action", got)
	}
	if empty.err == "" {
		t.Error("enter on an empty list should explain why nothing happened")
	}

	noInstances := newReports("10.0.0.1", "PC")
	noInstances.loading = false
	noInstances.tab = reportsTabInstances
	if got := noInstances.handleKey(key("x")); got != reportsNone {
		t.Errorf("x with no instances returned %v, want no action", got)
	}
}

// esc must close Reports before the legend or Config, matching the existing
// precedence style.
func TestReportsEscPrecedence(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)
	r := sampleReports()
	m.reports = &r
	m.showLegend = true
	m.configOpen = true

	next, _ := m.Update(key("esc"))
	m = next.(TUIModel)
	if m.reports != nil {
		t.Fatal("esc did not close the Reports overlay")
	}
	if !m.showLegend || !m.configOpen {
		t.Error("esc closed more than the Reports overlay")
	}
}

// Keys must not leak through to the dashboard while Reports is open.
func TestReportsSwallowsKeys(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)
	r := sampleReports()
	m.reports = &r
	before := m.visMode

	for _, k := range []string{"2", "d", "1", "b", "0"} {
		next, _ := m.Update(key(k))
		m = next.(TUIModel)
	}
	if m.visMode != before {
		t.Error("keys reached the dashboard while the Reports overlay was open")
	}
}

func TestReportsOverlayFitsSmallTerminals(t *testing.T) {
	r := sampleReports()
	r.err = "report generation failed: no data in window"

	for _, size := range [][2]int{{200, 50}, {120, 40}, {80, 24}, {60, 20}, {40, 12}, {24, 10}} {
		for _, tab := range []int{reportsTabConfigs, reportsTabInstances} {
			r.tab = tab
			out := r.renderWidth(size[0] - 2)
			if got := lipgloss.Width(out); got > size[0] {
				t.Errorf("%dx%d tab %d: overlay is %d cells wide", size[0], size[1], tab, got)
			}
			lines := strings.Split(out, "\n")
			want := lipgloss.Width(lines[0])
			for i, ln := range lines {
				if got := lipgloss.Width(ln); got != want {
					t.Errorf("%dx%d tab %d: line %d is %d cells, want %d",
						size[0], size[1], tab, i, got, want)
				}
			}
		}
	}
}

func TestReportsOverlayExpandedLayout(t *testing.T) {
	r := sampleReports()
	out := r.render()

	if got := lipgloss.Width(out); got != reportsPanelW {
		t.Errorf("overlay width = %d, want %d", got, reportsPanelW)
	}
	if reportsMaxRows != 10 {
		t.Errorf("visible rows = %d, want 10", reportsMaxRows)
	}
	if !strings.Contains(out, "[Total 2]") {
		t.Errorf("overlay does not show Total count: %q", out)
	}
	if strings.Contains(out, "generating asks Prism") {
		t.Error("removed write-warning line is still rendered")
	}
	if !strings.Contains(out, "enter generate") || !strings.Contains(out, "tab switch") {
		t.Error("Reports commands are missing from the expanded overlay")
	}
}

func TestReportsNameBoxMouseClick(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 50)
	r := sampleReports()
	m.reports = &r

	box := m.reports.renderWidth(m.width - 2)
	bw, bh := lipgloss.Width(box), lipgloss.Height(box)
	ox := (m.width - bw) / 2
	footerH := lipgloss.Height(renderFooter(m.state, m.width, m.insecureTLS))
	bodyH := m.height - footerH
	oy := (bodyH - bh) / 2

	// A click outside the box is consumed but does not start editing.
	next, _ := m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	m = next.(TUIModel)
	if m.reports.editingName {
		t.Fatal("outside click unexpectedly focused the name box")
	}

	// Click one cell inside the input box.
	boxX := 2 + reportsNameLabelW + 1
	boxY := reportsMaxRows + 5 + 1
	next, _ = m.Update(tea.MouseClickMsg{X: ox + boxX, Y: oy + boxY, Button: tea.MouseLeft})
	m = next.(TUIModel)
	if !m.reports.editingName {
		t.Fatal("click inside the report-name textbox did not start editing")
	}

	// The Generated tab has no name textbox at the same coordinates.
	m.reports.editingName = false
	m.reports.tab = reportsTabInstances
	next, _ = m.Update(tea.MouseClickMsg{X: ox + boxX, Y: oy + boxY, Button: tea.MouseLeft})
	m = next.(TUIModel)
	if m.reports.editingName {
		t.Fatal("click on the Generated tab unexpectedly focused a name box")
	}
}

// The overlay must not change height as the lists load, or the box would jump
// under the cursor.
func TestReportsOverlayHeightIsStable(t *testing.T) {
	loading := newReports("10.0.0.1", "PC")
	loaded := sampleReports()

	lh := lipgloss.Height(loading.render())
	dh := lipgloss.Height(loaded.render())
	if lh != dh {
		t.Errorf("height is %d while loading and %d when loaded; it must not jump", lh, dh)
	}

	empty := newReports("10.0.0.1", "PC")
	empty.loading = false
	if eh := lipgloss.Height(empty.render()); eh != dh {
		t.Errorf("empty height %d differs from loaded %d", eh, dh)
	}
}

// A long list must scroll within the window rather than grow the overlay.
func TestReportsOverlayWindowsLongLists(t *testing.T) {
	r := newReports("10.0.0.1", "PC")
	r.loading = false
	for i := range 40 {
		r.configs = append(r.configs, v3client.ReportConfig{
			UUID: "cfg", Name: "Report number " + string(rune('A'+i%26)),
		})
	}
	base := lipgloss.Height(r.render())

	r.cursor = len(r.configs) - 1
	if got := lipgloss.Height(r.render()); got != base {
		t.Errorf("height changed to %d when the cursor moved to the end, want %d", got, base)
	}
	if start := r.windowStart(); start+reportsMaxRows > len(r.configs)+1 {
		t.Errorf("window start %d runs past the list", start)
	}
	if !strings.Contains(r.render(), ">") {
		t.Error("the cursor must stay visible when scrolled to the end")
	}
}

// A late reply for a Prism Central the user has left must be dropped.
func TestReportsLoadedIgnoresStaleHost(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)
	r := newReports("10.0.0.1", "PC-A")
	m.reports = &r

	next, _ := m.Update(reportsLoadedMsg{
		Host:    "10.9.9.9",
		Configs: []v3client.ReportConfig{{UUID: "x", Name: "Other PC report"}},
	})
	m = next.(TUIModel)
	if len(m.reports.configs) != 0 || !m.reports.loading {
		t.Error("a reply for another host must be ignored")
	}

	next, _ = m.Update(reportsLoadedMsg{
		Host:    "10.0.0.1",
		Configs: []v3client.ReportConfig{{UUID: "x", Name: "This PC report"}},
	})
	m = next.(TUIModel)
	if len(m.reports.configs) != 1 || m.reports.loading {
		t.Error("the reply for the open host must be applied")
	}
}

func TestReportFileHint(t *testing.T) {
	const path = "reports/Cluster-Efficiency-Summary-2026-10-31-014005.pdf"
	if got := reportFileHint(path, 200); got != path {
		t.Errorf("a short-enough path must be shown whole, got %q", got)
	}
	got := reportFileHint(path, 20)
	if strings.Contains(got, "/") {
		t.Errorf("a long path should fall back to the file name, got %q", got)
	}
	if got := reportFileHint("no-separator-but-very-long-indeed", 10); len([]rune(got)) > 10 {
		t.Errorf("hint %q exceeds the budget", got)
	}
}

func TestReportRangesAreWithinADay(t *testing.T) {
	if len(reportRanges) == 0 {
		t.Fatal("there must be at least one data window")
	}
	for i, rg := range reportRanges {
		if rg.secs <= 0 {
			t.Errorf("window %d (%s) is not positive", i, rg.label)
		}
		if reportRangeSeconds(i) != rg.secs {
			t.Errorf("reportRangeSeconds(%d) disagrees with the table", i)
		}
	}
	if reportRangeSeconds(-1) != 0 || reportRangeSeconds(len(reportRanges)) != 0 {
		t.Error("an out-of-range index must return 0, not panic")
	}
}
