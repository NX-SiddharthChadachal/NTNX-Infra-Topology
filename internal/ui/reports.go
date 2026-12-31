package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	v3client "github.com/nutanix/ntnx-topo/internal/api/v3"
)

// The two halves of the overlay.
const (
	reportsTabConfigs = iota
	reportsTabInstances
)

// reportRange is one selectable data window.
type reportRange struct {
	label string
	secs  int64
}

// reportRanges are the windows offered for the report's data, expressed as
// start/end offsets from now when the request is built.
var reportRanges = []reportRange{
	{"last 24 hours", 24 * 60 * 60},
	{"last 7 days", 7 * 24 * 60 * 60},
	{"last 30 days", 30 * 24 * 60 * 60},
}

// reportFormatChoice is one selectable set of generation formats: a single
// format or both. The API's generation_format is an array, so the UI offers
// PDF, CSV, or both.
type reportFormatChoice struct {
	label   string
	formats []string
}

// reportFormatChoices are cycled by the 'f' key.
var reportFormatChoices = []reportFormatChoice{
	{"PDF", []string{v3client.FormatPDF}},
	{"CSV", []string{v3client.FormatCSV}},
	{"PDF+CSV", []string{v3client.FormatPDF, v3client.FormatCSV}},
}

// reportsModel is the Reports overlay. It only ever describes one Prism
// Central: reporting is a PC/AZ API, so host and pcName are fixed when the
// overlay opens and the model never has to deal with a Prism Element.
type reportsModel struct {
	host   string
	pcName string

	tab       int
	configs   []v3client.ReportConfig
	instances []v3client.ReportInstance
	cursor    int
	formatIdx int
	rangeIdx  int

	// name is an optional override for the generated report's name; empty
	// means fall back to the config's own name. editingName is true while
	// keystrokes are being typed into that textbox rather than driving the
	// list.
	name        string
	editingName bool

	loading bool
	err     string
}

func newReports(host, pcName string) reportsModel {
	return reportsModel{host: host, pcName: pcName, loading: true}
}

// rowCount is how many entries the current tab lists.
func (r reportsModel) rowCount() int {
	if r.tab == reportsTabInstances {
		return len(r.instances)
	}
	return len(r.configs)
}

func (r reportsModel) formatChoice() reportFormatChoice { return reportFormatChoices[r.formatIdx] }

// formats is the set of generation formats the user has selected.
func (r reportsModel) formats() []string { return reportFormatChoices[r.formatIdx].formats }

func (r reportsModel) window() reportRange { return reportRanges[r.rangeIdx] }

// selectedConfig is the highlighted report definition, if the Configs tab is
// showing and has rows.
func (r reportsModel) selectedConfig() (v3client.ReportConfig, bool) {
	if r.tab != reportsTabConfigs || r.cursor < 0 || r.cursor >= len(r.configs) {
		return v3client.ReportConfig{}, false
	}
	return r.configs[r.cursor], true
}

// selectedInstance is the highlighted generated report, if the Instances tab is
// showing and has rows.
func (r reportsModel) selectedInstance() (v3client.ReportInstance, bool) {
	if r.tab != reportsTabInstances || r.cursor < 0 || r.cursor >= len(r.instances) {
		return v3client.ReportInstance{}, false
	}
	return r.instances[r.cursor], true
}

// reportsAction is what a keypress asked for, so the TUI can run the side
// effect (an API call) rather than the overlay doing it inline.
type reportsAction int

const (
	reportsNone reportsAction = iota
	reportsClose
	reportsGenerate
	reportsDownload
	reportsDelete
	reportsReload
)

// handleKey mirrors the other overlays: it mutates presentation state itself
// and returns an action for anything with a side effect.
func (r *reportsModel) handleKey(msg tea.KeyPressMsg) reportsAction {
	// While editing the name box, keystrokes build the name rather than
	// driving the list; enter or esc commits and returns to the list.
	if r.editingName {
		switch msg.String() {
		case "esc", "escape", "enter":
			r.editingName = false
		case "backspace":
			if n := []rune(r.name); len(n) > 0 {
				r.name = string(n[:len(n)-1])
			}
		default:
			r.name += msg.Key().Text
		}
		return reportsNone
	}

	switch msg.String() {
	case "esc", "escape":
		return reportsClose
	case "up", "k":
		if r.cursor > 0 {
			r.cursor--
		}
		return reportsNone
	case "down", "j":
		if r.cursor < r.rowCount()-1 {
			r.cursor++
		}
		return reportsNone
	case "tab":
		if r.tab == reportsTabConfigs {
			r.tab = reportsTabInstances
		} else {
			r.tab = reportsTabConfigs
		}
		r.cursor = 0
		r.err = ""
		r.editingName = false
		return reportsNone
	case "n":
		if r.tab == reportsTabConfigs {
			r.editingName = true
		}
		return reportsNone
	case "f":
		r.formatIdx = (r.formatIdx + 1) % len(reportFormatChoices)
		return reportsNone
	case "left", "h":
		r.rangeIdx = (r.rangeIdx + len(reportRanges) - 1) % len(reportRanges)
		return reportsNone
	case "right", "l":
		r.rangeIdx = (r.rangeIdx + 1) % len(reportRanges)
		return reportsNone
	case "r":
		r.loading = true
		r.err = ""
		return reportsReload
	case "x":
		if _, ok := r.selectedInstance(); ok {
			return reportsDelete
		}
		return reportsNone
	case "enter":
		if r.loading {
			return reportsNone
		}
		if r.tab == reportsTabInstances {
			if _, ok := r.selectedInstance(); ok {
				return reportsDownload
			}
			r.err = "nothing to download"
			return reportsNone
		}
		if _, ok := r.selectedConfig(); ok {
			return reportsGenerate
		}
		r.err = "no report definitions on this Prism Central"
		return reportsNone
	}
	return reportsNone
}

const (
	// reportsPanelW is the full overlay width including its border. Pinned,
	// per the rule in docs/DECISIONS.md.
	reportsPanelW = 80
	// reportsMaxRows caps the visible list so the overlay still fits a short
	// terminal; the cursor scrolls within it.
	reportsMaxRows = 10
	// reportsNameLabelW is the fixed label beside the report-name input.
	reportsNameLabelW = 6
)

// render draws the overlay at its pinned width.
func (r reportsModel) render() string { return r.renderWidth(reportsPanelW) }

// renderWidth draws the overlay clamped to width cells, border included.
func (r reportsModel) renderWidth(width int) string {
	if width > reportsPanelW {
		width = reportsPanelW
	}
	inner := width - 4 // border + horizontal padding
	if inner < 16 {
		inner = 16
	}

	line := func(s string) string {
		return lipgloss.NewStyle().Width(inner).MaxWidth(inner).Render(s)
	}

	title := "reports · " + r.pcName
	rows := []string{
		line(stylePaneTitle.Render(truncCells(title, inner))),
		line(styleHelp.Render(truncCells(r.tabLine(), inner))),
		"",
	}
	rows = append(rows, r.listRows(inner, line)...)
	rows = append(rows, "")

	if r.tab == reportsTabConfigs {
		rows = append(rows,
			r.nameRow(inner),
			line(styleHelp.Render(truncCells(r.nameHint(), inner))),
			line(styleMetrics.Render(truncCells(
				fmt.Sprintf("format %s   window %s", r.formatChoice().label, r.window().label), inner))),
		)
	}
	if r.err != "" {
		rows = append(rows, line(styleRed.Render(truncCells(r.err, inner))))
	}
	rows = append(rows, "", line(styleHelp.Render(truncCells(r.helpLine(), inner))))

	body := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return styleLegend.Width(width).MaxWidth(width).Render(body)
}

func (r reportsModel) tabLine() string {
	if r.tab == reportsTabInstances {
		return fmt.Sprintf("Total %d · [generated %d]", len(r.configs), len(r.instances))
	}
	return fmt.Sprintf("[Total %d] · generated", len(r.configs))
}

func (r reportsModel) helpLine() string {
	if r.tab == reportsTabInstances {
		return "enter download • x delete • r reload • tab switch • esc"
	}
	if r.editingName {
		return "type a name • enter/esc done"
	}
	return "enter generate • n name • f format • ←→ window • tab switch • esc"
}

// hitNameBox reports whether overlay-relative cell (x, y) is inside the
// report-name input. Before that three-line box, the overlay has its border,
// title, tabs, spacer, fixed-height list and another spacer.
func (r reportsModel) hitNameBox(x, y, width int) bool {
	if r.tab != reportsTabConfigs {
		return false
	}
	boxX := 2 + reportsNameLabelW // outer border + padding + label
	boxY := reportsMaxRows + 5    // outer border + title/tabs/spacer/list/spacer
	return x >= boxX && x < width-2 && y >= boxY && y < boxY+3
}

// nameRow draws the optional report-name label and its bordered textbox.
func (r reportsModel) nameRow(inner int) string {
	label := lipgloss.NewStyle().Width(reportsNameLabelW).MaxWidth(reportsNameLabelW).Inherit(styleMetrics).
		Render(truncCells("name", reportsNameLabelW))
	boxW := inner - reportsNameLabelW
	if boxW < 6 {
		boxW = 6
	}
	return lipgloss.JoinHorizontal(lipgloss.Center, label, inputBox(r.name, boxW, r.editingName))
}

// nameHint says what the generated report will be called: the typed override,
// or, when the box is empty, the default (the selected config's own name).
func (r reportsModel) nameHint() string {
	if strings.TrimSpace(r.name) != "" {
		return "custom report name"
	}
	def := "the report's own name"
	if cfg, ok := r.selectedConfig(); ok && cfg.Name != "" {
		def = fmt.Sprintf("%q", cfg.Name)
	}
	return "empty — will use " + def
}

// listRows draws the visible slice of the current tab's list, always exactly
// reportsMaxRows lines so the overlay does not change height as it loads.
func (r reportsModel) listRows(inner int, line func(string) string) []string {
	out := make([]string, 0, reportsMaxRows)

	switch {
	case r.loading:
		out = append(out, line(styleHelp.Render(truncCells("loading…", inner))))
	case r.rowCount() == 0:
		out = append(out, line(styleHelp.Render(truncCells(r.emptyLabel(), inner))))
	default:
		start := r.windowStart()
		for i := start; i < r.rowCount() && len(out) < reportsMaxRows; i++ {
			out = append(out, line(r.rowText(i, inner)))
		}
	}

	for len(out) < reportsMaxRows {
		out = append(out, line(""))
	}
	return out
}

func (r reportsModel) emptyLabel() string {
	if r.tab == reportsTabInstances {
		return "no reports generated yet"
	}
	return "no report definitions on this Prism Central"
}

// windowStart keeps the cursor inside the visible slice.
func (r reportsModel) windowStart() int {
	if r.cursor < reportsMaxRows {
		return 0
	}
	start := r.cursor - reportsMaxRows + 1
	if max := r.rowCount() - reportsMaxRows; start > max {
		start = max
	}
	if start < 0 {
		start = 0
	}
	return start
}

func (r reportsModel) rowText(i, inner int) string {
	marker := "  "
	if i == r.cursor {
		marker = "> "
	}

	var name, suffix string
	if r.tab == reportsTabInstances {
		inst := r.instances[i]
		name = inst.Name
		if name == "" {
			name = inst.UUID
		}
		suffix = instanceSuffix(inst)
	} else {
		cfg := r.configs[i]
		name = cfg.Name
		if name == "" {
			name = cfg.UUID
		}
		if cfg.OutOfBox {
			suffix = "built-in"
		}
	}

	// Lay the name and its suffix out in fixed-width plain cells, then apply at
	// most one style to the finished row. Styling first and truncating after
	// would slice an escape sequence in half, and styleSelected is reverse
	// video, so a coloured child inside it would break the highlight anyway.
	suffixW := 0
	if suffix != "" {
		suffixW = len([]rune(suffix)) + 2
		if maxSuffix := inner / 2; suffixW > maxSuffix {
			suffixW = maxSuffix
		}
	}
	nameW := inner - len([]rune(marker)) - suffixW
	if nameW < 4 {
		nameW, suffixW = inner-len([]rune(marker)), 0
	}

	cell := func(s string, w int, right bool) string {
		st := lipgloss.NewStyle().Width(w).MaxWidth(w)
		if right {
			st = st.Align(lipgloss.Right)
		}
		return st.Render(truncCells(s, w))
	}

	row := marker + cell(name, nameW, false)
	if suffixW > 0 {
		sfx := cell(suffix, suffixW, true)
		if i == r.cursor {
			row += sfx
		} else {
			row += styleHelp.Render(sfx)
		}
	}
	if i == r.cursor {
		return styleSelected.Render(row)
	}
	return row
}

// instanceSuffix is the right-hand column for a generated report: when it was
// made, in which formats, and whether generation actually succeeded.
func instanceSuffix(inst v3client.ReportInstance) string {
	parts := make([]string, 0, 3)
	if !inst.CreatedAt.IsZero() {
		parts = append(parts, inst.CreatedAt.Local().Format("01-02 15:04"))
	}
	if len(inst.Formats) > 0 {
		parts = append(parts, strings.Join(inst.Formats, "/"))
	}
	if s := strings.ToUpper(inst.Status); s != "" && !strings.Contains(s, "COMPLETE") && !strings.Contains(s, "SUCCE") {
		parts = append(parts, strings.ToLower(inst.Status))
	}
	return strings.Join(parts, "  ")
}

// reportFileHint is what the footer shows after a save: the path, shortened to
// the file name when the full path would crowd the line out.
func reportFileHint(path string, budget int) string {
	if budget <= 0 || len([]rune(path)) <= budget {
		return path
	}
	if idx := strings.LastIndexAny(path, `/\`); idx >= 0 && idx+1 < len(path) {
		return path[idx+1:]
	}
	return truncCells(path, budget)
}

// reportsLoadedMsg carries the lists fetched for the overlay. Host is checked
// on arrival so a late reply for a PC the user has moved away from is dropped.
type reportsLoadedMsg struct {
	Host      string
	Configs   []v3client.ReportConfig
	Instances []v3client.ReportInstance
	Err       string
}

// reportRangeSeconds exists so tests can assert the windows without reaching
// into the slice.
func reportRangeSeconds(idx int) int64 {
	if idx < 0 || idx >= len(reportRanges) {
		return 0
	}
	return reportRanges[idx].secs
}
