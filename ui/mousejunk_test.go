package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// split feeds a mouse report as the keys it comes as when it is split.
func split(m *window, report string) {
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'['}, Alt: true})
	for _, r := range report {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestASplitMouseReportScrollsAndDoesNotSeek(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	showChat(t, m, strings.Repeat("line\n\n", 80))
	m.View()
	split(m, "<65;80;12M")
	if m.scroll != 3 {
		t.Errorf("the wheel scrolls the chat: scroll %d", m.scroll)
	}
	if m.count != 0 {
		t.Errorf("the digits are no count: %d", m.count)
	}
	split(m, "<64;80;12M")
	if m.scroll != 0 {
		t.Errorf("and back: scroll %d", m.scroll)
	}
}

func TestKeysAfterAltBracketStillWork(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	split(m, "")
	keys(m, "b")
	if !m.listOff {
		t.Error("b after a lone alt+[ is a key")
	}
}
