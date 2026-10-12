package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSensitivePastedPathsStayText(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	hidden := filepath.Join(dir, ".secret")
	os.MkdirAll(hidden, 0o700)
	cases := []string{
		writeFile(t, hidden, "a.txt", 1),
		writeFile(t, dir, ".env", 1),
		writeFile(t, dir, "cert.pem", 1),
		writeFile(t, dir, "site.key", 1),
		writeFile(t, dir, "id_rsa", 1),
	}
	keys(m, "i")
	for _, p := range cases {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(p), Paste: true})
		if len(m.att.pending) != 0 {
			t.Fatalf("%s was attached", p)
		}
		if !strings.Contains(m.ta.Value(), p) || !strings.Contains(m.status, "Pasted as text; use :attach") {
			t.Fatalf("%s: %q %q", p, m.ta.Value(), m.status)
		}
		m.ta.Reset()
	}
	ok := writeFile(t, dir, "notes.txt", 1)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(ok), Paste: true})
	if len(m.att.pending) != 1 {
		t.Fatal("an ordinary file still attaches")
	}
	m.execute("attach " + cases[1])
	if len(m.att.pending) != 2 {
		t.Fatal(":attach sends a hidden file when asked")
	}
}

func TestSweepPasteRemovesOnlyOldPastedFiles(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := m.pasteDir()
	os.MkdirAll(dir, 0o700)
	old := writeFile(t, dir, "Pasted text.txt", 1)
	fresh := writeFile(t, dir, "Pasted image.png", 1)
	other := writeFile(t, dir, "mine.txt", 1)
	past := time.Now().Add(-48 * time.Hour)
	os.Chtimes(old, past, past)
	os.Chtimes(other, past, past)
	m.sweepPaste()
	if _, err := os.Stat(old); err == nil {
		t.Fatal("old paste kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh paste removed")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("a file that is not a paste was removed")
	}
}

func TestCommandPrefixesResolve(t *testing.T) {
	for in, want := range map[string]string{
		"op": "open", "ope": "open", "o": "open", "image": "image", "i": "image", "im": "image",
		"att": "attach", "a": "attach", "det": "detach", "de": "detach", "dic": "dictate",
		"re": "re", "rea": "read", "rel": "reload", "un": "unshare",
	} {
		if got := resolveCommand(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestPictureOnlyAnswerHasNoCopyOrRead(t *testing.T) {
	c := newChart(t, protoKitty, "")
	c.m.thread.Messages[1].Text = ""
	var keysSeen []string
	for _, a := range c.m.actions(1) {
		keysSeen = append(keysSeen, a.key)
	}
	got := strings.Join(keysSeen, " ")
	if got != "S o" {
		t.Fatalf("actions: %q", got)
	}
	c.m.thread.Messages[1].Text = "words"
	keysSeen = nil
	for _, a := range c.m.actions(1) {
		keysSeen = append(keysSeen, a.key)
	}
	if got := strings.Join(keysSeen, " "); got != "y S r o" {
		t.Fatalf("actions: %q", got)
	}
}

func TestRestoreSendDedupesByPath(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	p := writeFile(t, t.TempDir(), "a.txt", 1)
	m.addFile(p, false)
	m.takeForSend()
	m.addFile(p, false)
	m.restoreSend()
	if len(m.att.pending) != 1 {
		t.Fatalf("%v", pending(m))
	}
}

func TestCtrlVDoesNotBlockTheWindow(t *testing.T) {
	m, clip := newAttachTest(t, &fakeBackend{})
	clip.types = map[string]string{"wl-paste": "image/png\n"}
	clip.image = []byte("\x89PNG")
	keys(m, "i")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if len(clip.calls) != 0 || len(m.att.pending) != 0 {
		t.Fatal("the clipboard was read on the window's own goroutine")
	}
	drive(m, cmd)
	if len(m.att.pending) != 1 {
		t.Fatal("not attached after the read")
	}
}
