package engine

import (
	"strings"
	"testing"
	"time"
)

const answerURL = "https://chatgpt.com/backend-api/f/conversation"

// chunk is one SSE piece with the assistant's answer so far.
func chunk(i int, text string) hookMsg {
	return hookMsg{K: "chunk", I: i, D: `data: {"v":{"message":{"id":"m1","author":{"role":"assistant"},"content":{"content_type":"text","parts":["` + text + `"]}},"conversation_id":"c1"}}` + "\n"}
}

func TestPump(t *testing.T) {
	cases := []struct {
		name    string
		msgs    []hookMsg
		stop    bool // close stopped after the messages
		dead    bool // close dead after the messages
		kind    string
		text    string
		title   string
		errPart string
	}{
		{
			name: "the title comes with done",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				chunk(1, "hello"),
				{K: "chunk", I: 1, D: "data: {\"type\":\"title_generation\",\"title\":\"Hello\",\"conversation_id\":\"c1\"}\n"},
				{K: "chunk", I: 1, D: "data: {\"type\":\"message_stream_complete\",\"conversation_id\":\"c1\"}\n"},
			},
			kind: "done", text: "hello", title: "Hello",
		},
		{
			name: "wrong stream first",
			msgs: []hookMsg{
				{K: "start", I: 1, U: "https://chatgpt.com/backend-api/f/conversation/prepare", M: "POST", S: 200},
				{K: "chunk", I: 1, D: "data: {\"v\":{\"message\":{\"id\":\"x\",\"author\":{\"role\":\"assistant\"},\"content\":{\"content_type\":\"text\",\"parts\":[\"wrong\"]}}}}\n"},
				{K: "end", I: 1},
				{K: "start", I: 2, U: answerURL, M: "POST", S: 200},
				chunk(2, "right"),
				{K: "chunk", I: 2, D: "data: [DONE]\n"},
			},
			kind: "done", text: "right",
		},
		{
			name: "not 200",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 429},
				{K: "chunk", I: 1, D: `{"detail":"slow down"}`},
				{K: "end", I: 1},
			},
			kind: "error", errPart: "HTTP 429",
		},
		{
			name: "end without done keeps the text",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				chunk(1, "partial"),
				{K: "end", I: 1},
			},
			kind: "done", text: "partial",
		},
		{
			name: "end without any text",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				{K: "end", I: 1},
			},
			kind: "error", errPart: "without any text",
		},
		{
			name: "abort ends with the text so far",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				chunk(1, "half an ans"),
				{K: "end", I: 1, E: "AbortError"},
			},
			kind: "done", text: "half an ans",
		},
		{
			name: "abort before any text",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				{K: "end", I: 1, E: "TypeError"},
			},
			kind: "error", errPart: "TypeError",
		},
		{
			name: "stop with no end ends after the grace",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				chunk(1, "one two"),
			},
			stop: true, kind: "done", text: "one two",
		},
		{
			name: "dead connection fails at once",
			msgs: []hookMsg{
				{K: "start", I: 1, U: answerURL, M: "POST", S: 200},
				chunk(1, "one"),
			},
			dead: true, kind: "error", errPart: "engine stopped",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := make(chan hookMsg, len(c.msgs))
			stopped, dead := make(chan struct{}), make(chan struct{})
			for _, m := range c.msgs {
				in <- m
			}
			p := pump{in: in, stopped: stopped, dead: dead, silence: 2 * time.Second, grace: 50 * time.Millisecond}
			out := make(chan Event, 64)
			finished := make(chan struct{})
			go func() { p.run(out); close(finished) }()
			// let the queued messages through before the signal
			time.Sleep(30 * time.Millisecond)
			if c.stop {
				close(stopped)
			}
			if c.dead {
				close(dead)
			}
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("the pump did not end")
			}
			close(out)
			var last Event
			for ev := range out {
				last = ev
			}
			if last.Kind != c.kind {
				t.Fatalf("last event %+v, want kind %s", last, c.kind)
			}
			if c.kind == "done" && last.Text != c.text {
				t.Fatalf("text %q, want %q", last.Text, c.text)
			}
			if last.Title != c.title {
				t.Fatalf("title %q, want %q", last.Title, c.title)
			}
			if c.errPart != "" && (last.Err == nil || !strings.Contains(last.Err.Error(), c.errPart)) {
				t.Fatalf("error %v, want %q in it", last.Err, c.errPart)
			}
		})
	}
}

func TestPumpSilence(t *testing.T) {
	silenced := false
	p := pump{in: make(chan hookMsg), stopped: make(chan struct{}), dead: make(chan struct{}),
		silence: 30 * time.Millisecond, grace: time.Second, onSilence: func() { silenced = true }}
	out := make(chan Event, 4)
	p.run(out)
	if ev := <-out; ev.Kind != "error" || !silenced {
		t.Fatalf("%+v silenced=%v", ev, silenced)
	}
}

func TestNewChatPath(t *testing.T) {
	cases := map[string]string{
		"":        "/",
		"gpt-6":   "/?model=gpt-6",
		"o3 mini": "/?model=o3+mini",
	}
	for in, want := range cases {
		if got := newChatPath(in); got != want {
			t.Errorf("%q: got %s", in, got)
		}
	}
}

func TestHookUsesTheAnswerRule(t *testing.T) {
	if !strings.Contains(hookJS, `new RegExp("`+answerPath+`")`) || strings.Contains(hookJS, "ANSWER_RE") {
		t.Fatal("hookJS must carry answerPath")
	}
	if !strings.Contains(hookJS, "finally{emit({k:'end'") {
		t.Fatal("hookJS must always report the end")
	}
}
