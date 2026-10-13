package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/gpttui/stream"
)

func note(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSendAttachesFiles(t *testing.T) {
	f := newFakePage(t)
	e := f.engine()
	p := note(t)
	if _, err := e.Send("what is in it?", []string{p}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	want := []string{"DOM.getDocument", "DOM.querySelectorAll", "DOM.getAttributes", "DOM.getAttributes", "DOM.getAttributes", "DOM.setFileInputFiles", "Input.insertText"}
	if !reflect.DeepEqual(f.cdpCalls, want) {
		t.Errorf("calls = %v", f.cdpCalls)
	}
	if !reflect.DeepEqual(f.attached, []string{p}) || f.attachedTo != 13 {
		t.Errorf("attached %v to node %d, want the any-file input 13", f.attached, f.attachedTo)
	}
	if !reflect.DeepEqual(f.inserted, []string{"what is in it?"}) {
		t.Errorf("inserted = %v", f.inserted)
	}
}

func TestSendFilesOnly(t *testing.T) {
	f := newFakePage(t)
	e := f.engine()
	if _, err := e.Send("", []string{note(t)}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.attached) != 1 || len(f.inserted) != 0 {
		t.Errorf("attached %v, inserted %v", f.attached, f.inserted)
	}
}

func TestSendRefusesBadFilesBeforeTouchingThePage(t *testing.T) {
	f := newFakePage(t)
	e := f.engine()
	dir := t.TempDir()
	for name, files := range map[string][]string{
		"missing":   {filepath.Join(dir, "nope.txt")},
		"directory": {dir},
		"one bad":   {note(t), filepath.Join(dir, "nope.txt")},
	} {
		if _, err := e.Send("hi", files); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := e.Send("", nil); err == nil {
		t.Error("nothing to send was accepted")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cdpCalls) != 0 {
		t.Errorf("the page was touched: %v", f.cdpCalls)
	}
}

func TestSendUploadFailure(t *testing.T) {
	for status, want := range map[int]string{
		429: "upload limit",
		500: "HTTP 500",
	} {
		f := newFakePage(t)
		f.uploadFail = status
		e := f.engine()
		_, err := e.Send("hi", []string{note(t)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: error %v, want %q", status, err, want)
		}
		f.mu.Lock()
		if len(f.inserted) != 0 {
			t.Errorf("status %d: text was typed after a failed upload", status)
		}
		f.mu.Unlock()
		// the page is free again
		if _, err := e.Send("again", nil); err == ErrBusy {
			t.Errorf("status %d: the page stayed locked", status)
		}
	}
}

func TestSendUploadTimeout(t *testing.T) {
	defer func(d time.Duration) { uploadWait = d }(uploadWait)
	uploadWait = 700 * time.Millisecond
	f := newFakePage(t)
	f.noUpload = true
	e := f.engine()
	_, err := e.Send("hi", []string{note(t)})
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Errorf("error = %v", err)
	}
}

func TestImageRefusesBadIDs(t *testing.T) {
	f := newFakePage(t)
	e := f.engine()
	for _, id := range []string{"", "x", "file_a/../b", "file-1?sig=2", "file_a b", "../file_a"} {
		if _, err := e.Image(id); err == nil {
			t.Errorf("%q was accepted", id)
		}
	}
}

func TestParseThreadFilesAndImages(t *testing.T) {
	body := `{"title":"T","current_node":"a2","mapping":{
	 "u":{"parent":"","message":{"id":"u1","create_time":1,"author":{"role":"user"},"content":{"content_type":"text","parts":["look"]},"metadata":{"attachments":[{"id":"file_1","mime_type":"text/plain","name":"note.txt","size":31}]}}},
	 "t":{"parent":"u","message":{"id":"t1","create_time":2,"author":{"role":"tool"},"content":{"content_type":"execution_output","text":"<<ImageDisplayed>>"},"metadata":{"aggregate_result":{"messages":[{"message_type":"image","image_url":"sediment://file_chart","width":790,"height":489},{"message_type":"image","image_url":"sediment://file_chart","width":790,"height":489}]}}}},
	 "c":{"parent":"t","message":{"id":"c1","create_time":3,"author":{"role":"assistant"},"content":{"content_type":"code","text":"plt.show()"},"metadata":{}}},
	 "a":{"parent":"c","message":{"id":"a1","create_time":4,"author":{"role":"assistant"},"content":{"content_type":"text","parts":["Here it is."]},"metadata":{}}},
	 "u2":{"parent":"a","message":{"id":"u2","create_time":5,"author":{"role":"user"},"content":{"content_type":"multimodal_text","parts":[{"content_type":"image_asset_pointer","asset_pointer":"file-service://file-up1","width":10,"height":20}]},"metadata":{}}},
	 "t2":{"parent":"u2","message":{"id":"t2","create_time":6,"author":{"role":"tool"},"content":{"content_type":"execution_output","text":""},"metadata":{"aggregate_result":{"messages":[{"message_type":"image","image_url":"sediment://file_last","width":5,"height":6}]}}}},
	 "a2":{"parent":"t2","message":null}}}`
	th, err := parseThread("id", body)
	if err != nil {
		t.Fatal(err)
	}
	want := []Message{
		{ID: "u1", Role: "user", Text: "look", Attachments: []Attachment{{Name: "note.txt", Mime: "text/plain", Size: 31}}},
		{ID: "a1", Role: "assistant", Text: "Here it is.", Images: []Image{{FileID: "file_chart", W: 790, H: 489}}},
		{ID: "u2", Role: "user", Images: []Image{{FileID: "file-up1", W: 10, H: 20}}},
		{ID: "t2", Role: "assistant", Images: []Image{{FileID: "file_last", W: 5, H: 6}}},
	}
	if len(th.Messages) != len(want) {
		t.Fatalf("messages = %+v", th.Messages)
	}
	for i, w := range want {
		g := th.Messages[i]
		g.Created = w.Created
		if !reflect.DeepEqual(g, w) {
			t.Errorf("message %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestPumpPassesImages(t *testing.T) {
	data, err := os.ReadFile("../testdata/stream-chart.txt")
	if err != nil {
		t.Fatal(err)
	}
	in := make(chan hookMsg, 4)
	in <- hookMsg{K: "start", I: 1, U: answerURL, M: "POST", S: 200}
	in <- hookMsg{K: "chunk", I: 1, D: string(data)}
	p := pump{in: in, stopped: make(chan struct{}), dead: make(chan struct{}), silence: 2 * time.Second, grace: 50 * time.Millisecond}
	out := make(chan Event, 64)
	p.run(out)
	close(out)
	var last Event
	var sawImage bool
	for ev := range out {
		last = ev
		sawImage = sawImage || len(ev.Images) > 0
	}
	want := []stream.Image{{FileID: "file_000000009a1c8210bf4d4453df8b8d62", W: 790, H: 489}}
	if last.Kind != "done" || !reflect.DeepEqual(last.Images, want) || !sawImage {
		t.Errorf("last = %+v", last)
	}
}

func TestParseThreadToolMessageParts(t *testing.T) {
	body := `{"title":"T","current_node":"a","mapping":{
	 "u":{"parent":"","message":{"id":"u1","create_time":1,"author":{"role":"user"},"content":{"content_type":"text","parts":["draw"]},"metadata":{}}},
	 "t":{"parent":"u","message":{"id":"t1","create_time":2,"author":{"role":"tool"},"content":{"content_type":"multimodal_text","parts":[{"content_type":"image_asset_pointer","asset_pointer":"sediment://file_gen","width":1024,"height":1024}]},"metadata":{}}},
	 "a":{"parent":"t","message":{"id":"a1","create_time":3,"author":{"role":"assistant"},"content":{"content_type":"text","parts":["Done."]},"metadata":{}}}}}`
	th, err := parseThread("id", body)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Messages) != 2 {
		t.Fatalf("messages = %+v", th.Messages)
	}
	if got := th.Messages[1].Images; !reflect.DeepEqual(got, []Image{{FileID: "file_gen", W: 1024, H: 1024}}) {
		t.Errorf("images = %+v", got)
	}
}

func TestSendStoppedDuringUpload(t *testing.T) {
	defer func(d time.Duration) { uploadWait = d }(uploadWait)
	uploadWait = 20 * time.Second
	f := newFakePage(t)
	f.noUpload = true
	e := f.engine()
	res := make(chan error, 1)
	go func() {
		_, err := e.Send("hi", []string{note(t)})
		res <- err
	}()
	time.Sleep(600 * time.Millisecond)
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-res:
		if err != ErrStopped {
			t.Errorf("error = %v, want ErrStopped", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not end after Stop")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.inserted) != 0 {
		t.Errorf("text was typed after Stop: %v", f.inserted)
	}
	if f.tiles != 0 || f.composer != "" {
		t.Errorf("composer not cleared: tiles %d, text %q", f.tiles, f.composer)
	}
	if _, err := e.Send("again", nil); err == ErrBusy {
		t.Error("the page stayed locked")
	}
}

func TestFailedSubmitClearsComposer(t *testing.T) {
	f := newFakePage(t)
	f.uploadFail = 500
	e := f.engine()
	if _, err := e.Send("hi", []string{note(t)}); err == nil {
		t.Fatal("no error")
	}
	f.mu.Lock()
	if f.tiles != 0 || f.removed != 1 {
		t.Errorf("tiles %d, removed %d", f.tiles, f.removed)
	}
	f.mu.Unlock()
}

func TestSendClearsLeftoversBeforeAttaching(t *testing.T) {
	f := newFakePage(t)
	f.tiles = 2
	f.composer = "old text"
	e := f.engine()
	if _, err := e.Send("new", []string{note(t)}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removed != 2 || f.tiles != 1 || f.composer != "" {
		t.Errorf("removed %d, tiles %d, text %q", f.removed, f.tiles, f.composer)
	}
}

func TestUploadReadyWithoutUploadRequest(t *testing.T) {
	defer func(d time.Duration) { uploadQuiet = d }(uploadQuiet)
	uploadQuiet = 400 * time.Millisecond
	f := newFakePage(t)
	f.skipUpload = true
	e := f.engine()
	if _, err := e.Send("hi", []string{note(t)}); err != nil {
		t.Fatalf("a file type with no upload request never became ready: %v", err)
	}
}

// Text that lands in another editor of the page (an answer's writing
// block) must fail at once, not wait for a Send button that never comes.
func TestSendRefusesTextOutsideComposer(t *testing.T) {
	f := newFakePage(t)
	e := f.engine()
	f.mu.Lock()
	f.focusElse = true
	f.mu.Unlock()
	_, err := e.Send("hello", nil)
	if err == nil || !strings.Contains(err.Error(), "did not reach the ChatGPT message box") {
		t.Fatalf("err = %v", err)
	}
}
