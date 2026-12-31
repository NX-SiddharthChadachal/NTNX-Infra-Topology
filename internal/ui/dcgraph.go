package ui

import (
	"strings"

	lipgloss "charm.land/lipgloss/v2"
	"github.com/nutanix/ntnx-topo/internal/model"
)

// dcBox is one placed node in the PC datacenter graph (a PE cluster on the left,
// a physical switch on the right).
type dcBox struct {
	id, kind   string
	name, ip   string
	box        string
	x, y, w, h int
}

// renderPCSwitchGraph draws the PC/AZ datacenter view as a bipartite graph: one
// box per PE cluster on the left, one box per unique physical switch on the
// right, joined by dotted routed lines. Hovering a box highlights it, the edges
// touching it, and the boxes on the other end.
func renderPCSwitchGraph(cluster model.Cluster, active bool, zoom float64, hoveredID string) artPiece {
	title := textPiece(styleTitle.Render("  " + cluster.Name + "  "))

	pes := cluster.PEs()
	switches := cluster.Switches()
	if len(pes) == 0 {
		return joinV([]artPiece{title, textPiece(styleHelp.Render("no PE clusters"))}, false)
	}

	// Adjacency from the PE->switch edges the fetcher attached.
	edges := pcSwitchEdges(cluster)
	neighbors := map[string]bool{}
	if hoveredID != "" {
		for _, e := range edges {
			if e.From == hoveredID {
				neighbors[e.To] = true
			}
			if e.To == hoveredID {
				neighbors[e.From] = true
			}
		}
	}

	hover := func(id string) bool {
		return hoveredID != "" && (id == hoveredID || neighbors[id])
	}

	peBoxes := make([]dcBox, 0, len(pes))
	for _, pe := range pes {
		label := nodeLabel(pe.Name, pe.IP, zoom)
		if label == "" {
			label = "PE"
		}
		box := BoxHover(label, pe.Status, active, zoom, hover(pe.ID))
		peBoxes = append(peBoxes, dcBox{
			id: pe.ID, kind: string(model.EntityPE), name: pe.Name, ip: pe.IP,
			box: box, w: lipgloss.Width(box), h: lipgloss.Height(box),
		})
	}
	swBoxes := make([]dcBox, 0, len(switches))
	for _, sw := range switches {
		label := nodeLabel(sw.Name, "", zoom)
		if label == "" {
			label = "switch"
		}
		box := BoxHover(label, model.StatusUp, active, zoom, hover(sw.ID))
		swBoxes = append(swBoxes, dcBox{
			id: sw.ID, kind: string(model.EntitySwitch), name: sw.Name,
			box: box, w: lipgloss.Width(box), h: lipgloss.Height(box),
		})
	}

	w, h := layoutDC(peBoxes, swBoxes, zoom)

	byID := map[string]dcBox{}
	blocked := make([]rect, 0, len(peBoxes)+len(swBoxes))
	for _, b := range peBoxes {
		byID[b.id] = b
		blocked = append(blocked, rect{b.x, b.y, b.w, b.h})
	}
	for _, b := range swBoxes {
		byID[b.id] = b
		blocked = append(blocked, rect{b.x, b.y, b.w, b.h})
	}

	all := newRuneCanvas(w, h)
	all.forbid = blocked
	hot := newRuneCanvas(w, h)
	hot.forbid = blocked
	for _, e := range edges {
		a, okA := byID[e.From]
		b, okB := byID[e.To]
		if !okA || !okB {
			continue
		}
		x1, y1, x2, y2 := dcFacing(a, b)
		all.route(x1, y1, x2, y2, true)
		if hoveredID != "" && (e.From == hoveredID || e.To == hoveredID) {
			hot.route(x1, y1, x2, y2, true)
		}
	}
	all.settleJunctions()
	hot.settleJunctions()

	art := styledDottedArt(all, hot)

	var hits []Hit
	draw := func(b dcBox, clusterID string) {
		art = overlayAt(art, b.box, b.x, b.y)
		hits = append(hits, Hit{
			ID: b.id, Kind: b.kind, ClusterID: clusterID,
			Name: b.name, IP: b.ip, Switch: switchOf(b),
			X: b.x, Y: b.y, W: b.w, H: b.h,
		})
	}
	for _, b := range peBoxes {
		draw(b, b.id)
	}
	for _, b := range swBoxes {
		draw(b, cluster.ID)
	}

	graph := artPiece{Art: art, Hits: hits}
	if len(swBoxes) == 0 {
		hint := textPiece(styleHelp.Render("fetching physical switches…"))
		return joinV([]artPiece{title, graph, hint}, false)
	}
	return joinV([]artPiece{title, graph}, false)
}

func switchOf(b dcBox) string {
	if b.kind == string(model.EntitySwitch) {
		return b.name
	}
	return ""
}

// pcSwitchEdges returns only the PE->switch edges (those pointing at a
// "switch:" node), ignoring the PC->PE edges PCOverview adds.
func pcSwitchEdges(cluster model.Cluster) []model.Edge {
	var out []model.Edge
	for _, e := range cluster.Connections {
		if strings.HasPrefix(e.To, "switch:") {
			out = append(out, e)
		}
	}
	return out
}

// layoutDC places PEs in a left column and switches in a right column, each
// column centred vertically against the taller one, and returns the canvas size.
func layoutDC(pes, sws []dcBox, zoom float64) (int, int) {
	gapX, gapY := 10, 4
	if zoom >= 1.5 {
		gapX, gapY = 14, 6
	}
	if zoom <= 0.75 {
		gapX, gapY = 6, 3
	}
	colW := func(bs []dcBox) int {
		m := 0
		for _, b := range bs {
			if b.w > m {
				m = b.w
			}
		}
		return m
	}
	colH := func(bs []dcBox) int {
		t := 0
		for i, b := range bs {
			t += b.h
			if i > 0 {
				t += gapY
			}
		}
		return t
	}
	peW, swW := colW(pes), colW(sws)
	peH, swH := colH(pes), colH(sws)
	bandH := peH
	if swH > bandH {
		bandH = swH
	}
	const pad = 2
	place := func(bs []dcBox, x0, cw, ch int) {
		y := pad + (bandH-ch)/2
		for i := range bs {
			bs[i].x = x0 + (cw-bs[i].w)/2
			bs[i].y = y
			y += bs[i].h + gapY
		}
	}
	peX0 := pad
	place(pes, peX0, peW, peH)
	swX0 := pad + peW + gapX
	place(sws, swX0, swW, swH)

	w := swX0 + swW + pad
	if len(sws) == 0 {
		w = peX0 + peW + pad
	}
	h := pad + bandH + pad
	if w < 8 {
		w = 8
	}
	if h < 3 {
		h = 3
	}
	return w, h
}

// dcFacing returns the endpoints for an edge from a left-column box a to a
// right-column box b: a's right edge to b's left edge, at each box's mid-height.
func dcFacing(a, b dcBox) (x1, y1, x2, y2 int) {
	return a.x + a.w, a.y + a.h/2, b.x - 1, b.y + b.h/2
}

// styledDottedArt renders the routed canvas with dotted runes: dim by default,
// cyan where the hot canvas (edges touching the hovered box) has a line. Styling
// per cell avoids blanking the dim canvas, which a full-overlay of spaces would.
func styledDottedArt(all, hot *runeCanvas) string {
	hotEdge := lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	var b strings.Builder
	for y := 0; y < all.h; y++ {
		for x := 0; x < all.w; x++ {
			r := all.cells[y][x]
			if r == ' ' || r == 0 {
				b.WriteByte(' ')
				continue
			}
			d := string(dottedRune(r))
			if x < hot.w && y < hot.h && hot.cells[y][x] != ' ' && hot.cells[y][x] != 0 {
				b.WriteString(hotEdge.Render(d))
			} else {
				b.WriteString(styleConnector.Render(d))
			}
		}
		if y < all.h-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// dottedRune turns a straight line segment into its dotted equivalent; junction
// glyphs are left solid so corners stay readable.
func dottedRune(r rune) rune {
	switch r {
	case '─':
		return '┄'
	case '│':
		return '┊'
	}
	return r
}
