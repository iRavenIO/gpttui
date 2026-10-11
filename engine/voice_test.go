package engine

import (
	"encoding/json"
	"strings"
	"testing"
)

// Snapshots as voiceJS sent them live (2026-10-11), from a test recording.
const (
	unitUser      = `{"l":"You said:","r":"","t":"You said:\nHello. What is 2 plus 2? Please answer in one short sentence."}`
	unitUserHalf  = `{"l":"You said:","r":"","t":"You said:\nHello. What"}`
	unitAssistant = `{"l":"ChatGPT said:","r":"assistant","t":"ChatGPT said:"}`
	unitSpoken    = `{"l":"ChatGPT said:","r":"assistant","t":"ChatGPT said:\nFour."}`
)

func units(t *testing.T, raw ...string) []voiceUnit {
	var out []voiceUnit
	if err := json.Unmarshal([]byte("["+strings.Join(raw, ",")+"]"), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseVoiceTurns(t *testing.T) {
	got := parseVoiceTurns(units(t, unitUser, unitAssistant, `{"l":"Something else:","r":"","t":"x"}`))
	want := []VoiceTurn{{"user", "Hello. What is 2 plus 2? Please answer in one short sentence."}, {"assistant", ""}}
	if !sameTurns(got, want) {
		t.Fatalf("%+v", got)
	}
	if got := parseVoiceTurns(units(t, unitUserHalf, unitSpoken)); !sameTurns(got, []VoiceTurn{{"user", "Hello. What"}, {"assistant", "Four."}}) {
		t.Fatalf("%+v", got)
	}
	// the role attribute wins over the label
	if got := parseVoiceTurns(units(t, `{"l":"ChatGPT said:","r":"user","t":"ChatGPT said: hi"}`)); got[0].Role != "user" || got[0].Text != "hi" {
		t.Fatalf("%+v", got)
	}
}

func TestMergeTurns(t *testing.T) {
	page := []VoiceTurn{{"user", "Hello. What is 2 plus 2?"}, {"assistant", ""}, {"user", "And three"}}
	saved := []VoiceTurn{{"user", "Hello, what is 2 plus 2"}, {"assistant", "4."}}
	got := mergeTurns(page, saved)
	want := []VoiceTurn{{"user", "Hello. What is 2 plus 2?"}, {"assistant", "4."}, {"user", "And three"}}
	if !sameTurns(got, want) {
		t.Fatalf("%+v", got)
	}
	if !needSaved(page, nil) || needSaved(page, saved) {
		t.Fatal("needSaved")
	}
	// an empty turn nothing fills is left out
	if got := mergeTurns([]VoiceTurn{{"user", "hi"}, {"assistant", ""}}, nil); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	// saved turns the page does not show yet come after
	if got := mergeTurns(nil, saved); !sameTurns(got, saved) {
		t.Fatalf("%+v", got)
	}
}

func TestVoiceState(t *testing.T) {
	cases := []struct {
		buttons []string
		want    string
	}{
		{nil, "connecting"},
		{[]string{labelMicOn}, "connecting"}, // the page shows it while connecting
		{[]string{labelMicOff, labelEndVoice}, "listening"},
		{[]string{labelMicOn, labelEndVoice}, "muted"},
	}
	for _, c := range cases {
		if got := voiceState(c.buttons); got != c.want {
			t.Errorf("%v: %s, want %s", c.buttons, got, c.want)
		}
	}
	if !voiceOver(map[string]bool{labelStartVoice: true}) {
		t.Error("Start Voice alone is over")
	}
	if !voiceOver(map[string]bool{labelDictate: true}) {
		t.Error("the composer back with text (Dictate, no Start Voice) is over")
	}
	for _, b := range []map[string]bool{
		{},
		{labelStartVoice: true, labelEndVoice: true},
		{labelStartVoice: true, labelMicOn: true},
		{labelStartVoice: true, labelMicOff: true},
		{labelDictate: true, labelMicOn: true},
	} {
		if voiceOver(b) {
			t.Errorf("%v is not over", b)
		}
	}
}

func TestConversationFromPath(t *testing.T) {
	cases := map[string]string{
		"/c/6acbd438-10ec-83ed-b739-05758500b5fb":                 "6acbd438-10ec-83ed-b739-05758500b5fb",
		"/c/local-chatgpt%3Ae92fb9f0-8cd0-4a25-b34d-c0b1aafaf8e8": "",
		"/":   "",
		"/c/": "",
		"/g/g-x/c/6acbd438-10ec-83ed-b739-05758500b5fb": "",
	}
	for in, want := range cases {
		if got := conversationFromPath(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestShareRequest(t *testing.T) {
	var got map[string]any
	if err := json.Unmarshal([]byte(shareRequest("c1", "n9")), &got); err != nil {
		t.Fatal(err)
	}
	if got["conversation_id"] != "c1" || got["current_node_id"] != "n9" || got["is_anonymous"] != true || len(got) != 3 {
		t.Fatalf("%v", got)
	}
	link, id, err := parseShare(`{"share_id":"s1","share_url":"https://chatgpt.com/share/s1","title":"T","is_public":true}`)
	if err != nil || link != "https://chatgpt.com/share/s1" || id != "s1" {
		t.Fatal(link, id, err)
	}
	if link, _, _ := parseShare(`{"share_id":"s2"}`); link != "https://chatgpt.com/share/s2" {
		t.Fatal(link)
	}
	if _, _, err := parseShare(`{}`); err == nil {
		t.Fatal("no share id must be an error")
	}
	if n, err := currentNode(`{"current_node":"n9","mapping":{}}`); n != "n9" || err != nil {
		t.Fatal(n, err)
	}
	if _, err := currentNode(`{"mapping":{}}`); err == nil {
		t.Fatal("no current node must be an error")
	}
}

func TestVoiceThread(t *testing.T) {
	body := `{"title":"Simple addition","current_node":"a","mapping":{
	 "u":{"parent":"","message":{"id":"u","author":{"role":"user"},"content":{"content_type":"multimodal_text","parts":[{"content_type":"audio_transcription","text":"Hello. What is 2 plus 2?","direction":"in"},{"content_type":"audio_asset_pointer","asset_pointer":"x"}]},"metadata":{"voice_mode_message":true}}},
	 "a":{"parent":"u","message":{"id":"a","author":{"role":"assistant"},"content":{"content_type":"multimodal_text","parts":[{"content_type":"audio_transcription","text":" 4.","direction":"out"}]},"metadata":{}}}}}`
	th, err := parseThread("c", body)
	if err != nil || len(th.Messages) != 2 || th.Messages[0].Text != "Hello. What is 2 plus 2?" || th.Messages[1].Text != "4." {
		t.Fatalf("%v %+v", err, th.Messages)
	}
	if got := threadTurns(th, 1); !sameTurns(got, []VoiceTurn{{"assistant", "4."}}) {
		t.Fatalf("%+v", got)
	}
}

func TestVoiceWatcherLabels(t *testing.T) {
	for _, l := range []string{labelStartVoice, labelEndVoice, labelMicOn, labelMicOff} {
		if !strings.Contains(voiceJS, `"`+l+`"`) {
			t.Fatalf("voiceJS misses %q", l)
		}
	}
	if strings.Contains(voiceJS, "VOICE_LABELS") || !strings.Contains(voiceJS, "k:'voice'") {
		t.Fatal("voiceJS is not filled in")
	}
}

func TestVoiceRouting(t *testing.T) {
	e := &Engine{}
	st := newSendState()
	s := &voiceSession{in: make(chan voiceMsg, 4)}
	e.cur, e.voice = st, s
	call := func(payload string) {
		p, _ := json.Marshal(map[string]string{"name": "__gptEmit", "payload": payload})
		e.onEvent("Runtime.bindingCalled", p)
	}
	call(`{"k":"voice","p":"/","b":["End Voice"],"u":[` + unitUser + `]}`)
	call(`{"k":"chunk","i":1,"d":"data: x"}`)
	if len(s.in) != 1 || len(st.in) != 1 {
		t.Fatalf("voice %d, answer %d", len(s.in), len(st.in))
	}
	if v := <-s.in; len(v.U) != 1 || v.B[0] != labelEndVoice {
		t.Fatalf("%+v", v)
	}
	if m := <-st.in; m.K != "chunk" {
		t.Fatalf("%+v", m)
	}
}
