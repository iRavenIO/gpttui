package ui

import (
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// safeBackend is the full fake with errors to hand out in turn.
type safeBackend struct {
	*fullBackend
	smu       sync.Mutex
	openErrs  []error // Open answers these first, one per call
	openTitle string
	convsErr  error
}

func newSafe(n int) *safeBackend { return &safeBackend{fullBackend: newFull(n), openTitle: "Opened"} }

func (s *safeBackend) Open(id string) (Thread, error) {
	s.smu.Lock()
	var err error
	if len(s.openErrs) > 0 {
		err, s.openErrs = s.openErrs[0], s.openErrs[1:]
	}
	title := s.openTitle
	s.smu.Unlock()
	if err != nil {
		s.log("open " + id + " failed")
		return Thread{}, err
	}
	t, _ := s.fullBackend.Open(id)
	t.Title = title
	return t, nil
}

func (s *safeBackend) Conversations(offset, limit int) ([]Conversation, error) {
	s.smu.Lock()
	err := s.convsErr
	s.smu.Unlock()
	if err != nil {
		s.log("conversations failed")
		return nil, err
	}
	return s.fullBackend.Conversations(offset, limit)
}

func pasted(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true}
}

func TestShareNeedsOneDeliberateY(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	keys(m, "enter", "l")
	// "Sy" typed together: S asks, the y that came with it is dropped
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Sy")}))
	if m.ask == nil || b.has("share") {
		t.Fatalf("Sy: ask %v calls %v", m.ask != nil, b.calls)
	}
	// while asked: a pasted "yes", a pasted "y", keys typed together, alt+y
	for _, k := range []tea.KeyMsg{pasted("yes"), pasted("y"), {Type: tea.KeyRunes, Runes: []rune("yy")}, {Type: tea.KeyRunes, Runes: []rune("y"), Alt: true}} {
		drive(m, m.key(k))
		if m.ask == nil || b.has("share") {
			t.Fatalf("%q answered yes", k.String())
		}
	}
	keys(m, "n")
	if m.ask != nil || b.has("share") {
		t.Fatal("n")
	}
	// a pasted "Say yes" outside the composer is not taken as keys at all
	drive(m, m.key(pasted("Say yes")))
	if m.ask != nil || b.has("share") {
		t.Fatalf("paste: ask %v calls %v", m.ask != nil, b.calls)
	}
	// one y typed on its own answers
	keys(m, "S", "y")
	if !b.has("share c0") {
		t.Fatal("a single y must share")
	}
	// fast keys without a question are still split
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jk")}))
	if m.ask != nil {
		t.Fatal("jk asked")
	}
}

func TestVoiceEndBeforeTheChannel(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	keys(m, "enter", "l")
	m.startTalk() // VoiceStart has not answered yet
	drive(m, m.key(keyMsg("esc")))
	if !m.talk.ending || !m.talk.endEarly || b.count("voice end") != 1 {
		t.Fatalf("esc before the channel: ending %v early %v ends %d", m.talk.ending, m.talk.endEarly, b.count("voice end"))
	}
	// the channel arrives: the end is asked again, now that it can be done
	ch := make(chan VoiceEvent, 1)
	drive(m, m.voiceStarted(voiceStartedMsg{ch: ch}))
	if b.count("voice end") != 2 || m.talk.endEarly {
		t.Fatalf("ends %d", b.count("voice end"))
	}
	ch <- VoiceEvent{State: "ended", ConversationID: "c0"}
	close(ch)
	drive(m, waitVoice(ch))
	if m.talk.on || m.busy != pageIdle {
		t.Fatalf("on %v busy %v", m.talk.on, m.busy)
	}

	// cancelled before Start Voice was clicked
	m.startTalk()
	drive(m, m.key(keyMsg("v")))
	drive(m, m.voiceStarted(voiceStartedMsg{err: ErrVoiceCancelled}))
	if m.talk.on || m.busy != pageIdle || m.bad || m.status != "Voice mode cancelled" {
		t.Fatalf("cancelled: on %v busy %v %q", m.talk.on, m.busy, m.status)
	}
}

func TestReopenAfterVoiceRetries(t *testing.T) {
	b := newSafe(1)
	b.openErrs = []error{ErrPageChanged}
	b.openTitle = "Two plus two"
	m, _, _ := newTest(t, b)
	m.startTalk()
	drive(m, m.voiceStarted(voiceStartedMsg{ch: b.voiceCh}))
	cmd := m.voiceEvent(voiceEventMsg{ev: VoiceEvent{State: "ended", ConversationID: "c-voice", Turns: []VoiceTurn{{Role: "user", Text: "hi"}}}, ok: true})
	drive(m, cmd) // the open fails; the retry waits reopenAfter
	if !b.has("open c-voice failed") || m.bad || m.reopen != "c-voice" || m.reopenTry {
		t.Fatalf("first open: %v %q", b.calls, m.status)
	}
	if m.thread.ID != "c-voice" || len(m.thread.Messages) != 1 {
		t.Fatal("the transcript stays in view meanwhile")
	}
	before := b.count("conversations 0 28")
	drive(m, func() tea.Msg { return reopenMsg{"c-voice"} })
	if m.thread.Title != "Two plus two" || m.busy != pageIdle || m.reopen != "" || m.bad {
		t.Fatalf("reopen: %q busy %v %q", m.thread.Title, m.busy, m.status)
	}
	if b.count("conversations 0 28") != before || m.convs[0].ID != "c-voice" {
		t.Fatal("after voice mode the chat goes to the top without a list request")
	}
	if strings.Contains(m.View(), "Inspected") {
		t.Fatal("a raw CDP error is shown")
	}

	// a second failure is shown in plain words, no third try
	b.openErrs = []error{ErrPageChanged, ErrPageChanged}
	m.startTalk()
	drive(m, m.voiceStarted(voiceStartedMsg{ch: b.voiceCh}))
	drive(m, m.voiceEvent(voiceEventMsg{ev: VoiceEvent{State: "ended", ConversationID: "c-voice"}, ok: true}))
	drive(m, func() tea.Msg { return reopenMsg{"c-voice"} })
	if !m.bad || m.status != "The ChatGPT page was changing; try again." || m.reopen != "" {
		t.Fatalf("second failure: %q", m.status)
	}
}

func TestReopenFetchesTheTitleOnce(t *testing.T) {
	b := newSafe(0)
	b.openTitle = "" // ChatGPT has not named it yet
	m, _, _ := newTest(t, b)
	m.startTalk()
	drive(m, m.voiceStarted(voiceStartedMsg{ch: b.voiceCh}))
	drive(m, m.voiceEvent(voiceEventMsg{ev: VoiceEvent{State: "ended", ConversationID: "c-voice"}, ok: true}))
	if m.thread.ID != "c-voice" || m.thread.Title != "" || m.convs[0].ID != "c-voice" {
		t.Fatalf("thread %q %q", m.thread.ID, m.thread.Title)
	}
	if !strings.Contains(m.View(), "New chat") {
		t.Fatal("a chat without a title shows New chat")
	}
	b.mu.Lock()
	b.titles = map[string]string{"c-voice": "Simple addition"}
	b.mu.Unlock()
	drive(m, func() tea.Msg { return titleCheckMsg{"c-voice"} })
	if m.thread.Title != "Simple addition" || m.convs[0].Title != "Simple addition" || !strings.Contains(m.View(), "Simple addition") {
		t.Fatalf("title %q", m.thread.Title)
	}
	if b.count("title c-voice") != 1 || b.count("conversations 0 28") != 1 {
		t.Fatalf("calls %v", b.calls)
	}
	// a named chat is not fetched again
	drive(m, func() tea.Msg { return titleCheckMsg{"c-voice"} })
	if b.count("title c-voice") != 1 {
		t.Fatal("fetched twice")
	}
}

func TestListErrorKeepsTheListAndBacksOff(t *testing.T) {
	b := newSafe(5)
	m, _, _ := newTest(t, b)
	if len(m.convs) != 5 {
		t.Fatalf("loaded %d", len(m.convs))
	}
	b.convsErr = ErrRateLimited
	drive(m, m.requestList(true)) // within the gap: a slot is booked
	if b.count("conversations failed") != 0 || !m.listSlot {
		t.Fatal("the gate let a second request out at once")
	}
	later(m, 61*time.Second)
	slot(m)
	if len(m.convs) != 5 || m.listFails != 1 || m.status != "ChatGPT is limiting requests: the list will refresh in a minute" {
		t.Fatalf("429: %d fails %d %q", len(m.convs), m.listFails, m.status)
	}
	// wishes while it waits are one
	drive(m, m.requestList(true))
	drive(m, m.requestList(false))
	if b.count("conversations failed") != 1 {
		t.Fatal("the list was asked again while waiting")
	}
	// then quietly 60 s, 120 s, 240 s
	m.status = ""
	for i, wait := range []time.Duration{60, 120, 240, 240} {
		later(m, (wait-1)*time.Second)
		slot(m)
		if b.count("conversations failed") != i+1 {
			t.Fatalf("asked before %d s passed", wait)
		}
		later(m, time.Second)
		slot(m)
		if b.count("conversations failed") != i+2 || m.status != "" {
			t.Fatalf("after %d s: %d %q", wait, b.count("conversations failed"), m.status)
		}
	}
	b.convsErr = nil
	later(m, 241*time.Second)
	slot(m)
	if m.listFails != 0 || len(m.convs) != 5 || b.count("conversations 0 28") != 2 {
		t.Fatalf("after: fails %d %v", m.listFails, b.calls)
	}
	// an empty list on the first load: one request, no hammering
	e := newSafe(0)
	e.convsErr = ErrRateLimited
	m2, _, _ := newTest(t, e)
	if e.count("conversations failed") != 1 || !m2.listSlot {
		t.Fatalf("first load: %d", e.count("conversations failed"))
	}
}

func TestOtherRateLimitsInPlainWords(t *testing.T) {
	b := newSafe(1)
	b.openErrs = []error{ErrRateLimited}
	m, _, _ := newTest(t, b)
	keys(m, "enter")
	if m.status != "ChatGPT is limiting requests: wait a minute and try again." || b.count("open c0 failed") != 1 {
		t.Fatalf("open: %q", m.status)
	}
	b.shareErr = ErrRateLimited
	keys(m, "enter", "l", "S", "y")
	if m.status != "ChatGPT is limiting requests: wait a minute and try again." || b.count("share c0") != 1 {
		t.Fatalf("share: %q", m.status)
	}
}
