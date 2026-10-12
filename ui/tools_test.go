package ui

import (
	"errors"
	"strings"
	"testing"
)

func (f *fakeBackend) SetTool(name string) error {
	f.log("tool " + name)
	return nil
}

func TestToolIsForOneMessage(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, _, _ := newTest(t, b)
	keys(m, "n", "esc", ":")
	typeText(m, "tool search")
	keys(m, "enter")
	if m.tool != "search" {
		t.Fatalf("tool %q status %q", m.tool, m.status)
	}
	if !strings.Contains(m.View(), "tool: search") {
		t.Fatal("the status line does not show the tool")
	}
	keys(m, "i")
	typeText(m, "news today")
	keys(m, "enter")
	if !b.has("tool search") || m.tool != "" {
		t.Fatalf("calls %v tool %q", b.calls, m.tool)
	}
	// the next message has none
	keys(m, "esc", "i")
	typeText(m, "and then")
	keys(m, "enter")
	if b.count("tool ") != 1 || b.count("tool search") != 1 { // the second message went with no tool
		t.Fatalf("calls %v", b.calls)
	}
}

func TestToolPlusKeyOpensTheLine(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{convs: sampleConvs(1)})
	keys(m, "+")
	if m.popup != popCmdline || m.cmd.Text != "tool " {
		t.Fatalf("popup %v %q", m.popup, m.cmd.Text)
	}
	typeText(m, "se")
	if len(m.cmd.Menu) != 1 || m.cmd.Menu[0].Insert != "search" {
		t.Fatalf("menu %v", m.cmd.Menu)
	}
}

func TestToolOffAndUnknown(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{convs: sampleConvs(1)})
	m.tool = "image"
	keys(m, ":")
	typeText(m, "tool off")
	keys(m, "enter")
	if m.tool != "" {
		t.Fatal("not cleared")
	}
	keys(m, ":")
	typeText(m, "tool dance")
	keys(m, "enter")
	if m.tool != "" || !strings.Contains(m.status, "no tool") {
		t.Fatalf("status %q", m.status)
	}
}

func TestDeepResearchAsksFirst(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, _, _ := newTest(t, b)
	keys(m, "n", "esc", ":")
	typeText(m, "tool research")
	keys(m, "enter", "i")
	typeText(m, "history of tea")
	keys(m, "enter")
	if m.ask == nil || b.has("tool research") {
		t.Fatalf("no question first: %v", b.calls)
	}
	keys(m, "n")
	if b.has("tool research") || m.tool != "research" {
		t.Fatalf("sent after no: %v tool %q", b.calls, m.tool)
	}
	keys(m, "enter", "y")
	if !b.has("tool research") || m.tool != "" {
		t.Fatalf("calls %v tool %q", b.calls, m.tool)
	}
}

func TestRefusedSendKeepsTheTool(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1), sendErr: errors.New("boom")}
	m, _, _ := newTest(t, b)
	keys(m, "n")
	m.tool = "search"
	keys(m, "i")
	typeText(m, "hi")
	keys(m, "enter")
	if m.tool != "search" {
		t.Fatalf("tool lost: %q", m.tool)
	}
}
