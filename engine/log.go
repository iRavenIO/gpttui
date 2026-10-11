package engine

import "sync"

var (
	logMu sync.Mutex
	logTo func(format string, args ...any)
)

// SetLog makes the engine record what a later check needs (every page
// load, a browser closed as the last resort) with f; nil records nothing.
func SetLog(f func(format string, args ...any)) {
	logMu.Lock()
	logTo = f
	logMu.Unlock()
}

func logf(format string, args ...any) {
	logMu.Lock()
	f := logTo
	logMu.Unlock()
	if f != nil {
		f(format, args...)
	}
}
