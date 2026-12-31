package fetcher

import (
	"log/slog"
	"sort"
	"time"

	"github.com/nutanix/ntnx-topo/internal/api"
	"github.com/nutanix/ntnx-topo/internal/cache"
	"github.com/nutanix/ntnx-topo/internal/model"
)

// reconcileCache folds the just-fetched data into the day's cache file. It runs
// at the end of every cycle and does nothing at all while the cache is off, so
// a disabled cache touches no files and creates no directory.
//
// When the fresh data matches the file, the footer switches to "cached info"
// with the file's UpdatedAt and nothing is written. When it differs, the footer
// says "updating the cache" and the write happens in the background, because
// the fresh data is already on screen and must not wait for a disk write.
func (f *Fetcher) reconcileCache() {
	if !f.cacheSettings().Enabled {
		return
	}

	now := time.Now()
	// A missing or corrupt file comes back as a zero Payload with a nil error,
	// so absence is simply "nothing cached yet" rather than a failure.
	old, err := cache.Load(now)
	if err != nil {
		slog.Warn("cache load failed", "error", err)
	}
	f.seedConfigs(old.Configs)

	fresh := f.freshPayload(now)
	merged, changed := cache.Reconcile(old, fresh)

	if !changed {
		f.state.SetCacheStatus(model.CacheFresh, merged.UpdatedAt)
		f.publish()
		return
	}

	f.state.SetCacheStatus(model.CacheUpdating, merged.UpdatedAt)
	f.publish()

	f.cacheWrites.Add(1)
	go func() {
		defer f.cacheWrites.Done()
		if err := cache.Save(merged); err != nil {
			slog.Error("cache write failed", "error", err)
			return
		}
		f.state.SetCacheStatus(model.CacheFresh, merged.UpdatedAt)
		f.publish()
	}()
}

// waitCacheWrites blocks until every background cache write has finished.
// Tests use it; the running dashboard never needs to wait.
func (f *Fetcher) waitCacheWrites() { f.cacheWrites.Wait() }

// freshPayload is the cacheable view of what the last cycle produced.
func (f *Fetcher) freshPayload(now time.Time) cache.Payload {
	snap := f.state.Snapshot()
	return cache.Payload{
		Inventory:  snap.Inventory,
		Topologies: snap.Topologies,
		Configs:    f.configSnapshot(),
		Hosts:      f.cachedHosts(),
		FetchedAt:  now,
	}
}

// cachedHosts is the sorted set of hosts this file covers: the ones the
// operator configured, which is what catches the case of asking for a Prism
// Central that was not in yesterday's file.
func (f *Fetcher) cachedHosts() []string {
	f.credMu.Lock()
	hosts := make([]string, 0, len(f.pcs)+1)
	for _, src := range f.pcs {
		if h := api.NormalizeHost(src.host); h != "" {
			hosts = append(hosts, h)
		}
	}
	if f.pe != nil {
		if h := api.NormalizeHost(f.pe.Host()); h != "" {
			hosts = append(hosts, h)
		}
	}
	f.credMu.Unlock()

	sort.Strings(hosts)
	out := hosts[:0]
	for i, h := range hosts {
		if i > 0 && hosts[i-1] == h {
			continue
		}
		out = append(out, h)
	}
	return out
}

// configKey identifies one entity's Config rows inside the payload. The switch
// name is part of the key because a physical switch has no ID of its own.
func configKey(ref model.EntityRef) string {
	key := string(ref.Kind) + ":" + ref.ID
	if ref.Kind == model.EntitySwitch {
		name := ref.Switch
		if name == "" {
			name = ref.Name
		}
		key += ":" + name
	}
	return key
}

// cacheableConfig limits what gets stored to the rows the plan calls for:
// cluster, PC and physical-switch config. Host and CVM rows are left alone.
func cacheableConfig(kind model.EntityKind) bool {
	switch kind {
	case model.EntityPC, model.EntityPE, model.EntitySwitch:
		return true
	}
	return false
}

func (f *Fetcher) cachedConfig(key string) ([]model.ConfigField, bool) {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	fields, ok := f.configs[key]
	if !ok || len(fields) == 0 {
		return nil, false
	}
	out := make([]model.ConfigField, len(fields))
	copy(out, fields)
	return out, true
}

func (f *Fetcher) putConfig(key string, fields []model.ConfigField) {
	if len(fields) == 0 {
		return
	}
	stored := make([]model.ConfigField, len(fields))
	copy(stored, fields)
	f.configMu.Lock()
	defer f.configMu.Unlock()
	if f.configs == nil {
		f.configs = map[string][]model.ConfigField{}
	}
	f.configs[key] = stored
}

// seedConfigs folds the rows already on disk into memory once per process, so
// a restart serves cached Config rows without an API call. Entries fetched in
// this session win.
func (f *Fetcher) seedConfigs(stored map[string][]model.ConfigField) {
	f.credMu.Lock()
	seeded := f.cacheSeeded
	f.cacheSeeded = true
	f.credMu.Unlock()
	if seeded || len(stored) == 0 {
		return
	}
	f.configMu.Lock()
	defer f.configMu.Unlock()
	if f.configs == nil {
		f.configs = map[string][]model.ConfigField{}
	}
	for k, v := range stored {
		if _, ok := f.configs[k]; ok {
			continue
		}
		rows := make([]model.ConfigField, len(v))
		copy(rows, v)
		f.configs[k] = rows
	}
}

func (f *Fetcher) configSnapshot() map[string][]model.ConfigField {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	if len(f.configs) == 0 {
		return nil
	}
	out := make(map[string][]model.ConfigField, len(f.configs))
	for k, v := range f.configs {
		rows := make([]model.ConfigField, len(v))
		copy(rows, v)
		out[k] = rows
	}
	return out
}
