package engine

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakePage is a ChatGPT page behind a CDP websocket: it answers the
// expressions the engine evaluates, keeps the composer buttons, and sends
// voice snapshots like voiceJS while the watcher is in. Nothing real runs.
type fakePage struct {
	t    *testing.T
	srv  *httptest.Server
	stop chan struct{}

	mu       sync.Mutex
	conns    []*websocket.Conn
	writeMu  sync.Mutex
	buttons  map[string]bool
	disabled map[string]bool
	path     string
	composer string
	watching bool
	clicks   []string
	navs     []string
	routes   []string
	// how the page behaves
	connectAfter time.Duration // Start Voice -> End Voice; 0 never connects
	endStuck     bool          // End Voice does nothing
	cancelStuck  bool          // Cancel dictation does nothing
	hangClick    string        // this click is done but never answered
	delayFetch   time.Duration // the conversation fetch takes this long
	delayClear   time.Duration // clearing the composer takes this long
	// attaching files
	cdpCalls   []string // DOM and Input methods, in order
	attached   []string // paths given to DOM.setFileInputFiles
	attachedTo int      // the node they went to
	uploadFail int      // the HTTP status an upload fails with
	noUpload   bool     // the upload never finishes
	skipUpload bool     // the page makes no upload request at all
	tiles      int      // file tiles on the composer
	removed    int      // tiles taken off
	inserted   []string // text given to Input.insertText
	focusElse  bool     // the page's focus is in another editor (a writing block)
}

func newFakePage(t *testing.T) *fakePage {
	f := &fakePage{
		t:        t,
		buttons:  map[string]bool{labelStartVoice: true, labelDictate: true, labelTempOn: true},
		disabled: map[string]bool{},
		stop:     make(chan struct{}),
		path:     "/c/6acbd438-10ec-83ed-b739-05758500b5fb",
	}
	up := websocket.Upgrader{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns = append(f.conns, ws)
		f.mu.Unlock()
		go f.serve(ws)
	}))
	go f.snapshots()
	t.Cleanup(func() {
		close(f.stop)
		f.dropAll()
		f.srv.Close()
	})
	return f
}

func (f *fakePage) url() string { return "ws" + strings.TrimPrefix(f.srv.URL, "http") }

// engine is an Engine attached to the fake page.
func (f *fakePage) engine() *Engine {
	c, err := dial(f.url())
	if err != nil {
		f.t.Fatal(err)
	}
	e := &Engine{c: c}
	c.setOnEvent(e.onEvent)
	f.t.Cleanup(c.close)
	return e
}

// dropAll closes every connection, as a crashed page would.
func (f *fakePage) dropAll() {
	f.mu.Lock()
	cs := f.conns
	f.conns = nil
	f.mu.Unlock()
	for _, c := range cs {
		c.Close()
	}
}

func (f *fakePage) send(ws *websocket.Conn, v any) {
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	ws.WriteJSON(v)
}

func (f *fakePage) serve(ws *websocket.Conn) {
	for {
		var m struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if ws.ReadJSON(&m) != nil {
			return
		}
		switch m.Method {
		case "Runtime.evaluate":
			var p struct{ Expression string }
			json.Unmarshal(m.Params, &p)
			go func(id int64, expr string) {
				v, answer := f.eval(expr)
				if answer {
					f.send(ws, map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"value": v}}})
				}
			}(m.ID, p.Expression)
		case "Page.navigate":
			var p struct{ URL string }
			json.Unmarshal(m.Params, &p)
			f.mu.Lock()
			// a new document: no voice session, no recording, no watcher
			f.navs = append(f.navs, p.URL)
			f.buttons = map[string]bool{labelStartVoice: true, labelDictate: true}
			f.composer, f.watching = "", false
			f.path = strings.TrimPrefix(p.URL, "https://chatgpt.com")
			f.mu.Unlock()
			f.send(ws, map[string]any{"id": m.ID, "result": map[string]any{"loaderId": "L"}})
		case "DOM.getDocument", "DOM.querySelectorAll", "DOM.getAttributes", "DOM.setFileInputFiles", "Input.insertText":
			f.send(ws, map[string]any{"id": m.ID, "result": f.dom(m.Method, m.Params)})
		default:
			f.send(ws, map[string]any{"id": m.ID, "result": map[string]any{}})
		}
	}
}

// dom answers the CDP calls that attach files. Three file inputs take
// images (accept set), node 13 takes any file.
func (f *fakePage) dom(method string, params json.RawMessage) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cdpCalls = append(f.cdpCalls, method)
	switch method {
	case "DOM.getDocument":
		return map[string]any{"root": map[string]any{"nodeId": 1}}
	case "DOM.querySelectorAll":
		return map[string]any{"nodeIds": []int{11, 12, 13}}
	case "DOM.getAttributes":
		var p struct{ NodeID int }
		json.Unmarshal(params, &p)
		attrs := []string{"type", "file", "accept", "image/*"}
		if p.NodeID == 13 {
			attrs = []string{"type", "file", "accept", "", "multiple", ""}
		}
		return map[string]any{"attributes": attrs}
	case "DOM.setFileInputFiles":
		var p struct {
			Files  []string
			NodeID int
		}
		json.Unmarshal(params, &p)
		f.attached, f.attachedTo = p.Files, p.NodeID
		f.tiles += len(p.Files)
	case "Input.insertText":
		var p struct{ Text string }
		json.Unmarshal(params, &p)
		f.inserted = append(f.inserted, p.Text)
		if !f.focusElse {
			f.composer += p.Text
		}
	}
	return map[string]any{}
}

// uploadState is what uploadStateJS would report: the files shown, and the
// upload finished, failed or still running.
func (f *fakePage) uploadState() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.attached)
	s := map[string]any{"started": n, "done": n, "fail": f.uploadFail, "names": n > 0, "send": true}
	if f.noUpload {
		s["done"] = 0
	}
	if f.skipUpload {
		s["started"], s["done"] = 0, 0
	}
	return jsonString(s)
}

var allLabels = []string{labelTempOn, labelTempOff, labelDictate, labelStopDictation, labelCancelDictation, labelStartVoice, labelEndVoice, labelMicOff, labelMicOn}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// eval answers one expression; false leaves it unanswered.
func (f *fakePage) eval(expr string) (any, bool) {
	switch {
	case strings.HasPrefix(expr, bridgeJS):
		f.mu.Lock()
		d := f.delayFetch
		f.mu.Unlock()
		time.Sleep(d)
		return `{"title":"Test","current_node":"n","mapping":{}}`, true
	case expr == pageJS:
		f.mu.Lock()
		defer f.mu.Unlock()
		return jsonString(map[string]any{"p": f.path, "h": "https://chatgpt.com" + f.path, "temp": false}), true
	case expr == readyJS:
		return jsonString(map[string]any{"rs": "complete", "host": "chatgpt.com", "composer": true}), true
	case expr == voiceUnitsJS:
		return 0, true
	case expr == uploadHookJS || expr == uploadResetJS:
		return true, true
	case strings.HasPrefix(expr, "(()=>{const g=window.__gu||"):
		return f.uploadState(), true
	case expr == focusJS:
		return true, true
	case expr == clickSendJS:
		f.mu.Lock()
		f.composer = "" // the message went out
		f.mu.Unlock()
		return true, true
	case expr == clearComposerJS:
		f.mu.Lock()
		d := f.delayClear
		f.mu.Unlock()
		time.Sleep(d)
		f.mu.Lock()
		f.composer = ""
		f.mu.Unlock()
		return true, true
	case expr == composerStateJS:
		f.mu.Lock()
		defer f.mu.Unlock()
		return jsonString(map[string]any{"tiles": f.tiles, "text": len(f.composer)}), true
	case expr == removeFilesJS:
		f.mu.Lock()
		defer f.mu.Unlock()
		n := f.tiles
		f.tiles = 0
		f.removed += n
		return n, true
	case expr == composerTextJS:
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.composer, true
	case expr == voiceJS:
		f.mu.Lock()
		f.watching = true
		f.mu.Unlock()
		return true, true
	case expr == voiceOffJS:
		f.mu.Lock()
		f.watching = false
		f.mu.Unlock()
		return true, true
	case strings.HasPrefix(expr, `(()=>{const want="`):
		q := strings.TrimPrefix(expr, `(()=>{const want=`)
		want, err := strconv.Unquote(q[:strings.Index(q, ";if(")])
		if err != nil {
			return "", true
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.routes = append(f.routes, want)
		f.path, _, _ = strings.Cut(want, "?")
		return "pushed", true
	case expr == newChatJS:
		f.mu.Lock()
		defer f.mu.Unlock()
		// the app's New chat: a normal new chat
		f.clicks = append(f.clicks, "New chat")
		f.path = "/"
		f.buttons[labelTempOn], f.buttons[labelTempOff] = true, false
		return "ok", true
	case strings.HasPrefix(expr, "(()=>{const want=new Set("):
		q := strings.TrimPrefix(expr, "(()=>{const want=new Set(")
		var want []string
		json.Unmarshal([]byte(q[:strings.Index(q, ")")]), &want)
		return jsonString(f.present(want)), true
	}
	for _, l := range allLabels {
		if expr == clickJS(l) {
			r := f.click(l)
			f.mu.Lock()
			hang := f.hangClick == l
			f.mu.Unlock()
			return r, !hang
		}
	}
	return nil, true
}

func (f *fakePage) present(want []string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, l := range want {
		if f.buttons[l] {
			out = append(out, l)
		}
	}
	return out
}

func (f *fakePage) set(on []string, off ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range off {
		delete(f.buttons, l)
	}
	for _, l := range on {
		f.buttons[l] = true
	}
}

func (f *fakePage) click(l string) string {
	f.mu.Lock()
	if !f.buttons[l] {
		f.mu.Unlock()
		return "none"
	}
	if f.disabled[l] {
		f.mu.Unlock()
		return "disabled"
	}
	f.clicks = append(f.clicks, l)
	after, endStuck, cancelStuck := f.connectAfter, f.endStuck, f.cancelStuck
	f.mu.Unlock()
	switch l {
	case labelStartVoice:
		f.set([]string{labelMicOn}, labelStartVoice)
		if after > 0 {
			time.AfterFunc(after, func() {
				f.mu.Lock()
				live := f.buttons[labelMicOn] && !f.buttons[labelStartVoice]
				f.mu.Unlock()
				if live {
					f.set([]string{labelEndVoice, labelMicOff}, labelMicOn)
				}
			})
		}
	case labelEndVoice:
		if !endStuck {
			f.set([]string{labelStartVoice}, labelEndVoice, labelMicOff, labelMicOn)
		}
	case labelTempOn:
		f.set([]string{labelTempOff}, labelTempOn)
	case labelTempOff:
		f.set([]string{labelTempOn}, labelTempOff)
	case labelDictate:
		f.set([]string{labelStopDictation, labelCancelDictation}, labelDictate)
	case labelStopDictation:
		f.set([]string{labelDictate}, labelStopDictation, labelCancelDictation)
		f.mu.Lock()
		f.composer = "two plus two"
		f.mu.Unlock()
	case labelCancelDictation:
		if !cancelStuck {
			f.set([]string{labelDictate}, labelStopDictation, labelCancelDictation)
		}
	}
	return "ok"
}

// snapshots sends what voiceJS would: the voice buttons, every 40 ms while
// the watcher is in.
func (f *fakePage) snapshots() {
	for {
		select {
		case <-f.stop:
			return
		case <-time.After(40 * time.Millisecond):
		}
		f.mu.Lock()
		watching, conns, path := f.watching, append([]*websocket.Conn{}, f.conns...), f.path
		f.mu.Unlock()
		if !watching {
			continue
		}
		payload := jsonString(map[string]any{"k": "voice", "p": path, "b": f.present(voiceButtons), "u": []any{}})
		for _, c := range conns {
			f.send(c, map[string]any{"method": "Runtime.bindingCalled", "params": map[string]any{"name": "__gptEmit", "payload": payload}})
		}
	}
}

func (f *fakePage) did(what string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.clicks {
		if c == what {
			n++
		}
	}
	return n
}

func (f *fakePage) navigations() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.navs)
}

// voiceGone says the page holds no voice session.
func (f *fakePage) voiceGone() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.buttons[labelStartVoice] && !f.buttons[labelEndVoice] && !f.buttons[labelMicOn] && !f.buttons[labelMicOff]
}

// shutCount counts the browser closes a test caused; one not allowed is
// an error.
type shutCount struct {
	n       atomic.Int32
	allowed atomic.Bool
}

func (s *shutCount) allow()     { s.allowed.Store(true) }
func (s *shutCount) count() int { return int(s.n.Load()) }

// fast shortens the session's waits for a test.
func fast(t *testing.T) *shutCount {
	old := []time.Duration{voiceConnect, voiceQuiet, voiceFetchEvery, voiceSaved, voiceEndWait, endConfirm, buttonPoll, pageWait}
	voiceConnect, voiceQuiet, voiceFetchEvery, voiceSaved = 800*time.Millisecond, 2*time.Second, 50*time.Millisecond, 300*time.Millisecond
	voiceEndWait, endConfirm, buttonPoll, pageWait = time.Second, 150*time.Millisecond, 20*time.Millisecond, 400*time.Millisecond
	oldShut := shutBrowser
	sc := &shutCount{}
	shutBrowser = func() {
		sc.n.Add(1)
		if !sc.allowed.Load() {
			t.Error("the browser would have been closed")
		}
	}
	t.Cleanup(func() {
		shutBrowser = oldShut
		voiceConnect, voiceQuiet, voiceFetchEvery, voiceSaved = old[0], old[1], old[2], old[3]
		voiceEndWait, endConfirm, buttonPoll, pageWait = old[4], old[5], old[6], old[7]
	})
	return sc
}

// drain reads the session to its end. The page must be free when the last
// event arrives, before the channel closes.
func drain(t *testing.T, e *Engine, ch <-chan VoiceEvent) VoiceEvent {
	t.Helper()
	var last VoiceEvent
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return last
			}
			last = ev
			if ev.State == "ended" || ev.State == "error" {
				if !e.page.TryLock() {
					t.Fatal("the page is still held when the last event arrives")
				}
				e.page.Unlock()
			}
		case <-timeout:
			t.Fatal("the voice session did not end")
		}
	}
}

func TestVoiceConnectTimeoutTearsDown(t *testing.T) {
	sc := fast(t)
	sc.allow()
	f := newFakePage(t)
	f.endStuck = true // and End Voice never even shows
	e := f.engine()
	ch, err := e.VoiceStart()
	if err != nil {
		t.Fatal(err)
	}
	last := drain(t, e, ch)
	if last.State != "error" || last.Err == nil || !strings.Contains(last.Err.Error(), "did not start") {
		t.Fatalf("last %+v", last)
	}
	// never a reload: the page did not end it, so the browser is closed
	if f.navigations() != 0 || sc.count() != 1 {
		t.Fatalf("navs %d shuts %d", f.navigations(), sc.count())
	}
}

func TestVoiceEndBeforeStartClicks(t *testing.T) {
	fast(t)
	f := newFakePage(t)
	f.delayFetch = 300 * time.Millisecond
	e := f.engine()
	type res struct {
		ch  <-chan VoiceEvent
		err error
	}
	started := make(chan res, 1)
	go func() {
		ch, err := e.VoiceStart()
		started <- res{ch, err}
	}()
	time.Sleep(100 * time.Millisecond) // the session is published, the fetch runs
	if err := e.VoiceEnd(); err != nil {
		t.Fatal(err)
	}
	r := <-started
	if !errors.Is(r.err, ErrVoiceCancelled) || r.ch != nil {
		t.Fatalf("start: %v", r.err)
	}
	if f.did(labelStartVoice) != 0 || !f.voiceGone() {
		t.Fatal("Start Voice was clicked after the end")
	}
	if !e.page.TryLock() {
		t.Fatal("the page is still held")
	}
	e.page.Unlock()
	if err := e.VoiceEnd(); err != nil {
		t.Fatalf("nothing to end is no error: %v", err)
	}
}

func TestVoiceEndWhileConnecting(t *testing.T) {
	fast(t)
	f := newFakePage(t)
	f.connectAfter = 300 * time.Millisecond
	e := f.engine()
	ch, err := e.VoiceStart()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.VoiceEnd(); err != nil {
		t.Fatal(err)
	}
	last := drain(t, e, ch)
	if last.State != "ended" {
		t.Fatalf("last %+v", last)
	}
	// End Voice was clicked once it showed; the page was not reloaded.
	if !f.voiceGone() || f.did(labelEndVoice) != 1 || f.navigations() != 0 {
		t.Fatalf("gone %v end clicks %d navs %d", f.voiceGone(), f.did(labelEndVoice), f.navigations())
	}
}

func TestVoiceEndStuckClosesTheBrowser(t *testing.T) {
	sc := fast(t)
	sc.allow()
	f := newFakePage(t)
	f.connectAfter = 50 * time.Millisecond
	f.endStuck = true
	e := f.engine()
	ch, err := e.VoiceStart()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := e.VoiceEnd(); err != nil {
		t.Fatal(err)
	}
	if last := drain(t, e, ch); last.State != "ended" {
		t.Fatalf("last %+v", last)
	}
	// End Voice, then the microphone off and End Voice again; never a reload
	if f.did(labelEndVoice) == 0 || f.did(labelMicOff) != 1 || f.navigations() != 0 || sc.count() != 1 {
		t.Fatalf("end clicks %d mic off %d navs %d shuts %d", f.did(labelEndVoice), f.did(labelMicOff), f.navigations(), sc.count())
	}
}

func TestVoiceStartClickTimeout(t *testing.T) {
	fast(t)
	f := newFakePage(t)
	f.connectAfter = 50 * time.Millisecond
	f.hangClick = labelStartVoice // clicked, but the eval never answers
	e := f.engine()
	if _, err := e.VoiceStart(); !errors.Is(err, errTimeout) {
		t.Fatalf("start: %v", err)
	}
	if !f.voiceGone() {
		t.Fatal("the session the click started is still on")
	}
	if !e.page.TryLock() {
		t.Fatal("the page is still held")
	}
	e.page.Unlock()
}

func TestVoiceEndConfirmation(t *testing.T) {
	fast(t)
	endConfirm = 300 * time.Millisecond
	f := newFakePage(t)
	f.connectAfter = 50 * time.Millisecond
	e := f.engine()
	ch, err := e.VoiceStart()
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan VoiceEvent, 64)
	go func() {
		for ev := range ch {
			got <- ev
		}
		close(got)
	}()
	waitState := func(want string) {
		t.Helper()
		for deadline := time.After(3 * time.Second); ; {
			select {
			case ev, ok := <-got:
				if !ok {
					t.Fatalf("closed waiting for %s", want)
				}
				if ev.State == "ended" || ev.State == "error" {
					t.Fatalf("%s while waiting for %s", ev.State, want)
				}
				if ev.State == want {
					return
				}
			case <-deadline:
				t.Fatalf("no %s", want)
			}
		}
	}
	waitState("listening")
	// End Voice drops out for a moment: not an end
	f.set(nil, labelEndVoice)
	time.Sleep(100 * time.Millisecond)
	f.set([]string{labelEndVoice})
	time.Sleep(500 * time.Millisecond)
	select {
	case ev := <-got:
		if ev.State == "ended" || ev.State == "error" {
			t.Fatalf("a flicker ended the session: %+v", ev)
		}
	default:
	}
	// The page ends it for good (no Start Voice: the composer has text).
	f.set(nil, labelEndVoice, labelMicOff)
	var last VoiceEvent
	for ev := range got {
		last = ev
	}
	if last.State != "ended" || f.did(labelEndVoice) != 0 {
		t.Fatalf("last %+v end clicks %d", last, f.did(labelEndVoice))
	}
}

func TestVoiceLostPageTearsDown(t *testing.T) {
	fast(t)
	f := newFakePage(t)
	f.connectAfter = 50 * time.Millisecond
	e := f.engine()
	ch, err := e.VoiceStart()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	f.dropAll() // the connection breaks; the page itself is still there
	last := drain(t, e, ch)
	if last.State != "error" {
		t.Fatalf("last %+v", last)
	}
	// a new connection ended it with End Voice, without a reload
	if f.navigations() != 0 || !f.voiceGone() || f.did(labelEndVoice) == 0 {
		t.Fatalf("navs %d gone %v", f.navigations(), f.voiceGone())
	}
}

func TestDictateStopFallsBackToCancel(t *testing.T) {
	sc := fast(t)
	f := newFakePage(t)
	e := f.engine()
	if err := e.DictateStart(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.disabled[labelStopDictation] = true
	f.composer = "half heard"
	f.mu.Unlock()
	if _, err := e.DictateStop(); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("stop: %v", err)
	}
	f.mu.Lock()
	rec := f.buttons[labelStopDictation] || f.buttons[labelCancelDictation]
	composer := f.composer
	f.mu.Unlock()
	if f.did(labelCancelDictation) != 1 || rec || composer != "" || f.navigations() != 0 {
		t.Fatalf("cancel %d recording %v composer %q", f.did(labelCancelDictation), rec, composer)
	}
	if !e.page.TryLock() {
		t.Fatal("the page is still held")
	}
	e.page.Unlock()

	// Cancel does not work either: never a reload; the browser is closed.
	sc.allow()
	if err := e.DictateStart(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.cancelStuck = true
	f.mu.Unlock()
	if _, err := e.DictateStop(); err == nil {
		t.Fatal("no error")
	}
	f.mu.Lock()
	rec = f.buttons[labelStopDictation] || f.buttons[labelCancelDictation]
	f.mu.Unlock()
	if !rec || f.navigations() != 0 || sc.count() != 1 || f.did(labelCancelDictation) != 3 {
		t.Fatalf("recording %v navs %d shuts %d cancels %d", rec, f.navigations(), sc.count(), f.did(labelCancelDictation))
	}
}

func TestDictationStates(t *testing.T) {
	fast(t)
	f := newFakePage(t)
	f.delayClear = 300 * time.Millisecond
	e := f.engine()
	started := make(chan error, 1)
	go func() { started <- e.DictateStart() }()
	time.Sleep(100 * time.Millisecond)
	if _, err := e.DictateStop(); err == nil || !strings.Contains(err.Error(), "still starting") {
		t.Fatalf("stop while starting: %v", err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if e.page.TryLock() {
		t.Fatal("the refused stop freed the page")
	}
	text, err := e.DictateStop()
	if err != nil || text != "two plus two" {
		t.Fatalf("stop: %q %v", text, err)
	}
	if _, err := e.DictateStop(); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("second stop: %v", err)
	}
	if !e.page.TryLock() {
		t.Fatal("the page is still held")
	}
	e.page.Unlock()
}

func TestBridgeRefusesOtherPaths(t *testing.T) {
	for _, want := range []string{"startsWith('/backend-api/')", `%2e`, "okMethod=new Set(['GET','POST','PATCH','DELETE'])"} {
		if !strings.Contains(bridgeJS, want) {
			t.Errorf("bridgeJS lacks %s", want)
		}
	}
	for _, id := range []string{"6acbd438-10ec-83ed-b739-05758500b5fb", "abc-123"} {
		if CheckID("conversation", id) != nil {
			t.Errorf("%s refused", id)
		}
	}
	for _, id := range []string{"", "../x", "a/b", "a?b", "a b", "local-chatgpt:1", "%2e%2e"} {
		if CheckID("conversation", id) == nil {
			t.Errorf("%q let through", id)
		}
	}
	e := &Engine{}
	if _, err := e.Thread("../../api/auth/session"); err == nil {
		t.Fatal("Thread took a path")
	}
	if _, _, err := e.Share("a/b"); err == nil {
		t.Fatal("Share took a path")
	}
	if err := e.Unshare("a/b"); err == nil {
		t.Fatal("Unshare took a path")
	}
}

func TestCDPErrorsInPlainWords(t *testing.T) {
	if cdpError("Inspected target navigated or closed") != ErrPageChanged {
		t.Fatal("navigated")
	}
	if cdpError("Execution context was destroyed.") != ErrPageChanged {
		t.Fatal("destroyed")
	}
	if cdpError("other").Error() != "other" {
		t.Fatal("other")
	}
}

func TestMediaFlags(t *testing.T) {
	has := func(f []string, s string) bool {
		for _, x := range f {
			if strings.HasPrefix(x, s) {
				return true
			}
		}
		return false
	}
	if f := mediaFlags("", false); has(f, "--use-fake-ui-for-media-stream") || has(f, "--mute-audio") {
		t.Fatalf("visible window: %v", f)
	}
	if f := mediaFlags("", true); !has(f, "--use-fake-ui-for-media-stream") || has(f, "--use-fake-device") {
		t.Fatalf("hidden: %v", f)
	}
	if f := mediaFlags("x.wav", true); !has(f, "--use-fake-device-for-media-stream") || !has(f, "--mute-audio") || !has(f, "--use-file-for-fake-audio-capture=/") {
		t.Fatalf("fake mic: %v", f)
	}
}

func TestPidsWith(t *testing.T) {
	ps := "  10 /opt/chrome --user-data-dir=/home/u/.local/share/gpttui/chromium --headless\n" +
		"  11 /opt/chrome --type=renderer --user-data-dir=/home/u/.local/share/gpttui/chromium\n" +
		"  12 /opt/chrome --user-data-dir=/home/u/.local/share/amtui/chrome\n" +
		"  13 gpttui --user-data-dir=/home/u/.local/share/gpttui/chromium\n"
	got := pidsWith(ps, "--user-data-dir=/home/u/.local/share/gpttui/chromium", 13)
	if len(got) != 2 || got[0] != 10 || got[1] != 11 {
		t.Fatalf("%v", got)
	}
}
