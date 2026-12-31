package fetcher

import (
	"os"
	"testing"
	"time"

	"github.com/nutanix/ntnx-topo/internal/cache"
	"github.com/nutanix/ntnx-topo/internal/config"
	"github.com/nutanix/ntnx-topo/internal/model"
)

// tempCacheDir points the cache package at a scratch directory and returns it,
// so a test can assert on what did and did not get written.
func tempCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := cache.BaseDir
	cache.BaseDir = dir
	t.Cleanup(func() { cache.BaseDir = prev })
	return dir
}

// newTestFetcher has no endpoints, so a cycle makes no network calls.
func newTestFetcher(t *testing.T) *Fetcher {
	t.Helper()
	ch := make(chan model.StateSnapshot, 8)
	return New(&config.Config{PollInterval: 5 * time.Second, RequestTimeout: time.Second}, ch)
}

// With the cache off the loop must keep the configured poll interval.
func TestPollIntervalCacheOff(t *testing.T) {
	f := newTestFetcher(t)
	if got := f.pollInterval(); got != 5*time.Second {
		t.Errorf("poll interval = %v, want the configured 5s", got)
	}
	// Explicitly disabling changes nothing.
	f.SetCacheSettings(cache.Settings{Enabled: false, IntervalSeconds: 600})
	if got := f.pollInterval(); got != 5*time.Second {
		t.Errorf("poll interval = %v with the cache off, want 5s", got)
	}
}

// With the cache on the loop must use the user's interval instead.
func TestPollIntervalCacheOn(t *testing.T) {
	tempCacheDir(t)
	f := newTestFetcher(t)
	f.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 900})
	if got := f.pollInterval(); got != 900*time.Second {
		t.Errorf("poll interval = %v, want the configured 900s", got)
	}
	f.SetCacheSettings(cache.Settings{Enabled: false, IntervalSeconds: 900})
	if got := f.pollInterval(); got != 5*time.Second {
		t.Errorf("poll interval = %v after switching the cache off, want 5s", got)
	}
}

// A cycle with the cache off must touch no files and create no directory.
func TestCacheOffWritesNothing(t *testing.T) {
	dir := tempCacheDir(t)
	// Remove the directory t.TempDir made so its recreation is detectable.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	f := newTestFetcher(t)
	f.fetchAndPublish()
	f.waitCacheWrites()

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("a cycle with the cache off created %s (err=%v)", dir, err)
	}
	if snap := f.state.Snapshot(); snap.CacheState != model.CacheOff {
		t.Errorf("cache state = %v with the cache off, want CacheOff", snap.CacheState)
	}
}

// Switching the cache on is what creates the directory, and nothing else.
func TestEnablingCacheCreatesTheDirectory(t *testing.T) {
	dir := tempCacheDir(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	f := newTestFetcher(t)

	f.SetCacheSettings(cache.Settings{Enabled: false, IntervalSeconds: 300})
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("disabling the cache created the directory")
	}

	f.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("enabling the cache did not create %s: %v", dir, err)
	}
	if perm := info.Mode().Perm(); perm != cache.DirMode.Perm() {
		t.Errorf("cache directory mode = %v, want %v", perm, cache.DirMode.Perm())
	}
}

// First cycle writes, and the footer ends up on "cached info". The second
// cycle finds the same data and must not write again.
func TestReconcileWritesOnceThenReportsCached(t *testing.T) {
	tempCacheDir(t)
	f := newTestFetcher(t)
	f.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})

	// Put something in the state worth caching.
	f.state.SetInventory(model.Inventory{PCs: []model.PCNode{{
		InventoryItem: model.InventoryItem{ID: "pc-1", Name: "PC one", IP: "10.0.0.1", Kind: model.KindPC},
	}}})

	f.reconcileCache()
	f.waitCacheWrites()

	path := cache.Path(time.Now())
	first, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the first reconcile wrote no file: %v", err)
	}
	if perm := first.Mode().Perm(); perm != cache.FileMode.Perm() {
		t.Errorf("cache file mode = %v, want %v", perm, cache.FileMode.Perm())
	}
	snap := f.state.Snapshot()
	if snap.CacheState != model.CacheFresh {
		t.Errorf("cache state = %v after the write, want CacheFresh", snap.CacheState)
	}
	if snap.CacheUpdatedAt.IsZero() {
		t.Error("no cache timestamp for the footer after the write")
	}

	// The footer timestamp must be the payload's UpdatedAt, not the time of the
	// fetch, so it does not move when nothing changed.
	stamp := snap.CacheUpdatedAt
	time.Sleep(10 * time.Millisecond)
	f.reconcileCache()
	f.waitCacheWrites()

	second, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !second.ModTime().Equal(first.ModTime()) {
		t.Error("an unchanged payload was written again")
	}
	snap = f.state.Snapshot()
	if snap.CacheState != model.CacheFresh {
		t.Errorf("cache state = %v on an unchanged cycle, want CacheFresh", snap.CacheState)
	}
	if !snap.CacheUpdatedAt.Equal(stamp) {
		t.Errorf("the footer timestamp moved from %v to %v on an unchanged cycle", stamp, snap.CacheUpdatedAt)
	}
}

// A new host counts as a change, which is what guarantees a Prism Central the
// operator only just asked for gets into the file.
func TestReconcileTreatsANewHostAsAChange(t *testing.T) {
	tempCacheDir(t)
	f := newTestFetcher(t)
	f.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	f.reconcileCache()
	f.waitCacheWrites()

	f.pcs = append(f.pcs, newPCSource("10.0.0.9", "admin", "pw", true, time.Second))
	f.reconcileCache()
	f.waitCacheWrites()

	got, err := cache.Load(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range got.Hosts {
		if h == "10.0.0.9" {
			found = true
		}
	}
	if !found {
		t.Errorf("the new host is not in the cached hosts %v", got.Hosts)
	}
}

// Config rows are only cached while the cache is on, and only for the kinds
// that are worth caching.
func TestConfigCacheOnlyWhenEnabled(t *testing.T) {
	tempCacheDir(t)
	f := newTestFetcher(t)
	ref := model.EntityRef{Kind: model.EntityPC, ID: "pc-1", Name: "PC one"}
	rows := []model.ConfigField{{Key: "name", Value: "PC one"}}

	// Cache off: a stored row must not be served, since FetchEntityConfig has
	// to behave exactly as it did before.
	f.putConfig(configKey(ref), rows)
	if _, err := f.FetchEntityConfig(ref, model.Inventory{}, model.Cluster{}); err == nil {
		t.Error("with the cache off the call did not reach the API layer")
	}

	f.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	got, err := f.FetchEntityConfig(ref, model.Inventory{}, model.Cluster{})
	if err != nil {
		t.Fatalf("a cached row was not served: %v", err)
	}
	if len(got) != 1 || got[0].Value != "PC one" {
		t.Errorf("served %+v, want the cached row", got)
	}

	// Hosts are not a cached kind, so they always go to the API.
	hostRef := model.EntityRef{Kind: model.EntityHost, ID: "h-1"}
	f.putConfig(configKey(hostRef), rows)
	if _, err := f.FetchEntityConfig(hostRef, model.Inventory{}, model.Cluster{}); err == nil {
		t.Error("a host config was served from the cache")
	}
}

// Rows written in an earlier session must be served after a restart.
func TestConfigRowsSurviveARestart(t *testing.T) {
	tempCacheDir(t)
	ref := model.EntityRef{Kind: model.EntityPE, ID: "cluster-1"}

	first := newTestFetcher(t)
	first.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	first.putConfig(configKey(ref), []model.ConfigField{{Key: "name", Value: "kestrel"}})
	first.reconcileCache()
	first.waitCacheWrites()

	second := newTestFetcher(t)
	second.SetCacheSettings(cache.Settings{Enabled: true, IntervalSeconds: 300})
	second.reconcileCache()
	second.waitCacheWrites()

	got, err := second.FetchEntityConfig(ref, model.Inventory{}, model.Cluster{})
	if err != nil {
		t.Fatalf("the row from the previous session was not served: %v", err)
	}
	if len(got) != 1 || got[0].Value != "kestrel" {
		t.Errorf("served %+v, want the row from the previous session", got)
	}
}

func TestConfigKeyDistinguishesSwitches(t *testing.T) {
	a := configKey(model.EntityRef{Kind: model.EntitySwitch, ID: "", Switch: "sw-top-1"})
	b := configKey(model.EntityRef{Kind: model.EntitySwitch, ID: "", Switch: "sw-top-2"})
	if a == b {
		t.Errorf("two switches share the key %q", a)
	}
}
