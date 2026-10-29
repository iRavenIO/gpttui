package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// fullBackend is the fake with sharing, dictation and voice mode.
type fullBackend struct {
	*fakeBackend
	shareErr error
	dictText string
	voiceErr error
	voiceCh  chan VoiceEvent
}

func newFull(n int) *fullBackend {
	return &fullBackend{fakeBackend: &fakeBackend{convs: sampleConvs(n)}, voiceCh: make(chan VoiceEvent)}
}

func (f *fullBackend) Share(id string) (string, string, error) {
	f.log("share " + id)
	if f.shareErr != nil {
		return "", "", f.shareErr
	}
	return "https://chatgpt.com/share/s-" + id, "s-" + id, nil
}

func (f *fullBackend) Unshare(id string) error { f.log("unshare " + id); return nil }

func (f *fullBackend) DictateStart() error { f.log("dictate start"); return nil }

func (f *fullBackend) DictateStop() (string, error) {
	f.log("dictate stop")
	return f.dictText, nil
}

func (f *fullBackend) VoiceStart() (<-chan VoiceEvent, error) {
	f.log("voice start")
	if f.voiceErr != nil {
		return nil, f.voiceErr
	}
	return f.voiceCh, nil
}

func (f *fullBackend) VoiceMute(muted bool) error {
	f.log(fmt.Sprintf("voice mute %v", muted))
	return nil
}
func (f *fullBackend) VoiceEnd() error { f.log("voice end"); return nil }

func (f *fullBackend) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func actionHits(m *window) map[int]hit {
	out := map[int]hit{}
	for _, h := range m.hits {
		if h.kind == hitAction {
			out[h.act] = h
		}
	}
	return out
}

func click(m *window, h hit) {
	drive(m, m.mouse(tea.MouseMsg{X: h.x + 1, Y: h.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
}

func TestActionRow(t *testing.T) {
	b := newFull(1)
	m, sys, copied := newTest(t, b)
	sys.have["mpv"] = true
	keys(m, "enter", "l")
	view := m.View()
	code1, code2 := codeNum(cannedAnswer, 1), codeNum(cannedAnswer, 2)
	for _, want := range []string{"y Copy", "S Share", "r Read aloud", "Copy a block", "1y", fmt.Sprintf("%dy", code1), fmt.Sprintf("%dy", code2)} {
		if !strings.Contains(view, want) {
			t.Errorf("the action row lacks %q:\n%s", want, view)
		}
	}
	// given room, each block pill says what the block is; in a narrow
	// window the labels go rather than the blocks
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	wide := m.View()
	for _, want := range []string{fmt.Sprintf("%dy go", code1), fmt.Sprintf("%dy sh", code2), "1y Text"} {
		if !strings.Contains(wide, want) {
			t.Errorf("the wide action row lacks %q:\n%s", want, wide)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.View()
	hits := actionHits(m)
	for _, act := range []int{actCopy, actShare, actRead, actCode + code1, actCode + code2} {
		if _, ok := hits[act]; !ok {
			t.Fatalf("no hit for action %d: %v", act, hits)
		}
	}
	// a click on a pill wins over the message row it is on
	click(m, hits[actCode+code2])
	click(m, hits[actCopy])
	if len(*copied) != 2 || (*copied)[0] != "echo two" || (*copied)[1] != cannedAnswer {
		t.Fatalf("copied %q", *copied)
	}
	click(m, hits[actShare])
	if m.ask == nil || b.has("share") {
		t.Fatal("share must ask first")
	}
	keys(m, "n")
	m.View()
	click(m, actionHits(m)[actRead])
	if !b.has("speak c0 a1") {
		t.Fatalf("read aloud not started: %v", b.calls)
	}
	m.stopSpeaking()
	// the row follows the selection and is only under answers
	keys(m, "k")
	m.View()
	if len(actionHits(m)) != 0 || strings.Contains(m.View(), "S Share") {
		t.Fatal("no action row under your own message")
	}
	// hovering lights a pill up and leaving puts it back
	keys(m, "j")
	m.View()
	h := actionHits(m)[actShare]
	m.mouse(tea.MouseMsg{X: h.x + 1, Y: h.y, Action: tea.MouseActionMotion})
	if m.hover.act != actShare {
		t.Fatalf("hover %+v", m.hover)
	}
	m.mouse(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionMotion})
	if m.hover.act != actNone {
		t.Fatal("hover stays")
	}
}

func TestActionRowKeepsScrollingRight(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 16})
	keys(m, "enter", "l", "G")
	m.View()
	lines := m.layout(96)
	if lines[len(lines)-1].kind != lineActions {
		t.Fatal("the action row is the last line")
	}
	if !strings.Contains(m.View(), "y Copy") {
		t.Fatal("G shows the end, the action row included")
	}
	// selecting the first message brings it into view; the row goes with
	// the selection
	keys(m, "g", "g")
	m.View()
	if m.scroll != 0 || len(actionHits(m)) != 0 {
		t.Fatalf("scroll %d", m.scroll)
	}
	// no row while the answer is written
	m.thread.Messages = append(m.thread.Messages, Message{Role: "user", Text: "q"}, Message{Role: "assistant", Text: "part"})
	m.busy, m.sentAt, m.msgSel = pageStreaming, 2, 3
	if m.actionsAt() != -1 {
		t.Fatal("an answer being written has no action row")
	}
}

func TestShareAsksAndCopies(t *testing.T) {
	b := newFull(1)
	m, _, copied := newTest(t, b)
	keys(m, "enter", "l", "S")
	if m.ask == nil || !strings.Contains(m.View(), "Make a public link anyone can open? y/n") {
		t.Fatal("no question in the status line")
	}
	keys(m, "esc")
	if m.ask != nil || b.has("share") || m.status != "Not shared" {
		t.Fatalf("esc cancels: %q %v", m.status, b.calls)
	}
	keys(m, "S", "y")
	if !b.has("share c0") || len(*copied) != 1 || (*copied)[0] != "https://chatgpt.com/share/s-c0" {
		t.Fatalf("share: %v %q", b.calls, *copied)
	}
	if m.status != "Link copied: https://chatgpt.com/share/s-c0" || m.lastShare != "s-c0" {
		t.Fatalf("status %q last %q", m.status, m.lastShare)
	}
	// :unshare asks too; n keeps the link
	drive(m, m.execute("unshare"))
	if m.ask == nil {
		t.Fatal(":unshare must ask")
	}
	keys(m, "n")
	if b.has("unshare") || m.lastShare != "s-c0" {
		t.Fatal("n removed the link")
	}
	drive(m, m.execute("unshare"))
	keys(m, "y")
	if !b.has("unshare s-c0") || m.lastShare != "" || m.status != "Link removed" {
		t.Fatalf("unshare: %v %q", b.calls, m.status)
	}
	drive(m, m.execute("unshare"))
	if m.ask != nil || m.status != "No link was made in this window" {
		t.Fatalf("status %q", m.status)
	}
	// :share is S
	drive(m, m.execute("share"))
	if m.ask == nil {
		t.Fatal(":share must ask")
	}
	keys(m, "n")
	// other keys wait for the answer
	keys(m, "S", "j", "x")
	if m.ask == nil {
		t.Fatal("only y or n answer")
	}
	keys(m, "n")
}

func TestShareRefusals(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	keys(m, "S")
	if m.ask != nil || m.status != "There is nothing to share yet: open a conversation first" {
		t.Fatalf("start screen: %q", m.status)
	}
	keys(m, "t", "esc", "S")
	if m.ask != nil || m.status != "A temporary chat cannot be shared" {
		t.Fatalf("temporary: %q", m.status)
	}
	b.shareErr = errors.New("the link could not be made")
	keys(m, "h", "enter", "l", "S", "y")
	if !m.bad || m.status != "The link could not be made." {
		t.Fatalf("error: %q", m.status)
	}
	plain, _, _ := newTest(t, &fakeBackend{convs: sampleConvs(1)})
	keys(plain, "enter", "S")
	if plain.ask != nil || plain.status != "Sharing is not available" {
		t.Fatalf("no Sharer: %q", plain.status)
	}
	drive(plain, plain.execute("unshare"))
	if plain.status != "Sharing is not available" {
		t.Fatalf("no Sharer: %q", plain.status)
	}
}

func TestDictation(t *testing.T) {
	b := newFull(1)
	b.dictText = " two plus two "
	m, _, _ := newTest(t, b)
	keys(m, "i")
	typeText(m, "what is")
	keys(m, " ")
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyCtrlD}))
	if m.busy != pageDictating || !b.has("dictate start") {
		t.Fatalf("ctrl+d starts: %v", b.calls)
	}
	if !strings.Contains(m.View(), "● listening · ctrl+d stops") {
		t.Fatal("the status line says it listens")
	}
	keys(m, "enter")
	if b.has("send") {
		t.Fatal("sent while dictating")
	}
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyCtrlD}))
	if m.busy != pageIdle || m.ta.Value() != "what is two plus two" || m.focus != paneComposer {
		t.Fatalf("after stop: %q busy %v", m.ta.Value(), m.busy)
	}
	// d in normal mode; the text goes in at the cursor
	b.dictText = "really"
	keys(m, "esc", "d")
	if !strings.Contains(m.View(), "● listening · d stops") {
		t.Fatal("d starts dictation")
	}
	keys(m, "n")
	if b.has("new") || !strings.Contains(m.status, "dictation is on") {
		t.Fatalf("n while dictating: %q", m.status)
	}
	keys(m, "d")
	if m.focus != paneComposer || !strings.HasSuffix(m.ta.Value(), "really") || b.count("dictate stop") != 2 {
		t.Fatalf("d stops: %q focus %v", m.ta.Value(), m.focus)
	}
	// nothing heard
	b.dictText = ""
	keys(m, "esc", "d", "d")
	if m.status != "Nothing was heard" || m.focus != paneComposer {
		t.Fatalf("status %q", m.status)
	}
	// d again while the microphone starts waits
	keys(m, "esc")
	m.busy, m.dictStarting = pageDictating, true
	keys(m, "d")
	if b.count("dictate stop") != 3 || !strings.Contains(m.status, "starting") {
		t.Fatalf("stop while starting: %q", m.status)
	}
	m.busy, m.dictStarting = pageIdle, false
	// busy page
	m.busy = pageStreaming
	keys(m, "d")
	if b.count("dictate start") != 3 || !strings.Contains(m.status, "Wait for the answer") {
		t.Fatalf("d while streaming: %q", m.status)
	}
	m.busy = pageIdle
	plain, _, _ := newTest(t, &fakeBackend{})
	keys(plain, "d")
	if plain.status != "Dictation is not available" {
		t.Fatalf("no Dictator: %q", plain.status)
	}
}

func TestVoiceModeView(t *testing.T) {
	b := newFull(2)
	m, _, _ := newTest(t, b)
	keys(m, "enter", "l", "v")
	if !m.talk.on || m.busy != pageVoice || !b.has("voice start") || b.has("new") {
		t.Fatalf("v starts voice mode on the open chat: %v", b.calls)
	}
	view := m.View()
	for _, want := range []string{"Voice · Opened", "Connecting", "m mute · v or esc ends", "⣾⣿", "What you say"} {
		if !strings.Contains(view, want) {
			t.Errorf("voice view lacks %q", want)
		}
	}
	turns := []VoiceTurn{{Role: "user", Text: "what is two plus two"}}
	m.Update(voiceEventMsg{ev: VoiceEvent{State: "listening", Turns: turns}, ok: true})
	view = m.View()
	if !strings.Contains(view, "Listening") || !strings.Contains(view, "what is two plus two") || !strings.Contains(view, "●") {
		t.Fatalf("listening view:\n%s", view)
	}
	turns = append(turns, VoiceTurn{Role: "assistant", Text: "Two plus two is four."})
	m.Update(voiceEventMsg{ev: VoiceEvent{State: "listening", Turns: turns, ConversationID: "c0"}, ok: true})
	view = m.View()
	if !strings.Contains(view, "Listening") || !strings.Contains(view, "Two plus two is four.") || !strings.Contains(view, "ChatGPT") {
		t.Fatalf("answer view:\n%s", view)
	}
	// a state event without turns keeps the transcript
	m.Update(voiceEventMsg{ev: VoiceEvent{State: "listening"}, ok: true})
	if len(m.talk.turns) != 2 {
		t.Fatal("the transcript went away")
	}
	// mute and unmute
	keys(m, "m")
	if !b.has("voice mute true") || !m.talk.muted || !strings.Contains(m.View(), "Muted") {
		t.Fatalf("m mutes: %v", b.calls)
	}
	keys(m, "m")
	if !b.has("voice mute false") || m.talk.muted || !strings.Contains(m.View(), "Listening") {
		t.Fatal("m unmutes")
	}
	// the animation steps only for this session
	m.Update(voiceTickMsg{gen: m.talk.gen})
	m.Update(voiceTickMsg{gen: m.talk.gen - 1})
	if m.talk.frame != 1 {
		t.Fatalf("frame %d", m.talk.frame)
	}
	// the page stays held: other requests are refused
	m.View()
	drive(m, m.mouse(tea.MouseMsg{X: 5, Y: 3, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
	if b.count("open c1") != 0 || !strings.Contains(m.status, "Voice mode is on") {
		t.Fatalf("open during voice mode: %q", m.status)
	}
	keys(m, "x")
	if !strings.Contains(m.status, "m mutes, v or esc ends") {
		t.Fatalf("other keys: %q", m.status)
	}
	// v asks the page to end; the view closes when the page says ended
	keys(m, "v")
	if !b.has("voice end") || !m.talk.on || !strings.Contains(m.View(), "Ending") {
		t.Fatal("v ends")
	}
	drive(m, m.voiceEvent(voiceEventMsg{ev: VoiceEvent{State: "ended"}, ok: true}))
	if m.talk.on || m.busy != pageIdle || b.count("open c0") != 2 || m.thread.ID != "c0" {
		t.Fatalf("after the end: on %v busy %v %v", m.talk.on, m.busy, b.calls)
	}
	if strings.Contains(m.View(), "Voice ·") {
		t.Fatal("the chat is back")
	}
	if b.count("conversations 0 28") != 1 || m.convs[0].ID != "c0" {
		t.Fatalf("after voice the chat goes to the top without a list request: %v", b.calls)
	}
}

func TestVoiceModeStreamOfEvents(t *testing.T) {
	b := newFull(1)
	ch := make(chan VoiceEvent, 4)
	ch <- VoiceEvent{State: "connecting"}
	ch <- VoiceEvent{State: "listening", Turns: []VoiceTurn{{Role: "user", Text: "hi"}}}
	ch <- VoiceEvent{State: "listening", Turns: []VoiceTurn{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}}, ConversationID: "c-voice"}
	close(ch) // a closed channel ends it like "ended"
	b.voiceCh = ch
	m, _, _ := newTest(t, b)
	keys(m, "v")
	if !b.has("new false") || !b.has("voice start") {
		t.Fatalf("the start screen opens a normal chat first: %v", b.calls)
	}
	if m.talk.on || !b.has("open c-voice") || m.thread.ID != "c-voice" {
		t.Fatalf("the conversation is opened again: %v", b.calls)
	}
}

func TestVoiceModeNeedsANormalChat(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	keys(m, "t", "esc", "v")
	if !b.has("new true") || !b.has("new false") || !m.talk.on || m.temporary {
		t.Fatalf("temporary: %v on %v", b.calls, m.talk.on)
	}
	if m.status != "Voice mode works in normal chats; started a new chat" {
		t.Fatalf("status %q", m.status)
	}
	m2, _, _ := newTest(t, newFull(1))
	keys(m2, "v")
	if !m2.talk.on || m2.status != "Voice mode: started a new chat" {
		t.Fatalf("start screen: %q", m2.status)
	}
	// :talk is v; again it ends
	drive(m2, m2.execute("talk"))
	if !m2.talk.ending {
		t.Fatal(":talk again ends voice mode")
	}
}

func TestVoiceModeErrors(t *testing.T) {
	plain, _, _ := newTest(t, &fakeBackend{convs: sampleConvs(1)})
	keys(plain, "enter", "v")
	if plain.talk.on || plain.status != "Voice mode is not available" {
		t.Fatalf("no Voicer: %q", plain.status)
	}
	b := newFull(1)
	b.voiceErr = errors.New("the microphone cannot be used")
	m, _, _ := newTest(t, b)
	keys(m, "enter", "v")
	if m.talk.on || m.busy != pageIdle || m.status != "The microphone cannot be used." {
		t.Fatalf("start error: %q", m.status)
	}
	b.voiceErr = nil
	keys(m, "v")
	drive(m, m.voiceEvent(voiceEventMsg{ev: VoiceEvent{State: "error", Err: errors.New("the connection was lost")}, ok: true}))
	if m.talk.on || !m.bad || m.status != "Voice mode stopped: the connection was lost." {
		t.Fatalf("event error: %q", m.status)
	}
	// busy page
	m.busy = pageStreaming
	keys(m, "v")
	if m.talk.on || !strings.Contains(m.status, "Wait for the answer") {
		t.Fatalf("v while streaming: %q", m.status)
	}
}

func TestSpritesDifferPerState(t *testing.T) {
	m, _, _ := newTest(t, newFull(1))
	m.talk.on = true
	seen := map[string]string{}
	for _, st := range []struct {
		state  string
		muted  bool
		ending bool
		want   string
	}{
		{"connecting", false, false, "•"},
		{"listening", false, false, "●"},
		{"muted", true, false, "z"},
		{"listening", false, true, "•"},
	} {
		m.talk.state, m.talk.muted, m.talk.ending = st.state, st.muted, st.ending
		m.talk.frame = 1
		cv := tk.NewCanvas(40, 5)
		m.drawSprites(cv, 0, 0, 40)
		pic := cv.Plain()
		if !strings.Contains(pic, st.want) {
			t.Errorf("%s lacks %q:\n%s", st.state, st.want, pic)
		}
		seen[pic] = st.state
	}
	if len(seen) != 4 {
		t.Fatal("each state has its own look")
	}
}

func TestVoiceViewSizesNeverPanic(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	keys(m, "enter", "l", "v")
	m.Update(voiceEventMsg{ev: VoiceEvent{State: "listening", Turns: []VoiceTurn{{Role: "user", Text: "hi"}, {Role: "assistant", Text: strings.Repeat("long answer ", 80)}}}, ok: true})
	for _, s := range [][2]int{{50, 12}, {60, 14}, {89, 30}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		for f := 0; f < 40; f++ {
			m.talk.frame = f
			_ = m.View()
		}
	}
}

// TestShowLook prints the window for a look in a terminal:
// GPTTUI_SHOW=1 go test -run TestShowLook -v ./ui/
func TestShowLook(t *testing.T) {
	if os.Getenv("GPTTUI_SHOW") == "" {
		t.Skip("set GPTTUI_SHOW=1 to print the window")
	}
	b := newFull(3)
	m, _, _ := newTest(t, b)
	m.mode = tk.ColorsTrue
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 34})
	keys(m, "enter", "l")
	fmt.Println(m.View())
	keys(m, "v")
	m.Update(voiceEventMsg{ev: VoiceEvent{State: "listening", Turns: []VoiceTurn{{Role: "user", Text: "Hello. What is two plus two?"}}}, ok: true})
	fmt.Println(m.View())
	m.Update(voiceEventMsg{ev: VoiceEvent{State: "muted", Turns: []VoiceTurn{{Role: "user", Text: "Hello. What is two plus two?"}, {Role: "assistant", Text: "Two plus two is four."}}}, ok: true})
	m.talk.frame = 3
	fmt.Println(m.View())
}

func TestTallAnswerScrollsWithJK(t *testing.T) {
	b := newFull(1)
	m, _, _ := newTest(t, b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 16})
	keys(m, "enter", "l")
	var long []string
	for i := 0; i < 60; i++ {
		long = append(long, fmt.Sprintf("line %d", i))
	}
	m.thread.Messages = []Message{{Role: "user", Text: "q"}, {Role: "assistant", Text: strings.Join(long, "\n\n")}}
	m.msgSel, m.reveal, m.follow = 1, revealAny, false
	m.View()
	if m.selLast < m.scroll+m.selArea {
		t.Fatal("the answer should be taller than the screen")
	}
	top := m.scroll
	keys(m, "j", "j", "j")
	m.View()
	if m.msgSel != 1 || m.scroll != top+3 {
		t.Fatalf("j scrolls inside the answer: sel %d scroll %d (was %d)", m.msgSel, m.scroll, top)
	}
	keys(m, "k", "k", "k")
	m.View()
	if m.msgSel != 1 || m.scroll != top {
		t.Fatalf("k scrolls back: sel %d scroll %d", m.msgSel, m.scroll)
	}
	// at its start, k moves on to the previous message
	keys(m, "k")
	m.View()
	if m.msgSel != 0 {
		t.Fatalf("k at the start selects the previous message, got %d", m.msgSel)
	}
	// at its end, j would move to the next one
	keys(m, "G")
	m.View()
	if m.msgSel != 1 || m.scroll+m.selArea < m.selLast {
		t.Fatalf("G shows the end: sel %d", m.msgSel)
	}
}

// tallChat is a chat of short questions and answers taller than the screen.
func tallChat(t *testing.T) *window {
	t.Helper()
	m, _, _ := newTest(t, newFull(1))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	keys(m, "enter", "l")
	var long []string
	for i := 0; i < 30; i++ {
		long = append(long, fmt.Sprintf("line %d", i))
	}
	text := strings.Join(long, "\n\n")
	m.thread.Messages = []Message{
		{Role: "user", Text: "q1"}, {Role: "assistant", Text: text},
		{Role: "user", Text: "q2"}, {Role: "assistant", Text: text},
	}
	m.msgSel, m.follow = 3, true
	m.View()
	return m
}

// maxStep is how far one press of k or j may scroll: a line, or the two
// that cross the blank line between two messages. Anything more is a jump.
const maxStep = 2

// TestScrollKeepsThePlace walks the whole chat with k and then with j. Every
// step scrolls at most maxStep lines and never against the way it is going:
// stepping onto a message used to align it to the screen, which jumped a
// short question at once and, going up onto a long answer, threw the reader
// forward over everything they had not read.
func TestScrollKeepsThePlace(t *testing.T) {
	m := tallChat(t)
	for i := 0; i < 400; i++ {
		was := m.scroll
		keys(m, "k")
		m.View()
		if m.scroll > was {
			t.Fatalf("k scrolled down, %d to %d", was, m.scroll)
		}
		if was-m.scroll > maxStep {
			t.Fatalf("k jumped %d lines (%d to %d), sel %d", was-m.scroll, was, m.scroll, m.msgSel)
		}
	}
	if m.scroll != 0 || m.msgSel != 0 {
		t.Fatalf("k reaches the top: sel %d scroll %d", m.msgSel, m.scroll)
	}
	for i := 0; i < 400; i++ {
		was := m.scroll
		keys(m, "j")
		m.View()
		if m.scroll < was {
			t.Fatalf("j scrolled up, %d to %d", was, m.scroll)
		}
		if m.scroll-was > maxStep {
			t.Fatalf("j jumped %d lines (%d to %d), sel %d", m.scroll-was, was, m.scroll, m.msgSel)
		}
	}
	if !m.follow || m.msgSel != len(m.thread.Messages)-1 {
		t.Fatalf("j reaches the end: sel %d follow %t", m.msgSel, m.follow)
	}
}

// TestScrollingLaysNothingOutAgain: a key held down must not cost a layout
// of the whole thread per repeat, or the window falls behind the keyboard
// and carries on scrolling after the key is let go. The answers' rows are
// kept between frames, so scrolling and selecting add no work.
func TestScrollingLaysNothingOutAgain(t *testing.T) {
	m := tallChat(t)
	kept := len(m.ansMemo)
	if kept == 0 {
		t.Fatal("no rows were kept")
	}
	for i := 0; i < 60; i++ {
		keys(m, "k")
		m.View()
	}
	if len(m.ansMemo) != kept {
		t.Fatalf("scrolling laid answers out again: %d rows kept, was %d", len(m.ansMemo), kept)
	}
	// a streamed chunk replaces that one answer's rows, not every answer's
	last := len(m.thread.Messages) - 1
	m.thread.Messages[last].Text += "\n\nand one more line"
	m.View()
	if len(m.ansMemo) != kept {
		t.Fatalf("a streamed chunk changed %d kept rows, was %d", len(m.ansMemo), kept)
	}
}

// TestKeysAfterScrollingStayPut: once the reader has scrolled away from the
// selected message, j and k carry on from what is on the screen instead of
// pulling the view back to the selection.
func TestKeysAfterScrollingStayPut(t *testing.T) {
	m := tallChat(t)
	for i := 0; i < 20; i++ {
		m.page(-1)
	}
	m.View()
	if !m.offScreen() {
		t.Fatalf("the selected message should be off the screen: sel %d..%d scroll %d", m.selFirst, m.selLast, m.scroll)
	}
	top, was := m.topMsg, m.scroll
	keys(m, "k")
	m.View()
	if m.scroll != was {
		t.Fatalf("k pulled the view back, %d to %d", was, m.scroll)
	}
	if m.msgSel != top {
		t.Fatalf("k selects what is on the screen: sel %d, top of the screen %d", m.msgSel, top)
	}
	m.msgSel, m.scroll = len(m.thread.Messages)-1, 0
	m.View()
	bot, was := m.botMsg, m.scroll
	keys(m, "j")
	m.View()
	if m.scroll < was || m.scroll-was > 1 {
		t.Fatalf("j scrolls on from the screen, %d to %d", was, m.scroll)
	}
	if m.msgSel != bot {
		t.Fatalf("j selects what is on the screen: sel %d, bottom of the screen %d", m.msgSel, bot)
	}
}
