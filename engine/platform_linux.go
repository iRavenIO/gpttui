package engine

import (
	"os"
	"path/filepath"
)

// dataDir holds the browser profile, the engine and the log.
func dataDir() string {
	return filepath.Join(os.Getenv("HOME"), ".local/share/gpttui")
}

// amtuiDataDir is where amtui keeps its Chrome for Testing, which we reuse.
func amtuiDataDir() string {
	return filepath.Join(os.Getenv("HOME"), ".local/share/applemusic-tui")
}

// micHint is added to the errors of a microphone that does not start.
const micHint = ""
