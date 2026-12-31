package ui

import (
	"strings"
	"testing"

	lipgloss "charm.land/lipgloss/v2"
	"github.com/nutanix/ntnx-topo/internal/cache"
)

// tempCacheDir points the cache package at a scratch directory so a test that
// submits the overlay cannot write into the working tree.
func tempCacheDir(t *testing.T) {
	t.Helper()
	prev := cache.BaseDir
	cache.BaseDir = t.TempDir()
	t.Cleanup(func() { cache.BaseDir = prev })
}

func TestSettingsOverlayOpensAndCloses(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)
	if m.settings != nil {
		t.Fatal("the settings overlay is open before S is pressed")
	}

	next, _ := m.Update(key("S"))
	m = next.(TUIModel)
	if m.settings == nil {
		t.Fatal("S did not open the settings overlay")
	}

	next, _ = m.Update(key("esc"))
	m = next.(TUIModel)
	if m.settings != nil {
		t.Fatal("esc did not close the settings overlay")
	}
}

// S is swallowed while the overlay is open: it must not toggle the overlay
// back off, because the checkbox row would then be unreachable by typing.
func TestSettingsOverlaySwallowsKeys(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)
	next, _ := m.Update(key("S"))
	m = next.(TUIModel)

	before := m.showLegend
	for _, k := range []string{"L", "q", "1", "2", "r"} {
		next, _ = m.Update(key(k))
		m = next.(TUIModel)
	}
	if m.settings == nil {
		t.Fatal("a plain key closed the settings overlay")
	}
	if m.showLegend != before {
		t.Error("L reached the dashboard while the settings overlay was open")
	}
	if m.quitting {
		t.Error("q quit the dashboard while the settings overlay was open")
	}
}

// esc must reach settings first, ahead of the legend and the Config pane.
func TestSettingsEscPrecedence(t *testing.T) {
	m := auditModel(t, syntheticState(), 120, 40)

	leftW, topoW, _ := layoutPanes(m.width, m.splitRatio, m.configRatio, m.configOpen)
	hits := m.currentHits(leftW, topoW)
	if len(hits) == 0 {
		t.Skip("no topology hit to open Config with")
	}
	mm, _ := m.openConfig(hits[0])
	m = mm
	m.reconnect = nil
	m.configOpen = true
	m.showLegend = true

	next, _ := m.Update(key("S"))
	m = next.(TUIModel)
	if m.settings == nil {
		t.Fatal("S did not open the settings overlay")
	}

	next, _ = m.Update(key("esc"))
	m = next.(TUIModel)
	if m.settings != nil {
		t.Fatal("esc did not close the settings overlay first")
	}
	if !m.showLegend {
		t.Error("esc closed the legend as well as the settings overlay")
	}
	if !m.configOpen {
		t.Error("esc closed the Config pane as well as the settings overlay")
	}

	// Now the chain continues in the established order: legend, then Config.
	next, _ = m.Update(key("esc"))
	m = next.(TUIModel)
	if m.showLegend {
		t.Error("the second esc did not close the legend")
	}
	if !m.configOpen {
		t.Error("the second esc closed Config as well as the legend")
	}
	next, _ = m.Update(key("esc"))
	m = next.(TUIModel)
	if m.configOpen {
		t.Error("the third esc did not close Config")
	}
}

func TestSettingsInvalidIntervalShowsErrorAndStaysOpen(t *testing.T) {
	tempCacheDir(t)
	m := auditModel(t, syntheticState(), 120, 40)
	next, _ := m.Update(key("S"))
	m = next.(TUIModel)

	// Turn the cache on so the interval row is reachable, then type 59.
	for _, k := range []string{" ", "tab"} {
		next, _ = m.Update(key(k))
		m = next.(TUIModel)
	}
	if !m.settings.enabled {
		t.Fatal("space did not tick the checkbox")
	}
	if m.settings.field != settingsInterval {
		t.Fatalf("tab left the cursor on field %d, want the interval", m.settings.field)
	}
	for i := 0; i < 8; i++ {
		next, _ = m.Update(key("backspace"))
		m = next.(TUIModel)
	}
	for _, k := range []string{"5", "9"} {
		next, _ = m.Update(key(k))
		m = next.(TUIModel)
	}
	if m.settings.interval != "59" {
		t.Fatalf("interval reads %q, want \"59\"", m.settings.interval)
	}

	next, _ = m.Update(key("enter"))
	m = next.(TUIModel)
	if m.settings == nil {
		t.Fatal("an out-of-range interval closed the overlay")
	}
	if m.settings.err == "" {
		t.Error("an out-of-range interval set no error line")
	}
	if !strings.Contains(m.settings.renderWidth(80), m.settings.err) {
		t.Error("the error line is not drawn in the overlay")
	}

	// 86400 is the first value that is too large.
	m.settings.interval = "86400"
	if _, err := m.settings.parseInterval(); err == nil {
		t.Error("86400 seconds was accepted")
	}
	m.settings.interval = "86399"
	if _, err := m.settings.parseInterval(); err != nil {
		t.Errorf("86399 seconds was rejected: %v", err)
	}
	m.settings.interval = "60"
	if _, err := m.settings.parseInterval(); err != nil {
		t.Errorf("60 seconds was rejected: %v", err)
	}
}

func TestSettingsSubmitPersistsAndReachesTheFetcher(t *testing.T) {
	tempCacheDir(t)
	m := auditModel(t, syntheticState(), 120, 40)
	next, _ := m.Update(key("S"))
	m = next.(TUIModel)
	next, _ = m.Update(key(" "))
	m = next.(TUIModel)
	next, _ = m.Update(key("enter"))
	m = next.(TUIModel)

	if m.settings != nil {
		t.Fatal("a valid submit did not close the overlay")
	}
	if !m.cacheSettings.Enabled {
		t.Error("the model did not keep the new settings")
	}
	got, err := cache.LoadSettings()
	if err != nil {
		t.Fatalf("reading the settings back: %v", err)
	}
	want := cache.Settings{Enabled: true, IntervalSeconds: cache.DefaultIntervalSeconds}
	if got != want {
		t.Errorf("persisted %+v, want %+v", got, want)
	}

	// Reopening shows what was saved rather than the defaults.
	next, _ = m.Update(key("S"))
	m = next.(TUIModel)
	if m.settings == nil || !m.settings.enabled {
		t.Error("the reopened overlay does not show the cache as on")
	}
}

// The interval row only exists while the cache is on, so it must not be in the
// tab order either.
func TestSettingsIntervalHiddenWhileDisabled(t *testing.T) {
	s := newSettings(cache.DefaultSettings())
	if got := s.renderWidth(settingsPanelW); strings.Contains(got, "refresh seconds") {
		t.Error("the interval row is drawn while the cache is off")
	}
	s.handleKey(key("tab"))
	if s.field != settingsEnabled {
		t.Errorf("tab moved to field %d with only the checkbox visible", s.field)
	}
	s.enabled = true
	if got := s.renderWidth(settingsPanelW); !strings.Contains(got, "refresh seconds") {
		t.Error("the interval row is missing while the cache is on")
	}
}

func TestSettingsOverlayFitsSmallTerminals(t *testing.T) {
	s := newSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	s.err = "interval must be 60-86399 seconds"
	for _, size := range [][2]int{{200, 50}, {120, 40}, {80, 24}, {60, 20}, {40, 12}, {24, 10}} {
		out := s.renderWidth(size[0] - 2)
		if got := lipgloss.Width(out); got > size[0] {
			t.Errorf("%dx%d: overlay is %d cells wide", size[0], size[1], got)
		}
		for i, ln := range strings.Split(out, "\n") {
			if got := lipgloss.Width(ln); got > size[0] {
				t.Errorf("%dx%d: line %d is %d cells wide", size[0], size[1], i, got)
			}
		}
	}
}

// Every line of the panel must be the same width at every width, or the
// bordered box leaves holes in its own background.
func TestSettingsOverlayIsRectangular(t *testing.T) {
	s := newSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	for width := 22; width <= settingsPanelW+20; width++ {
		out := s.renderWidth(width)
		lines := strings.Split(out, "\n")
		want := lipgloss.Width(lines[0])
		for i, ln := range lines {
			if got := lipgloss.Width(ln); got != want {
				t.Fatalf("width %d: line %d is %d cells, want %d: %q", width, i, got, want, ln)
			}
		}
	}
}
