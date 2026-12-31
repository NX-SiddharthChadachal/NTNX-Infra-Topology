package model

import (
	"sync"
	"time"
)

// CacheState is what the footer says about the local cache.
type CacheState int

const (
	// CacheOff is the cache being disabled: the footer says nothing at all.
	CacheOff CacheState = iota
	// CacheUpdating is a reconcile in flight, so the on-disk copy is behind
	// what is on screen.
	CacheUpdating
	// CacheFresh is the on-disk copy matching what is on screen.
	CacheFresh
)

// ReportState is what the footer says about a report generation or download.
type ReportState int

const (
	// ReportIdle is nothing in flight: the footer says nothing at all.
	ReportIdle ReportState = iota
	// ReportWorking is a generation or download in progress.
	ReportWorking
	// ReportSaved is a report written to disk; the message holds the path.
	ReportSaved
	// ReportFailed is a generation or download that did not finish; the
	// message holds the reason.
	ReportFailed
)

// StateSnapshot is a plain value type that can be freely copied.
// It is sent over channels from the fetcher to the UI.
// Selection lives in the TUI model so a poll does not reset the cursor.
type StateSnapshot struct {
	Inventory   Inventory
	Cluster     Cluster
	Topologies  map[string]Cluster
	APIVersion  string
	LastRefresh time.Time
	LastLatency time.Duration
	Errors      []string
	ActiveFetch bool

	// CacheState and CacheUpdatedAt drive the footer's cache segment.
	// CacheUpdatedAt is the payload's UpdatedAt, which moves only when a
	// content section actually changed, not the time of the last fetch.
	CacheState     CacheState
	CacheUpdatedAt time.Time

	// ReportState and ReportMessage drive the footer's report segment.
	// ReportMessage is the saved path on success and the reason on failure.
	ReportState   ReportState
	ReportMessage string
}

func NewStateSnapshot() StateSnapshot {
	return StateSnapshot{
		Cluster: Cluster{
			Name: "unknown",
		},
		Topologies: map[string]Cluster{},
		APIVersion: "none",
	}
}

// AppState is the mutex-protected state owned by the fetcher.
// Use Snapshot() to get a copy-safe value to send to the UI.
type AppState struct {
	mu   sync.RWMutex
	snap StateSnapshot
}

func NewAppState() *AppState {
	return &AppState{
		snap: NewStateSnapshot(),
	}
}

func (s *AppState) Snapshot() StateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := s.snap
	cp.Inventory = s.snap.Inventory.Clone()
	cp.Cluster.Nodes = make([]Node, len(s.snap.Cluster.Nodes))
	copy(cp.Cluster.Nodes, s.snap.Cluster.Nodes)
	cp.Cluster.Connections = make([]Edge, len(s.snap.Cluster.Connections))
	copy(cp.Cluster.Connections, s.snap.Cluster.Connections)
	cp.Errors = make([]string, len(s.snap.Errors))
	copy(cp.Errors, s.snap.Errors)
	cp.Topologies = make(map[string]Cluster, len(s.snap.Topologies))
	for k, v := range s.snap.Topologies {
		cl := v
		cl.Nodes = make([]Node, len(v.Nodes))
		copy(cl.Nodes, v.Nodes)
		cl.Connections = make([]Edge, len(v.Connections))
		copy(cl.Connections, v.Connections)
		cp.Topologies[k] = cl
	}
	return cp
}

func (s *AppState) SetInventory(inv Inventory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Inventory = inv
}

func (s *AppState) SetCluster(c Cluster) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Cluster = c
	if s.snap.Topologies == nil {
		s.snap.Topologies = map[string]Cluster{}
	}
	if c.ID != "" {
		s.snap.Topologies[c.ID] = c
	}
}

func (s *AppState) SetMeta(apiVersion string, latency time.Duration, errs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.APIVersion = apiVersion
	s.snap.LastLatency = latency
	s.snap.LastRefresh = time.Now()
	s.snap.Errors = errs
}

func (s *AppState) SetActiveFetch(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.ActiveFetch = v
}

// SetCacheStatus records what the footer should say about the cache.
// updatedAt is ignored for CacheOff, which has no timestamp to show.
func (s *AppState) SetCacheStatus(state CacheState, updatedAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.CacheState = state
	if state == CacheOff {
		s.snap.CacheUpdatedAt = time.Time{}
		return
	}
	s.snap.CacheUpdatedAt = updatedAt
}

// SetReportStatus records what the footer should say about reporting.
// message is the saved path for ReportSaved and the reason for ReportFailed.
func (s *AppState) SetReportStatus(state ReportState, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.ReportState = state
	if state == ReportIdle {
		s.snap.ReportMessage = ""
		return
	}
	s.snap.ReportMessage = message
}
