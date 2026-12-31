package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	"github.com/nutanix/ntnx-topo/internal/cache"
)

// errIntervalRange is the one message the interval input can fail with, so the
// overlay never has to surface cache.ErrInterval's wrapped detail.
var errIntervalRange = fmt.Errorf("interval must be %d-%d seconds",
	cache.MinIntervalSeconds, cache.MaxIntervalSeconds-1)

const (
	settingsEnabled = iota
	settingsInterval
	settingsFields
)

// settingsModel is the cache settings overlay: a checkbox for using cached
// data and, only when that is on, the refresh interval in seconds.
type settingsModel struct {
	enabled  bool
	interval string
	field    int
	err      string
}

func newSettings(s cache.Settings) settingsModel {
	iv := s.IntervalSeconds
	if iv <= 0 {
		iv = cache.DefaultIntervalSeconds
	}
	return settingsModel{enabled: s.Enabled, interval: strconv.Itoa(iv)}
}

// fieldCount is how many rows the user can actually reach. The interval is
// hidden while the cache is off, so it must not be in the tab order either.
func (s settingsModel) fieldCount() int {
	if s.enabled {
		return settingsFields
	}
	return 1
}

// handleKey mirrors reconnectModel.handleKey: enter submits, esc cancels, and
// a rejected value sets err instead of closing.
func (s *settingsModel) handleKey(msg tea.KeyPressMsg) (submitted, cancelled bool) {
	switch msg.String() {
	case "esc", "escape":
		return false, true
	case "enter":
		return s.submit()
	case " ", "space", "left", "right":
		if s.field == settingsEnabled {
			s.enabled = !s.enabled
			s.err = ""
			if !s.enabled {
				s.field = settingsEnabled
			}
			return false, false
		}
	case "tab", "down":
		s.field = (s.field + 1) % s.fieldCount()
		s.err = ""
		return false, false
	case "shift+tab", "up":
		n := s.fieldCount()
		s.field = (s.field + n - 1) % n
		s.err = ""
		return false, false
	case "backspace":
		if s.field == settingsInterval {
			s.err = ""
			if len(s.interval) > 0 {
				s.interval = s.interval[:len(s.interval)-1]
			}
		}
		return false, false
	}
	if s.field == settingsInterval {
		// Digits only: the interval is a number of seconds, and rejecting the
		// rest here means the error line only ever reports a range problem.
		for _, r := range msg.Key().Text {
			if r >= '0' && r <= '9' {
				s.err = ""
				s.interval += string(r)
			}
		}
	}
	return false, false
}

func (s *settingsModel) submit() (submitted, cancelled bool) {
	if !s.enabled {
		// The interval input is hidden while the cache is off, so an unusable
		// value there cannot be corrected by the user. Fall back rather than
		// trap them behind an error they cannot see.
		if _, err := s.parseInterval(); err != nil {
			s.interval = strconv.Itoa(cache.DefaultIntervalSeconds)
		}
		return true, false
	}
	if _, err := s.parseInterval(); err != nil {
		s.err = err.Error()
		s.field = settingsInterval
		return false, false
	}
	return true, false
}

func (s settingsModel) parseInterval() (int, error) {
	iv, err := strconv.Atoi(strings.TrimSpace(s.interval))
	if err != nil {
		return 0, errIntervalRange
	}
	if err := (cache.Settings{Enabled: s.enabled, IntervalSeconds: iv}).Validate(); err != nil {
		return 0, errIntervalRange
	}
	return iv, nil
}

// settings is the value to persist and hand to the fetcher.
func (s settingsModel) settings() cache.Settings {
	iv, err := s.parseInterval()
	if err != nil {
		iv = cache.DefaultIntervalSeconds
	}
	return cache.Settings{Enabled: s.enabled, IntervalSeconds: iv}
}

const (
	settingsLabelW = 17
	settingsValueW = 22
	// settingsPanelW is the full overlay width including its border.
	settingsPanelW = settingsLabelW + settingsValueW + 6
)

// render draws the overlay at its pinned width.
func (s settingsModel) render() string {
	return s.renderWidth(settingsPanelW)
}

// renderWidth draws the overlay clamped to width cells, border included. The
// width is always pinned, per the rule in docs/DECISIONS.md.
func (s settingsModel) renderWidth(width int) string {
	if width > settingsPanelW {
		width = settingsPanelW
	}
	inner := width - 4 // border + horizontal padding
	if inner < 12 {
		inner = 12
	}
	labelW := settingsLabelW
	if labelW > inner/2 {
		labelW = inner / 2
	}
	valueW := inner - labelW
	if valueW < 6 {
		valueW = 6
	}

	line := func(str string) string {
		return lipgloss.NewStyle().Width(inner).MaxWidth(inner).Render(str)
	}
	check := "[ ] off"
	if s.enabled {
		check = "[x] on"
	}
	rows := []string{
		line(stylePaneTitle.Render(truncCells("cache settings", inner-4))),
		"",
		s.fieldRow("use cached data", check, settingsEnabled, labelW, valueW),
	}
	if s.enabled {
		rows = append(rows, s.fieldRow("refresh seconds", s.interval, settingsInterval, labelW, valueW))
	}
	if s.err != "" {
		rows = append(rows, "", line(styleRed.Render(truncCells(s.err, inner))))
	}
	help := "enter: save • space: toggle • esc: cancel"
	rows = append(rows, "", line(styleHelp.Render(truncCells(help, inner))))

	body := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return styleLegend.Width(width).MaxWidth(width).Render(body)
}

// fieldRow puts the label and the bordered input side by side, joined rather
// than concatenated so the box does not staircase.
func (s settingsModel) fieldRow(label, value string, field, labelW, valueW int) string {
	name := lipgloss.NewStyle().
		Width(labelW).
		MaxWidth(labelW).
		PaddingLeft(1).
		Inherit(styleMetrics).
		Render(truncCells(label, labelW-2))
	return lipgloss.JoinHorizontal(lipgloss.Center, name, inputBox(value, valueW, s.field == field))
}
