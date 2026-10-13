package control

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAskListen(t *testing.T) {
	// unix socket paths are short; t.TempDir can be too long on macOS
	dir, err := os.MkdirTemp("", "gc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := Path(dir)
	if _, err := Ask(path, Status); !errors.Is(err, ErrNoWindow) {
		t.Fatalf("no window: %v", err)
	}
	var got []string
	stop, err := Listen(path, func(cmd string) Reply {
		got = append(got, cmd)
		return Reply{State: Paused, By: ByTool, Changed: cmd == Pause}
	})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder %v %v", fi.Mode(), err)
	}
	r, err := Ask(path, Pause)
	if err != nil || !r.Changed || !r.Window || r.State != Paused || r.By != ByTool {
		t.Fatalf("pause %+v %v", r, err)
	}
	if _, err := Ask(path, "rm"); err == nil {
		t.Fatal("an unknown command is refused")
	}
	if len(got) != 1 || got[0] != Pause {
		t.Fatalf("handled %v", got)
	}
	stop()
	if _, err := Ask(path, Status); !errors.Is(err, ErrNoWindow) {
		t.Fatalf("closed: %v", err)
	}
}
