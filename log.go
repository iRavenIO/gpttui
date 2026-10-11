package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
)

// The window's log, <data>/gpttui.log: what happened and what failed, so a
// problem can be traced afterwards. It holds keys of the normal mode, the
// status line and errors; never what is typed into the message box, never
// chat text, never tokens.

const logMax = 1 << 20 // start over past 1 MB

var (
	logMu   sync.Mutex
	logFile *os.File
)

func logPath() string { return filepath.Join(engine.DataDir(), "gpttui.log") }

// openLog opens the log for the window (what is "") or a command, and
// makes the engine record into it too.
func openLog(what string) {
	logMu.Lock()
	open := logFile != nil
	logMu.Unlock()
	if open {
		return
	}
	p := logPath()
	if fi, err := os.Stat(p); err == nil && fi.Size() > logMax {
		os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return // no log is no reason to refuse to start
	}
	logMu.Lock()
	logFile = f
	logMu.Unlock()
	engine.SetLog(logf)
	if what == "" {
		logf("start %s", version)
	} else {
		logf("start %s: gpttui %s", version, what)
	}
}

func closeLog() {
	engine.SetLog(nil)
	logMu.Lock()
	defer logMu.Unlock()
	if logFile != nil {
		logFile.Close()
		logFile = nil
	}
}

func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	if logFile == nil {
		return
	}
	line := strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", " ")
	fmt.Fprintf(logFile, "%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), line)
}

// logErr records a failed backend call with the method it came from.
func logErr(err error) {
	name := "?"
	if pc, _, _, ok := runtime.Caller(2); ok {
		if f := runtime.FuncForPC(pc); f != nil {
			name = f.Name()[strings.LastIndex(f.Name(), ".")+1:]
		}
	}
	logf("error %s: %v", name, err)
}
