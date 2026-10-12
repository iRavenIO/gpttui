package engine

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestUserAgent(t *testing.T) {
	linux := "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"
	mac := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"
	cases := []struct{ goos, want string }{{"linux", linux}, {"darwin", mac}}
	for _, c := range cases {
		if got := userAgent(c.goos, "142.0.7444.59"); got != c.want {
			t.Errorf("%s: got %q", c.goos, got)
		}
	}
}

func TestIsAnswer(t *testing.T) {
	yes := []string{
		"https://chatgpt.com/backend-api/f/conversation",
		"https://chatgpt.com/backend-api/conversation?x=1",
	}
	no := []string{
		"https://chatgpt.com/backend-api/f/conversation/prepare",
		"https://chatgpt.com/backend-api/conversation/abc",
		"https://chatgpt.com/backend-api/conversations?offset=0",
	}
	for _, u := range yes {
		if !isAnswer("POST", u) {
			t.Errorf("should match %s", u)
		}
		if isAnswer("GET", u) {
			t.Errorf("a GET is no answer: %s", u)
		}
	}
	for _, u := range no {
		if isAnswer("POST", u) {
			t.Errorf("should not match %s", u)
		}
	}
}

func TestParseConversations(t *testing.T) {
	body := `{"total":2,"items":[
	 {"id":"a","title":"One","update_time":"2026-10-11T10:00:00.5Z","is_archived":false,"pinned_time":null},
	 {"id":"b","title":"Two","update_time":1760000000.25,"is_archived":true,"pinned_time":"2026-10-01T00:00:00Z"}]}`
	got, err := parseConversations(body)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", err, got)
	}
	if got[0].Pinned || got[0].Updated.IsZero() || !got[1].Pinned || !got[1].Archived || got[1].Updated.Unix() != 1760000000 {
		t.Fatalf("%+v", got)
	}
}

func TestParseThread(t *testing.T) {
	body := `{"title":"T","default_model_slug":"gpt-6","current_node":"n3","mapping":{
	 "n0":{"parent":"","message":null},
	 "n1":{"parent":"n0","message":{"id":"m1","create_time":1.5,"author":{"role":"system"},"content":{"content_type":"text","parts":["x"]},"metadata":{}}},
	 "n2":{"parent":"n1","message":{"id":"m2","create_time":2,"author":{"role":"user"},"content":{"content_type":"text","parts":["hi","there"]},"metadata":{}}},
	 "n3":{"parent":"n2","message":{"id":"m3","create_time":3,"author":{"role":"assistant"},"content":{"content_type":"text","parts":["hello"]},"metadata":{}}},
	 "x":{"parent":"n1","message":{"id":"m9","author":{"role":"assistant"},"content":{"content_type":"text","parts":["other branch"]},"metadata":{}}}}}`
	th, err := parseThread("id1", body)
	if err != nil || th.Title != "T" || th.Model != "gpt-6" || len(th.Messages) != 2 {
		t.Fatalf("%v %+v", err, th)
	}
	if th.Messages[0].Role != "user" || th.Messages[0].Text != "hi\nthere" || th.Messages[1].Text != "hello" {
		t.Fatalf("%+v", th.Messages)
	}
}

func TestRefusal(t *testing.T) {
	if refusal(429) == refusal(500) {
		t.Fatal("429 should have its own sentence")
	}
}

// Live test against the signed-in profile: GPTTUI_LIVE=1 go test ./engine/
func TestLive(t *testing.T) {
	if os.Getenv("GPTTUI_LIVE") != "1" {
		t.Skip("set GPTTUI_LIVE=1")
	}
	e, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	defer Shutdown()
	defer e.Close()
	ok, mail, err := e.SignedIn()
	if err != nil || !ok {
		t.Fatalf("signed in: %v %v", ok, err)
	}
	t.Logf("signed in, email present: %v", mail != "")
	convs, err := e.Conversations(0, 5)
	if err != nil || len(convs) == 0 {
		t.Fatalf("conversations: %v %d", err, len(convs))
	}
	t.Logf("conversations: %d", len(convs))
	th, err := e.Thread(convs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("opened one: %d messages", len(th.Messages))
	ms, err := e.Models()
	if err != nil || len(ms) == 0 {
		t.Fatalf("models: %v %d", err, len(ms))
	}
	t.Logf("models: %d", len(ms))
	for i := len(th.Messages) - 1; i >= 0; i-- {
		if th.Messages[i].Role == "assistant" {
			audio, err := e.Speak(th.ID, th.Messages[i].ID, "juniper")
			t.Logf("speak: %d bytes, err=%v", len(audio), err)
			break
		}
	}
	if os.Getenv("GPTTUI_LIVE_SEND") != "1" {
		return
	}
	if err := e.New(true); err != nil {
		t.Fatal(err)
	}
	ch, err := e.Send("Reply with exactly the word: pong", nil)
	if err != nil {
		t.Fatal(err)
	}
	var last Event
	n := 0
	for ev := range ch {
		last = ev
		n++
		if ev.Kind == "error" {
			t.Fatal(ev.Err)
		}
	}
	t.Logf("send: %d events, last=%s, text=%q", n, last.Kind, last.Text)
	if last.Kind != "done" || last.Text == "" {
		t.Fatalf("no answer: %+v", last)
	}
	time.Sleep(time.Second)
}

func TestWindowLock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if windowOpen() {
		t.Fatal("no mark yet")
	}
	release, err := LockWindow()
	if err != nil {
		t.Fatal(err)
	}
	if windowOpen() {
		t.Fatal("our own mark does not count")
	}
	// another live process (the test's parent) holds it
	os.WriteFile(windowLock(), []byte(strconv.Itoa(os.Getppid())), 0o600)
	if !windowOpen() {
		t.Fatal("a live window should count")
	}
	if ok, err := Login(nil); ok || err != ErrWindowOpen {
		t.Fatalf("login: %v %v", ok, err)
	}
	if _, err := LockWindow(); err == nil {
		t.Fatal("a second window should be refused")
	}
	// a stale mark (no such process) does not count
	os.WriteFile(windowLock(), []byte("999999999"), 0o600)
	if windowOpen() {
		t.Fatal("a stale mark should not count")
	}
	release() // not ours any more: left alone
	if _, err := os.Stat(windowLock()); err != nil {
		t.Fatal("release removed someone else's mark")
	}
}

// Live test of dictation, voice mode and share with a recorded voice in
// place of the microphone (nothing is recorded or played):
// GPTTUI_LIVE_VOICE=1 go test -run TestLiveVoice ./engine/
// It makes one conversation, shares and unshares it, and deletes it.
func TestLiveVoice(t *testing.T) {
	if os.Getenv("GPTTUI_LIVE_VOICE") != "1" {
		t.Skip("set GPTTUI_LIVE_VOICE=1")
	}
	if WindowOpen() {
		t.Skip("a gpttui window owns the browser")
	}
	// The fake microphone is a launch flag: start a browser of our own, and
	// a fresh one per part so the recording plays from its start.
	t.Setenv("GPTTUI_FAKE_MIC", "../testdata/mic-two-plus-two.wav")
	fresh := func() *Engine {
		Shutdown()
		e, err := Start()
		if err != nil {
			t.Fatal(err)
		}
		if err := e.New(false); err != nil {
			t.Fatal(err)
		}
		return e
	}
	defer Shutdown()

	e := fresh()
	if err := e.DictateStart(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Send("x", nil); err != ErrBusy {
		t.Fatalf("send during dictation: %v", err)
	}
	time.Sleep(22 * time.Second)
	text, err := e.DictateStop()
	t.Logf("dictation: %q %v", text, err)
	if err != nil || !strings.Contains(strings.ToLower(text), "two") && !strings.Contains(text, "2") {
		t.Fatalf("dictation: %q %v", text, err)
	}
	if left, _ := e.composerText(); left != "" {
		t.Fatalf("composer not empty: %q", left)
	}
	e.Close()

	e = fresh()
	defer e.Close()
	ch, err := e.VoiceStart()
	if err != nil {
		t.Fatal(err)
	}
	var last VoiceEvent
	var turns []VoiceTurn
	convID := ""
	muted := false
	deadline := time.After(70 * time.Second)
	ended := false
	for !ended {
		select {
		case ev, ok := <-ch:
			if !ok {
				ended = true
				break
			}
			last = ev
			if ev.ConversationID != "" {
				convID = ev.ConversationID
			}
			if ev.Turns != nil {
				turns = ev.Turns
			}
			t.Logf("voice: %s turns=%d conv=%v", ev.State, len(ev.Turns), ev.ConversationID != "")
			if !muted && len(turns) >= 2 && turns[len(turns)-1].Role == "assistant" {
				muted = true
				go func() {
					t.Logf("mute: %v", e.VoiceMute(true))
					t.Logf("unmute: %v", e.VoiceMute(false))
					t.Logf("end: %v", e.VoiceEnd())
				}()
			}
		case <-deadline:
			t.Logf("end after deadline: %v", e.VoiceEnd())
			deadline = nil
		}
	}
	for _, tr := range turns {
		t.Logf("turn %s: %q", tr.Role, tr.Text)
	}
	if convID != "" && os.Getenv("GPTTUI_LIVE_KEEP") == "1" {
		t.Logf("kept test conversation %s: delete it after", convID)
	} else if convID != "" {
		defer func() {
			if err := e.hideConversation(convID); err != nil {
				t.Errorf("delete: %v", err)
			}
			// A deleted conversation answers 404 (the list is rate limited).
			if _, err := e.Thread(convID); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
				t.Fatalf("the test conversation is still there: %v", err)
			}
			t.Log("test conversation deleted")
		}()
	}
	if last.State != "ended" || convID == "" || len(turns) < 2 || turns[0].Role != "user" || turns[1].Role != "assistant" {
		t.Fatalf("voice: last=%+v conv=%q turns=%+v", last, convID, turns)
	}

	link, shareID, err := e.Share(convID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("share: link ok=%v id ok=%v", strings.HasPrefix(link, "https://chatgpt.com/share/"), shareID != "")
	if err := e.Unshare(shareID); err != nil {
		t.Fatal(err)
	}
	_, err = e.call("request", 30*time.Second, "GET", "/backend-api/share/"+shareID, nil)
	t.Logf("share after unshare: %v", err)
	if err == nil {
		t.Error("the share link still answers")
	}
}
