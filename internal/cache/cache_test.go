package cache

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nutanix/ntnx-topo/internal/model"
)

func samplePayload(t time.Time) Payload {
	return Payload{
		Inventory: model.Inventory{
			PCs: []model.PCNode{{
				InventoryItem: model.InventoryItem{
					ID: "pc-1", Name: "PC-1", IP: "10.0.0.1",
					Status: model.StatusUp, Kind: model.KindPC,
					Reachable: true, CredsOK: true,
				},
			}},
		},
		Topologies: map[string]model.Cluster{
			"pe-1": {ID: "pe-1", Name: "PE-1", Kind: model.KindPE,
				Nodes: []model.Node{{ID: "host-1", Name: "host-1", Role: model.RoleHost, Status: model.StatusUp, Switch: "sw-a"}}},
		},
		Configs: map[string][]model.ConfigField{
			"pe-1": {{Key: "AOS", Value: "7.5"}},
		},
		Hosts:     []string{"10.0.0.1"},
		FetchedAt: t,
		UpdatedAt: t,
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Settings{Enabled: true, IntervalSeconds: 900}
	if err := SaveSettingsIn(dir, want); err != nil {
		t.Fatalf("SaveSettingsIn: %v", err)
	}
	got, err := LoadSettingsIn(dir)
	if err != nil {
		t.Fatalf("LoadSettingsIn: %v", err)
	}
	if got != want {
		t.Fatalf("round trip: got %+v want %+v", got, want)
	}

	info, err := os.Stat(SettingsPathIn(dir))
	if err != nil {
		t.Fatalf("stat settings: %v", err)
	}
	if perm := info.Mode().Perm(); perm != FileMode {
		t.Errorf("settings mode: got %o want %o", perm, FileMode)
	}
}

func TestSettingsCreatesDirectory0700(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	if err := SaveSettingsIn(dir, Settings{Enabled: true, IntervalSeconds: 60}); err != nil {
		t.Fatalf("SaveSettingsIn: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := info.Mode().Perm(); perm != DirMode {
		t.Errorf("dir mode: got %o want %o", perm, DirMode)
	}
}

func TestLoadSettingsMissingAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	got, err := LoadSettingsIn(dir)
	if err != nil {
		t.Fatalf("missing settings: %v", err)
	}
	if got != DefaultSettings() {
		t.Errorf("missing settings: got %+v want defaults %+v", got, DefaultSettings())
	}

	if err := os.WriteFile(SettingsPathIn(dir), []byte("{not json"), FileMode); err != nil {
		t.Fatal(err)
	}
	got, err = LoadSettingsIn(dir)
	if err != nil {
		t.Fatalf("corrupt settings must not be fatal: %v", err)
	}
	if got != DefaultSettings() {
		t.Errorf("corrupt settings: got %+v want defaults", got)
	}
	// and the caller can overwrite it
	if err := SaveSettingsIn(dir, Settings{Enabled: true, IntervalSeconds: 120}); err != nil {
		t.Fatalf("overwrite corrupt settings: %v", err)
	}
}

func TestSettingsIntervalBounds(t *testing.T) {
	cases := []struct {
		interval int
		ok       bool
	}{
		{59, false},
		{60, true},
		{86399, true},
		{86400, false},
		{0, false},
		{-1, false},
	}
	for _, c := range cases {
		err := Settings{Enabled: true, IntervalSeconds: c.interval}.Validate()
		if c.ok && err != nil {
			t.Errorf("interval %d: want valid, got %v", c.interval, err)
		}
		if !c.ok {
			if err == nil {
				t.Errorf("interval %d: want error, got nil", c.interval)
				continue
			}
			if !errors.Is(err, ErrInterval) {
				t.Errorf("interval %d: want ErrInterval, got %v", c.interval, err)
			}
		}
	}
	if err := SaveSettingsIn(t.TempDir(), Settings{Enabled: true, IntervalSeconds: 59}); !errors.Is(err, ErrInterval) {
		t.Errorf("SaveSettingsIn must reject an invalid interval, got %v", err)
	}
	if err := DefaultSettings().Validate(); err != nil {
		t.Errorf("default settings must be valid: %v", err)
	}
}

func TestLoadMissingPayloadIsEmpty(t *testing.T) {
	dir := t.TempDir()
	p, err := LoadIn(dir, time.Now())
	if err != nil {
		t.Fatalf("missing payload: %v", err)
	}
	if !reflect.DeepEqual(p, Payload{}) {
		t.Errorf("missing payload: got %+v want zero", p)
	}
}

func TestLoadCorruptPayloadIsNotFatal(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if err := os.MkdirAll(dir, DirMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PathIn(dir, now), []byte("garbage"), FileMode); err != nil {
		t.Fatal(err)
	}
	p, err := LoadIn(dir, now)
	if err != nil {
		t.Fatalf("corrupt payload must not be fatal: %v", err)
	}
	if !reflect.DeepEqual(p, Payload{}) {
		t.Errorf("corrupt payload: got %+v want zero", p)
	}
	if err := SaveIn(dir, samplePayload(now)); err != nil {
		t.Fatalf("overwrite corrupt payload: %v", err)
	}
}

func TestPayloadRoundTripAndFileMode(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	want := samplePayload(now)
	if err := SaveIn(dir, want); err != nil {
		t.Fatalf("SaveIn: %v", err)
	}
	got, err := LoadIn(dir, now)
	if err != nil {
		t.Fatalf("LoadIn: %v", err)
	}
	if !got.FetchedAt.Equal(want.FetchedAt) {
		t.Errorf("FetchedAt: got %v want %v", got.FetchedAt, want.FetchedAt)
	}
	got.FetchedAt, got.UpdatedAt = want.FetchedAt, want.UpdatedAt
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload round trip mismatch:\n got %+v\nwant %+v", got, want)
	}
	info, err := os.Stat(PathIn(dir, now))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != FileMode {
		t.Errorf("payload mode: got %o want %o", perm, FileMode)
	}
}

// reconcileAndWrite is the caller flow the fetcher will use: load, reconcile,
// write only when something changed.
func reconcileAndWrite(t *testing.T, dir string, at time.Time, fresh Payload) bool {
	t.Helper()
	old, err := LoadIn(dir, at)
	if err != nil {
		t.Fatalf("LoadIn: %v", err)
	}
	merged, changed := Reconcile(old, fresh)
	if !changed {
		return false
	}
	if err := SaveFile(PathIn(dir, at), merged); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	return true
}

func mtime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.ModTime()
}

func TestUnchangedPayloadDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	p := samplePayload(now)
	if err := SaveIn(dir, p); err != nil {
		t.Fatalf("SaveIn: %v", err)
	}
	path := PathIn(dir, now)
	before := mtime(t, path)

	time.Sleep(20 * time.Millisecond)
	if reconcileAndWrite(t, dir, now, p) {
		t.Fatal("identical payload reported changed")
	}
	if after := mtime(t, path); !after.Equal(before) {
		t.Errorf("file was rewritten: mtime moved %v -> %v", before, after)
	}
}

func TestChangedSectionWrites(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	p := samplePayload(now)
	if err := SaveIn(dir, p); err != nil {
		t.Fatalf("SaveIn: %v", err)
	}
	path := PathIn(dir, now)
	before := mtime(t, path)
	time.Sleep(20 * time.Millisecond)

	fresh := samplePayload(now)
	fresh.Configs["pe-1"] = []model.ConfigField{{Key: "AOS", Value: "7.6"}}
	if !reconcileAndWrite(t, dir, now, fresh) {
		t.Fatal("changed config section reported unchanged")
	}
	if after := mtime(t, path); !after.After(before) {
		t.Errorf("file was not rewritten: mtime %v -> %v", before, after)
	}
	got, err := LoadIn(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Configs["pe-1"][0].Value != "7.6" {
		t.Errorf("merged config: got %+v", got.Configs["pe-1"])
	}
}

func TestReconcileInventoryAndTopologyChanges(t *testing.T) {
	now := time.Now()
	old := samplePayload(now)

	fresh := samplePayload(now)
	fresh.Inventory.PCs[0].Status = model.StatusDegraded
	if merged, changed := Reconcile(old, fresh); !changed {
		t.Error("inventory change reported unchanged")
	} else if merged.Inventory.PCs[0].Status != model.StatusDegraded {
		t.Error("merged inventory did not take the fresh value")
	}

	fresh = samplePayload(now)
	c := fresh.Topologies["pe-1"]
	c.Nodes = append(c.Nodes, model.Node{ID: "cvm-host-1", Role: model.RoleCVM, Status: model.StatusUp})
	fresh.Topologies["pe-1"] = c
	if _, changed := Reconcile(old, fresh); !changed {
		t.Error("topology change reported unchanged")
	}

	// a topology the fresh fetch did not cover survives the merge
	fresh = samplePayload(now)
	delete(fresh.Topologies, "pe-1")
	fresh.Topologies["pe-2"] = model.Cluster{ID: "pe-2", Kind: model.KindPE}
	merged, changed := Reconcile(old, fresh)
	if !changed {
		t.Error("new topology reported unchanged")
	}
	if _, ok := merged.Topologies["pe-1"]; !ok {
		t.Error("merge dropped a topology the fresh fetch did not cover")
	}
}

func TestReconcileHostsAsSet(t *testing.T) {
	now := time.Now()
	old := samplePayload(now)
	old.Hosts = []string{"10.0.0.1", "10.0.0.2"}

	// reordering only is not a change
	fresh := samplePayload(now)
	fresh.Hosts = []string{"10.0.0.2", "10.0.0.1"}
	merged, changed := Reconcile(old, fresh)
	if changed {
		t.Error("reordered host list counted as a change")
	}
	if !reflect.DeepEqual(merged.Hosts, []string{"10.0.0.1", "10.0.0.2"}) {
		t.Errorf("merged hosts: got %v", merged.Hosts)
	}

	// a host absent from the cache is a change
	fresh = samplePayload(now)
	fresh.Hosts = []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}
	merged, changed = Reconcile(old, fresh)
	if !changed {
		t.Error("host absent from the cache did not count as a change")
	}
	if !reflect.DeepEqual(merged.Hosts, []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}) {
		t.Errorf("merged hosts: got %v", merged.Hosts)
	}

	// an empty cache plus any host is a change
	if _, changed := Reconcile(Payload{}, Payload{Hosts: []string{"10.0.0.9"}}); !changed {
		t.Error("first host against an empty cache reported unchanged")
	}
}

func TestReconcileUnchangedKeepsUpdatedAt(t *testing.T) {
	stamp := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	old := samplePayload(stamp)
	fresh := samplePayload(stamp.Add(time.Hour))
	merged, changed := Reconcile(old, fresh)
	if changed {
		t.Fatal("timestamp-only difference counted as a change")
	}
	if !merged.UpdatedAt.Equal(stamp) {
		t.Errorf("UpdatedAt moved without a content change: %v", merged.UpdatedAt)
	}
	if !merged.FetchedAt.Equal(stamp.Add(time.Hour)) {
		t.Errorf("FetchedAt: got %v want the fresh time", merged.FetchedAt)
	}
}

func TestPathRollsOverAtDateBoundary(t *testing.T) {
	dir := t.TempDir()
	before := time.Date(2026, 10, 1, 23, 59, 59, 0, time.UTC)
	after := before.Add(2 * time.Second)

	if got, want := filepath.Base(PathIn(dir, before)), "2026-10-01.json"; got != want {
		t.Errorf("pre-midnight name: got %s want %s", got, want)
	}
	if got, want := filepath.Base(PathIn(dir, after)), "2026-10-02.json"; got != want {
		t.Errorf("post-midnight name: got %s want %s", got, want)
	}

	if err := SaveIn(dir, samplePayload(before)); err != nil {
		t.Fatal(err)
	}
	if err := SaveIn(dir, samplePayload(after)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"2026-10-01.json", "2026-10-02.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("expected %s on disk: %v", name, err)
		}
	}

	// the new day starts from an empty cache, so the first write happens
	if old, err := LoadIn(dir, after.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	} else if _, changed := Reconcile(old, samplePayload(after)); !changed {
		t.Error("first write of a new day reported unchanged")
	}
}

func TestPathUsesBaseDir(t *testing.T) {
	dir := t.TempDir()
	orig := BaseDir
	BaseDir = dir
	defer func() { BaseDir = orig }()

	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	if got, want := Path(at), filepath.Join(dir, "2026-10-01.json"); got != want {
		t.Errorf("Path: got %s want %s", got, want)
	}
	if got, want := SettingsPath(), filepath.Join(dir, SettingsFile); got != want {
		t.Errorf("SettingsPath: got %s want %s", got, want)
	}
	if orig != "cache" {
		t.Errorf("default BaseDir: got %s want cache", orig)
	}
}

func TestPruneKeepsRecentFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	day := func(delta int) string {
		return now.AddDate(0, 0, delta).Format(DateLayout) + ".json"
	}
	names := []string{day(0), day(-1), day(-6), day(-7), day(-40), "settings.json", "notes.txt"}
	for _, n := range names {
		if err := writeFile(filepath.Join(dir, n), []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}

	if err := Prune(dir, 7); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	keep := []string{day(0), day(-1), day(-6), "settings.json", "notes.txt"}
	drop := []string{day(-7), day(-40)}
	for _, n := range keep {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("Prune removed %s: %v", n, err)
		}
	}
	for _, n := range drop {
		if _, err := os.Stat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Errorf("Prune kept %s (err %v)", n, err)
		}
	}
}

func TestPruneDefaultKeepDays(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	recent := filepath.Join(dir, now.AddDate(0, 0, -(DefaultKeepDays-1)).Format(DateLayout)+".json")
	stale := filepath.Join(dir, now.AddDate(0, 0, -DefaultKeepDays).Format(DateLayout)+".json")
	for _, p := range []string{recent, stale} {
		if err := writeFile(p, []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prune(dir, 0); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("default retention removed a file inside the window: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("default retention kept a file outside the window (err %v)", err)
	}
}

func TestPruneMissingDirectory(t *testing.T) {
	if err := Prune(filepath.Join(t.TempDir(), "nope"), 7); err != nil {
		t.Errorf("Prune on a missing directory: %v", err)
	}
}
