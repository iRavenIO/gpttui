package engine

import (
	"os"
	"path/filepath"
)

// dataDir holds the browser profile, the engine and the log
// (~/Library/Application Support/gpttui).
func dataDir() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "gpttui")
	}
	return filepath.Join(os.Getenv("HOME"), ".local/share/gpttui")
}

// amtuiDataDir is where amtui keeps its Chrome for Testing, which we reuse.
func amtuiDataDir() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "amtui")
	}
	return filepath.Join(os.Getenv("HOME"), ".local/share/applemusic-tui")
}
