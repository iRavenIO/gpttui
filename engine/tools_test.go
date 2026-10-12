package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestToolNames(t *testing.T) {
	got := strings.Join(ToolNames(), " ")
	if got != "image research search sketch think" {
		t.Fatal(got)
	}
	e := &Engine{}
	if err := e.SetTool("Search"); err != nil || e.tool != "search" {
		t.Fatalf("%q %v", e.tool, err)
	}
	if err := e.SetTool("nope"); err == nil || !strings.Contains(err.Error(), "image") {
		t.Fatalf("%v", err)
	}
	if err := e.SetTool(""); err != nil || e.tool != "" {
		t.Fatalf("%q %v", e.tool, err)
	}
}

// Picks each tool in a page of its own and types a word after it; nothing
// is sent, and the message box is emptied again.
func TestLiveToolsPick(t *testing.T) {
	if os.Getenv("GPTTUI_LIVE_TOOLS") != "1" {
		t.Skip("set GPTTUI_LIVE_TOOLS=1")
	}
	e, err := StartTab(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	time.Sleep(3 * time.Second)
	for _, name := range []string{"search", "image", "think"} {
		if err := e.pickTool(name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name != "think" {
			if _, err := e.c.eval(focusJS, 5*time.Second); err != nil {
				t.Fatal(err)
			}
			if _, err := e.c.call("Input.insertText", map[string]any{"text": "hello"}, 10*time.Second); err != nil {
				t.Fatal(err)
			}
			raw, _ := e.c.eval(`(`+composerJS+`||{}).innerText||''`, 5*time.Second)
			t.Logf("%s: editor holds %s", name, raw)
		}
		if err := e.clearAttached(); err != nil {
			t.Fatalf("clear after %s: %v", name, err)
		}
		if dirty, err := e.composerDirty(); err != nil || dirty {
			t.Fatalf("%s left the box dirty (%v)", name, err)
		}
	}
	on, err := e.thinkPressed()
	t.Logf("think on: %v %v", on, err)
	if on { // leave the switch as it was found: off
		e.realClick(thinkButtonJS, 3*time.Second)
	}
}
