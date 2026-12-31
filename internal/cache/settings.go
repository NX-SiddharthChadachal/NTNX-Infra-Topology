// Package cache stores a date-named local JSON copy of the inventory,
// topologies and Config rows, plus the user's cache settings.
//
// Nothing written here is secret material: it holds infrastructure inventory
// (IP addresses, hostnames, UUIDs, switch names) and never credentials.
// Do not add a field that could carry a password or token.
package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// BaseDir is the directory holding the settings file and the date-named
// payload files. Tests override it, or pass an explicit dir to the *In helpers.
var BaseDir = "cache"

const (
	// MinIntervalSeconds is the smallest refresh interval the user may set.
	MinIntervalSeconds = 60
	// MaxIntervalSeconds is the first value that is too large (24h).
	MaxIntervalSeconds = 86400
	// DefaultIntervalSeconds is the interval a fresh settings file starts at.
	DefaultIntervalSeconds = 300

	// SettingsFile is the settings file name inside the cache directory.
	SettingsFile = "settings.json"

	// DirMode is the permission for the cache directory.
	DirMode os.FileMode = 0o700
	// FileMode is the permission for every file the cache writes.
	FileMode os.FileMode = 0o600
)

// ErrInterval is returned by Validate for an out-of-range interval.
var ErrInterval = errors.New("refresh interval out of range")

// Settings is the user's cache configuration, persisted as cache/settings.json.
type Settings struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"intervalSeconds"`
}

// DefaultSettings returns the settings used when no file exists yet.
func DefaultSettings() Settings {
	return Settings{Enabled: false, IntervalSeconds: DefaultIntervalSeconds}
}

// Validate enforces 60 <= IntervalSeconds < 86400.
func (s Settings) Validate() error {
	if s.IntervalSeconds < MinIntervalSeconds || s.IntervalSeconds >= MaxIntervalSeconds {
		return fmt.Errorf("%w: %d not in [%d, %d)", ErrInterval, s.IntervalSeconds, MinIntervalSeconds, MaxIntervalSeconds)
	}
	return nil
}

// SettingsPath returns the settings file path under BaseDir.
func SettingsPath() string { return SettingsPathIn(BaseDir) }

// SettingsPathIn returns the settings file path under dir.
func SettingsPathIn(dir string) string { return filepath.Join(dir, SettingsFile) }

// LoadSettings reads the settings from BaseDir.
func LoadSettings() (Settings, error) { return LoadSettingsIn(BaseDir) }

// LoadSettingsIn reads the settings from dir. A missing or unparseable file is
// not an error: the defaults come back so the caller can carry on and
// overwrite it.
func LoadSettingsIn(dir string) (Settings, error) {
	s := DefaultSettings()
	b, err := os.ReadFile(SettingsPathIn(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return DefaultSettings(), nil
	}
	if s.IntervalSeconds == 0 {
		s.IntervalSeconds = DefaultIntervalSeconds
	}
	return s, nil
}

// SaveSettings writes the settings into BaseDir.
func SaveSettings(s Settings) error { return SaveSettingsIn(BaseDir, s) }

// SaveSettingsIn validates then writes the settings into dir, creating it 0700.
func SaveSettingsIn(dir string, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if err := EnsureDir(dir); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(SettingsPathIn(dir), append(b, '\n'))
}

// EnsureDir creates dir (and parents) with mode 0700.
func EnsureDir(dir string) error {
	return os.MkdirAll(dir, DirMode)
}

// writeFile writes b to path at 0600 via a temp file in the same directory.
func writeFile(path string, b []byte) error {
	if err := EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(FileMode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
