//go:build !linux

package engine

// Chrome for Testing on macOS needs nothing from the system.
func ensureLibs(exe string, progress func(string)) error { return nil }
