package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nutanix/ntnx-topo/internal/model"
)

// DefaultKeepDays is the retention Prune uses by default.
const DefaultKeepDays = 30

// DateLayout is the date format used for payload file names.
const DateLayout = "2006-01-02"

// Payload is one day's cached view: everything the frontend needs to draw,
// plus the on-demand Config rows. It never carries credentials.
type Payload struct {
	Inventory  model.Inventory                `json:"inventory"`
	Topologies map[string]model.Cluster       `json:"topologies"`
	Configs    map[string][]model.ConfigField `json:"configs"` // keyed by entity ID
	Hosts      []string                       `json:"hosts"`   // which PCs this file covers
	FetchedAt  time.Time                      `json:"fetchedAt"`
	UpdatedAt  time.Time                      `json:"updatedAt"`
}

// writeMu serialises writes so concurrent reconciles cannot interleave.
var writeMu sync.Mutex

// Path returns the payload file for t's date under BaseDir, e.g.
// cache/2026-10-01.json. The date comes from t, so the first write after
// midnight naturally lands in a new file.
func Path(t time.Time) string { return PathIn(BaseDir, t) }

// PathIn returns the payload file for t's date under dir.
func PathIn(dir string, t time.Time) string {
	return filepath.Join(dir, t.Format(DateLayout)+".json")
}

// Load reads the payload for t's date from BaseDir.
func Load(t time.Time) (Payload, error) { return LoadIn(BaseDir, t) }

// LoadIn reads the payload for t's date from dir.
func LoadIn(dir string, t time.Time) (Payload, error) {
	return LoadFile(PathIn(dir, t))
}

// LoadFile reads a payload file. A missing file is a normal empty result, and
// a corrupt file is reported as empty with ok=false so the caller can carry on
// and overwrite it. Only real I/O failures come back as an error.
func LoadFile(path string) (Payload, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Payload{}, nil
		}
		return Payload{}, err
	}
	var out Payload
	if err := json.Unmarshal(b, &out); err != nil {
		return Payload{}, nil
	}
	return out, nil
}

// Save writes p to the file for its own date (FetchedAt, or now when unset)
// under BaseDir.
func Save(p Payload) error { return SaveIn(BaseDir, p) }

// SaveIn writes p under dir, creating the directory 0700 and the file 0600.
func SaveIn(dir string, p Payload) error {
	t := p.FetchedAt
	if t.IsZero() {
		t = time.Now()
	}
	return SaveFile(PathIn(dir, t), p)
}

// SaveFile writes p to path, creating the directory 0700 and the file 0600.
func SaveFile(path string, p Payload) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	return writeFile(path, append(b, '\n'))
}

// Reconcile compares old (what is on disk) with fresh (what the API just
// returned) section by section and returns the payload to persist. When
// changed is false nothing differs and the caller must skip the write
// entirely. Hosts are compared as a set, so a host absent from the cache is a
// change while a reordered host list is not.
func Reconcile(old, fresh Payload) (merged Payload, changed bool) {
	merged = old

	if !reflect.DeepEqual(old.Inventory, fresh.Inventory) {
		merged.Inventory = fresh.Inventory
		changed = true
	}

	if topos, diff := mergeTopologies(old.Topologies, fresh.Topologies); diff {
		merged.Topologies = topos
		changed = true
	}

	if cfgs, diff := mergeConfigs(old.Configs, fresh.Configs); diff {
		merged.Configs = cfgs
		changed = true
	}

	if hosts, diff := mergeHosts(old.Hosts, fresh.Hosts); diff {
		merged.Hosts = hosts
		changed = true
	}

	if !fresh.FetchedAt.IsZero() {
		merged.FetchedAt = fresh.FetchedAt
	}
	if changed {
		merged.UpdatedAt = fresh.UpdatedAt
		if merged.UpdatedAt.IsZero() {
			merged.UpdatedAt = time.Now()
		}
	}
	return merged, changed
}

// mergeTopologies keeps entries the fresh fetch did not cover (only the
// selected cluster's topology is fetched per poll) and overwrites the rest.
func mergeTopologies(old, fresh map[string]model.Cluster) (map[string]model.Cluster, bool) {
	out := make(map[string]model.Cluster, len(old)+len(fresh))
	for k, v := range old {
		out[k] = v
	}
	changed := false
	for k, v := range fresh {
		if prev, ok := out[k]; !ok || !reflect.DeepEqual(prev, v) {
			out[k] = v
			changed = true
		}
	}
	return out, changed
}

// mergeConfigs merges the on-demand Config rows the same way.
func mergeConfigs(old, fresh map[string][]model.ConfigField) (map[string][]model.ConfigField, bool) {
	out := make(map[string][]model.ConfigField, len(old)+len(fresh))
	for k, v := range old {
		out[k] = v
	}
	changed := false
	for k, v := range fresh {
		if prev, ok := out[k]; !ok || !reflect.DeepEqual(prev, v) {
			out[k] = v
			changed = true
		}
	}
	return out, changed
}

// mergeHosts compares the host lists as sets. The result is the sorted union,
// so order-only differences never count as a change.
func mergeHosts(old, fresh []string) ([]string, bool) {
	set := map[string]struct{}{}
	for _, h := range old {
		set[h] = struct{}{}
	}
	before := len(set)
	for _, h := range fresh {
		set[h] = struct{}{}
	}
	union := make([]string, 0, len(set))
	for h := range set {
		union = append(union, h)
	}
	sort.Strings(union)
	return union, len(set) != before
}

// Prune deletes payload files in dir older than keepDays whole days before
// today. keepDays <= 0 uses DefaultKeepDays. A missing directory is not an
// error.
func Prune(dir string, keepDays int) error {
	if keepDays <= 0 {
		keepDays = DefaultKeepDays
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	now := time.Now()
	cutoff := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).
		AddDate(0, 0, -(keepDays - 1))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		day, err := time.ParseInLocation(DateLayout, strings.TrimSuffix(name, ".json"), now.Location())
		if err != nil {
			continue // settings.json and anything else we did not name
		}
		if day.Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}
