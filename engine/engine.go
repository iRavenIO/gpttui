// Package engine drives a hidden Chrome for Testing signed in to chatgpt.com.
// Everything that touches the page lives here.
package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gitlab.com/koushamad/gpttui/stream"
)

type Conversation struct {
	ID, Title        string
	Updated          time.Time
	Pinned, Archived bool
}

type Message struct {
	ID, Role, Text string // Role: "user" | "assistant"
	Created        time.Time
	Attachments    []Attachment // files sent with a user message
	Images         []Image      // pictures shown with the message (charts)
}

// Attachment is a file on a user message.
type Attachment struct {
	Name, Mime string
	Size       int64
}

// Image is a picture held by ChatGPT's file store.
type Image = stream.Image

type Thread struct {
	ID, Title string
	Model     string // the conversation's default_model_slug
	Gizmo     string // the project (g-p-...) or GPT the chat belongs to, or ""
	Messages  []Message
	Sources   map[string]Source // pages the answers cite, by ref (see sources.go)
	Research  *Research         `json:",omitempty"` // the last deep research, if any (see research.go)
}

type Model struct{ Slug, Title, Description string }

// Event is what Send streams back.
type Event struct {
	Kind           string // "start" | "delta" | "done" | "error"
	ConversationID string
	MessageID      string
	Text           string  // full answer text so far (not just the new piece)
	Title          string  // the new chat's title, on "done" when the stream named it
	Images         []Image // every image of this answer so far
	Err            error
}

var (
	ErrNotSignedIn = errors.New("Not signed in to ChatGPT. Run: gpttui login")
	ErrCloudflare  = errors.New("ChatGPT is showing a Cloudflare check. Run: gpttui login to open a window and pass it")
	ErrBusy        = errors.New("ChatGPT is still answering: wait for it, or stop it")
	// ErrStopped is Stop pressed before the message was sent.
	ErrStopped = errors.New("Stopped before sending")
	// ErrRateLimited is ChatGPT's HTTP 429 to a backend call.
	ErrRateLimited = errors.New("ChatGPT is limiting requests: wait a minute and try again")
)

const (
	// silenceLimit is how long an answer may go without any data.
	silenceLimit = 90 * time.Second
	// stopGrace is how long a stopped answer may take to end by itself.
	stopGrace = 3 * time.Second
)

type Engine struct {
	c   *cdp
	tab string // the target id when the engine has a page of its own

	// page is held by navigate, submit and the whole life of a Send, so a
	// navigation can never cut an answer off.
	page sync.Mutex

	mu        sync.Mutex
	cur       *sendState
	voice     *voiceSession
	dictation int // dictIdle, dictStarting or dictOn
	model     string
	tool      string // the tool for the next message (see tools.go)
	loads     *loadWatch
}

// Start opens the window's own chatgpt.com tab, starting the hidden
// browser if needed. It is StartTab for the window: one way for everyone.
func Start() (*Engine, error) { return startTab(context.Background(), "the window's page") }

// StartTab starts the hidden browser if needed and opens a chatgpt.com page
// of its own, for one command: the window's page is never touched. Close
// closes the page again. A cancelled ctx gives up and closes it.
func StartTab(ctx context.Context) (*Engine, error) {
	return startTab(ctx, "a page for one command")
}

func startTab(ctx context.Context, reason string) (*Engine, error) {
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return nil, err
	}
	if err := ensureBrowser(); err != nil {
		return nil, err
	}
	id, wsURL, err := openTab()
	if err != nil {
		return nil, err
	}
	type started struct {
		e   *Engine
		err error
	}
	done := make(chan started, 1)
	go func() {
		c, err := dial(wsURL)
		if err != nil {
			done <- started{nil, err}
			return
		}
		e, err := attach(c)
		if err == nil {
			e.tab = id
			if err = e.loadPage(reason); err != nil {
				c.close()
			}
		}
		done <- started{e, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			closeTab(id)
			return nil, r.err
		}
		return r.e, nil
	case <-ctx.Done():
		closeTab(id) // the attach above then fails at once
		return nil, ctx.Err()
	}
}

// attach readies a page: events, the __gptEmit binding and the stream hook
// on every new document and on the current one.
func attach(c *cdp) (*Engine, error) {
	e := &Engine{c: c}
	c.setOnEvent(e.onEvent)
	steps := []struct {
		method string
		params map[string]any
	}{
		{"Runtime.enable", map[string]any{}},
		{"Page.enable", map[string]any{}},
		{"Page.setLifecycleEventsEnabled", map[string]any{"enabled": true}},
		{"Runtime.addBinding", map[string]any{"name": "__gptEmit"}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": hookJS}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": micWatchJS}},
	}
	for _, s := range steps {
		if _, err := c.call(s.method, s.params, 10*time.Second); err != nil {
			c.close()
			return nil, err
		}
	}
	for _, js := range []string{hookJS, micWatchJS, beatJS} {
		if _, err := c.eval(js, 10*time.Second); err != nil {
			c.close()
			return nil, err
		}
	}
	go heartbeat(c)
	return e, nil
}

// heartbeat keeps micWatchJS from ending a session while gpttui is alive.
// It stops with the connection; a new document starts without a beat, so
// the guard only acts on pages gpttui has beaten at least once.
func heartbeat(c *cdp) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.dead:
			return
		case <-t.C:
			c.eval(beatJS, 3*time.Second)
		}
	}
}

// Close closes the connection (and the engine's own page, if it has one)
// and leaves Chrome running.
func (e *Engine) Close() {
	if e.tab != "" {
		closeTab(e.tab)
	}
	e.c.close()
}

// DataDir is where gpttui keeps its browser, profile and history.
func DataDir() string { return dataDir() }

// Running says whether the hidden browser is up, without starting it.
func Running() bool { return browserUp() }

// Shutdown stops the hidden browser.
func Shutdown() {
	if browserUp() {
		closeBrowser()
	}
}

// loadWatch collects the loaders whose document reached "load".
type loadWatch struct {
	mu     sync.Mutex
	loaded map[string]bool
	poke   chan struct{}
}

func (w *loadWatch) seen(loader string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.loaded[loader]
}

// The page is never reloaded. loadPage is the one place that loads a
// document, used only when an engine starts on a page that is not on
// chatgpt.com yet; every move after that is the app's own navigation
// (route, New), as a click by the user is. A reload would make the app
// fetch its data again (the rate-limited list among it) and end a voice
// session.

// loadPage loads chatgpt.com in the page and waits until it is ready.
func (e *Engine) loadPage(reason string) error {
	if !e.page.TryLock() {
		return ErrBusy
	}
	defer e.page.Unlock()
	logf("page load: %s", reason)
	w := &loadWatch{loaded: map[string]bool{}, poke: make(chan struct{}, 1)}
	e.mu.Lock()
	e.loads = w
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.loads = nil
		e.mu.Unlock()
	}()
	raw, err := e.c.call("Page.navigate", map[string]any{"url": "https://chatgpt.com/"}, 30*time.Second)
	if err != nil {
		return err
	}
	var r struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	json.Unmarshal(raw, &r)
	if r.ErrorText != "" {
		return fmt.Errorf("could not open ChatGPT: %s", r.ErrorText)
	}
	if r.LoaderID != "" {
		timeout := time.NewTimer(60 * time.Second)
		defer timeout.Stop()
		for !w.seen(r.LoaderID) {
			select {
			case <-w.poke:
			case <-e.c.dead:
				return errEngineStopped
			case <-timeout.C:
				return errors.New("ChatGPT did not finish loading")
			}
		}
	}
	return e.waitReady()
}

// route moves the app to path in the page, without a document load: it
// clicks the app's link to it when one is shown, else it changes the
// address the way the app's router does (pushState and popstate). It
// waits until the page is there with its composer.
func (e *Engine) route(path string) error {
	want, _, _ := strings.Cut(path, "?")
	return e.routeWhere(path, func(p string) bool { return p == want })
}

// routeWhere is route for an address the app may answer with another one
// (a chat in a project is shown at /g/PROJECT-slug/c/ID): ok says which
// pathnames count as arrived.
func (e *Engine) routeWhere(path string, ok func(path string) bool) error {
	raw, err := e.c.eval(routeJS(path), pageWait)
	if err != nil {
		return err
	}
	var how string
	json.Unmarshal(raw, &how)
	if how == "" {
		return errors.New("could not move the ChatGPT page")
	}
	return e.waitWhere(ok)
}

// waitPath waits until the page shows want (a pathname) and is ready.
func (e *Engine) waitPath(want string) error {
	return e.waitWhere(func(p string) bool { return p == want })
}

// waitWhere waits until the page's pathname is one ok accepts and the page
// is ready.
func (e *Engine) waitWhere(ok func(path string) bool) error {
	for deadline := time.Now().Add(routeWait); ; time.Sleep(buttonPoll) {
		pg, err := e.where()
		if err == errEngineStopped {
			return err
		}
		if err == nil && ok(pg.Path) {
			return e.waitReady()
		}
		if time.Now().After(deadline) {
			return errors.New("ChatGPT did not open the page in time")
		}
	}
}

// routeWait is how long the app may take to show a route.
var routeWait = 20 * time.Second

// waitReady waits for a loaded chatgpt.com page with a composer (or a login
// button when signed out). A Cloudflare check for more than 20 s is an error.
func (e *Engine) waitReady() error {
	start := time.Now()
	var cfSince time.Time
	for time.Since(start) < 60*time.Second {
		raw, err := e.c.eval(readyJS, 5*time.Second)
		if err == errEngineStopped {
			return err
		}
		if err == nil {
			var s string
			var st struct {
				Rs, Host            string
				Cf, Composer, Login bool
			}
			json.Unmarshal(raw, &s)
			if json.Unmarshal([]byte(s), &st) == nil {
				if st.Cf {
					if cfSince.IsZero() {
						cfSince = time.Now()
					}
					if time.Since(cfSince) > 20*time.Second {
						return ErrCloudflare
					}
				} else {
					cfSince = time.Time{}
					if st.Rs == "complete" && st.Host == "chatgpt.com" && (st.Composer || st.Login) {
						return nil
					}
				}
			}
		}
		time.Sleep(400 * time.Millisecond)
	}
	return errors.New("ChatGPT did not finish loading")
}

// call runs window.__gpt.<fn>(args...) in the page and returns its text result.
func (e *Engine) call(fn string, timeout time.Duration, args ...any) (string, error) {
	if args == nil {
		args = []any{}
	}
	a, _ := json.Marshal(args)
	raw, err := e.c.eval(bridgeJS+";window.__gpt."+fn+"(..."+string(a)+")", timeout)
	if err != nil {
		switch {
		case err.Error() == "not signed in":
			return "", ErrNotSignedIn
		case strings.HasPrefix(err.Error(), "ChatGPT answered HTTP 429 "):
			return "", ErrRateLimited
		}
		return "", err
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return string(raw), nil
	}
	return s, nil
}

func (e *Engine) SignedIn() (bool, string, error) {
	s, err := e.call("session", 30*time.Second)
	if err != nil {
		return false, "", err
	}
	var r struct {
		SignedIn bool
		Email    string
	}
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return false, "", err
	}
	return r.SignedIn, r.Email, nil
}

// Conversations returns one page, newest first. The backend's total is not
// reliable: a full page means there may be more.
func (e *Engine) Conversations(offset, limit int) ([]Conversation, error) {
	body, err := e.call("conversations", 30*time.Second, offset, limit)
	if err != nil {
		return nil, err
	}
	return parseConversations(body)
}

// Thread fetches a conversation; the page stays where it is.
func (e *Engine) Thread(id string) (Thread, error) {
	if err := CheckID("conversation", id); err != nil {
		return Thread{}, err
	}
	body, err := e.call("conversation", 30*time.Second, id)
	if err != nil {
		return Thread{}, err
	}
	return parseThread(id, body)
}

// Open shows a conversation in the page (so Send continues it) by the
// app's own navigation, and fetches it.
func (e *Engine) Open(id string) (Thread, error) {
	if err := CheckID("conversation", id); err != nil {
		return Thread{}, err
	}
	if !e.page.TryLock() {
		return Thread{}, ErrBusy
	}
	defer e.page.Unlock()
	t, err := e.Thread(id)
	if err != nil {
		return Thread{}, err
	}
	path, there := chatPath(t.Gizmo, id)
	if pg, err := e.where(); err == nil && there(pg.Path) {
		// already shown, perhaps with the project's name in the address
		if err := e.waitReady(); err != nil {
			return Thread{}, err
		}
		return t, nil
	}
	if err := e.routeWhere(path, there); err != nil {
		return Thread{}, err
	}
	return t, nil
}

// chatPath is where the app shows a conversation, and the test that the
// page is there. A project's (or GPT's) chat lives under /g/<gizmo>/c/<id>:
// /c/<id> shows it only for a few seconds before the app moves on to that
// address (measured live 2026-10-13), so a Send right after would type
// into a page that is being replaced. The app may add a name to the gizmo
// part (/g/g-p-...-susu-architecture/c/<id>).
func chatPath(gizmo, id string) (string, func(string) bool) {
	if gizmo == "" {
		want := "/c/" + id
		return want, func(p string) bool { return p == want }
	}
	return "/g/" + gizmo + "/c/" + id, func(p string) bool {
		return strings.HasPrefix(p, "/g/"+gizmo) && strings.HasSuffix(p, "/c/"+id)
	}
}

// SetModel chooses the model for the chats New opens from now on.
func (e *Engine) SetModel(slug string) {
	e.mu.Lock()
	e.model = slug
	e.mu.Unlock()
}

// New starts a new (or temporary) chat the way a user does: the app's
// New chat button (or, with a chosen model, the app's route to a new
// chat with that model), then its temporary chat switch as needed.
func (e *Engine) New(temporary bool) error {
	e.mu.Lock()
	model := e.model
	e.mu.Unlock()
	if !e.page.TryLock() {
		return ErrBusy
	}
	defer e.page.Unlock()
	var err error
	if model != "" {
		err = e.route(newChatPath(model))
	} else {
		var raw json.RawMessage
		if raw, err = e.c.eval(newChatJS, pageWait); err == nil {
			if string(raw) == `"ok"` {
				err = e.waitPath("/")
			} else {
				err = e.route("/")
			}
		}
	}
	if err != nil {
		return err
	}
	return e.setTemporary(temporary)
}

// setTemporary turns the app's temporary chat switch to on, using its
// button (its label says what a click does).
func (e *Engine) setTemporary(on bool) error {
	b, err := e.waitButtons(10*time.Second, func(b map[string]bool) bool { return b[labelTempOn] || b[labelTempOff] }, labelTempOn, labelTempOff)
	if err != nil {
		return err
	}
	if !b {
		return errors.New("ChatGPT shows no temporary chat switch")
	}
	now, _ := e.buttons(labelTempOn, labelTempOff)
	if now[labelTempOff] == on {
		return nil
	}
	click, want := labelTempOn, labelTempOff
	if !on {
		click, want = labelTempOff, labelTempOn
	}
	if ok, err := e.click(click, 5*time.Second); err != nil || !ok {
		if err == nil {
			err = errors.New("could not switch the temporary chat")
		}
		return err
	}
	ok, err := e.waitButtons(10*time.Second, func(b map[string]bool) bool { return b[want] }, labelTempOn, labelTempOff)
	if err == nil && !ok {
		err = errors.New("the temporary chat did not switch")
	}
	return err
}

// newChatPath is the app's address of a new chat with a chosen model.
func newChatPath(model string) string {
	if model == "" {
		return "/"
	}
	return "/?" + url.Values{"model": {model}}.Encode()
}

func (e *Engine) Models() ([]Model, error) {
	body, err := e.call("models", 30*time.Second)
	if err != nil {
		return nil, err
	}
	return parseModels(body)
}

// Speak returns the aac audio ChatGPT reads a message aloud with.
func (e *Engine) Speak(conversationID, messageID, voice string) ([]byte, error) {
	b64, err := e.call("synthesize", 120*time.Second, conversationID, messageID, voice)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(b64)
}

// Stop ends the answer being written: it clicks the page's stop button and
// tells the pump, which ends with the text so far even if the page never
// reports the end.
func (e *Engine) Stop() error {
	e.mu.Lock()
	st := e.cur
	e.mu.Unlock()
	if st == nil {
		return errors.New("nothing is being generated")
	}
	st.stop()
	e.c.eval(clickStopJS, 5*time.Second)
	return nil
}

// ---------- sending ----------

type hookMsg struct {
	K string `json:"k"`
	I int    `json:"i"`
	U string `json:"u"`
	M string `json:"m"` // method
	S int    `json:"s"`
	D string `json:"d"`
	E string `json:"e"` // the error's name when a stream broke
}

type sendState struct {
	in      chan hookMsg
	stopped chan struct{}
	once    sync.Once
}

func newSendState() *sendState {
	return &sendState{in: make(chan hookMsg, 8192), stopped: make(chan struct{})}
}

func (st *sendState) stop() { st.once.Do(func() { close(st.stopped) }) }

// onEvent runs on the CDP read loop: it only queues what the page emits.
func (e *Engine) onEvent(method string, params json.RawMessage) {
	switch method {
	case "Page.lifecycleEvent":
		var p struct{ LoaderID, Name string }
		if json.Unmarshal(params, &p) != nil || p.Name != "load" {
			return
		}
		e.mu.Lock()
		w := e.loads
		e.mu.Unlock()
		if w == nil {
			return
		}
		w.mu.Lock()
		w.loaded[p.LoaderID] = true
		w.mu.Unlock()
		select {
		case w.poke <- struct{}{}:
		default:
		}
	case "Page.frameNavigated":
		// A new document in the top frame that loadPage did not ask for.
		var p struct {
			Frame struct {
				ParentID string `json:"parentId"`
			} `json:"frame"`
		}
		if json.Unmarshal(params, &p) != nil || p.Frame.ParentID != "" {
			return
		}
		e.mu.Lock()
		w := e.loads
		e.mu.Unlock()
		if w == nil {
			logf("page load: by the page itself")
		}
	case "Runtime.bindingCalled":
		var p struct{ Name, Payload string }
		if json.Unmarshal(params, &p) != nil || p.Name != "__gptEmit" {
			return
		}
		var kind struct {
			K string `json:"k"`
		}
		if json.Unmarshal([]byte(p.Payload), &kind) != nil {
			return
		}
		// Voice snapshots go to the voice session only, never to an answer.
		if kind.K == "voice" {
			var v voiceMsg
			e.mu.Lock()
			s := e.voice
			e.mu.Unlock()
			if s == nil || json.Unmarshal([]byte(p.Payload), &v) != nil {
				return
			}
			select {
			case s.in <- v:
			default: // the watcher sends the whole state again within 3 s
			}
			return
		}
		var m hookMsg
		if json.Unmarshal([]byte(p.Payload), &m) != nil {
			return
		}
		e.mu.Lock()
		st := e.cur
		e.mu.Unlock()
		if st == nil {
			return
		}
		select {
		case st.in <- m:
		case <-time.After(5 * time.Second):
		}
	}
}

// Send attaches the files (local paths) to the composer, types the text,
// clicks Send and streams the answer. The text may be empty when there are
// files. The page stays held until the answer ends.
func (e *Engine) Send(text string, files []string) (<-chan Event, error) {
	if strings.TrimSpace(text) == "" && len(files) == 0 {
		return nil, errors.New("nothing to send")
	}
	paths, err := checkFiles(files)
	if err != nil {
		return nil, err
	}
	if !e.page.TryLock() {
		return nil, ErrBusy
	}
	st := newSendState()
	e.mu.Lock()
	e.cur = st
	e.mu.Unlock()
	release := func() {
		e.mu.Lock()
		e.cur = nil
		e.mu.Unlock()
		e.page.Unlock()
	}
	if err := e.submit(text, paths, st.stopped); err != nil {
		release()
		return nil, err
	}
	out := make(chan Event, 256)
	go func() {
		p := pump{
			in: st.in, stopped: st.stopped, dead: e.c.dead,
			silence: silenceLimit, grace: stopGrace,
			onSilence: func() { e.c.eval(clickStopJS, 5*time.Second) },
		}
		p.run(out)
		// Free the page before the channel closes, so the next Send works
		// as soon as the caller sees the end.
		release()
		close(out)
	}()
	return out, nil
}

// stoppedNow says whether Stop was pressed.
func stoppedNow(stopped <-chan struct{}) bool {
	select {
	case <-stopped:
		return true
	default:
		return false
	}
}

// submit puts the files and the text on the composer and clicks Send. When
// it fails or is stopped after touching the composer, it empties it again,
// so a retry does not attach twice or send old text.
func (e *Engine) submit(text string, files []string, stopped <-chan struct{}) (err error) {
	touched := false
	defer func() {
		if err != nil && touched {
			e.clearAttached()
		}
	}()
	if len(files) > 0 {
		// Leftovers of an earlier try would go out with this message.
		if dirty, err := e.composerDirty(); err == nil && dirty {
			if err := e.clearAttached(); err != nil {
				return err
			}
		}
		touched = true
		if err := e.attach(files, stopped); err != nil {
			return err
		}
	}
	e.mu.Lock()
	tool := e.tool
	e.tool = ""
	e.mu.Unlock()
	if tool != "" {
		// the tool goes in first; its token stands in front of the text
		if len(files) == 0 {
			if dirty, err := e.composerDirty(); err == nil && dirty {
				if err := e.clearAttached(); err != nil {
					return err
				}
			}
		}
		touched = true
		if err := e.pickTool(tool); err != nil {
			return err
		}
	}
	if stoppedNow(stopped) {
		return ErrStopped
	}
	// A page the app has just routed to (a project's) may mount its message
	// box a moment after the address changed: wait for it.
	var raw json.RawMessage
	for deadline := time.Now().Add(6 * time.Second); ; time.Sleep(buttonPoll) {
		if raw, err = e.c.eval(focusJS, 5*time.Second); err != nil {
			return err
		}
		if string(raw) == "true" || time.Now().After(deadline) {
			break
		}
	}
	if string(raw) != "true" {
		return errors.New("could not find the ChatGPT message box")
	}
	if text != "" {
		touched = true
		if _, err := e.c.call("Input.insertText", map[string]any{"text": text}, 10*time.Second); err != nil {
			return err
		}
		// The keys go wherever the page's focus is: make sure the text is
		// in the message box and not in another editor of the page.
		if s, err := e.composerState(); err != nil {
			return err
		} else if s.Text == 0 {
			return errors.New("the text did not reach the ChatGPT message box")
		}
	}
	// The Send button enables a moment after the text lands.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if stoppedNow(stopped) {
			return ErrStopped
		}
		raw, err := e.c.eval(clickSendJS, 5*time.Second)
		if err != nil {
			return err
		}
		if string(raw) == "true" {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("the ChatGPT Send button did not become available")
}

// pump turns what the hook reports into Events. It reads only channels, so
// tests drive it without a browser.
type pump struct {
	in        <-chan hookMsg
	stopped   <-chan struct{} // closed by Stop
	dead      <-chan struct{} // closed when the browser connection is gone
	silence   time.Duration   // the longest wait for any data
	grace     time.Duration   // how long a stopped answer may take to end
	onSilence func()          // stops the page when it went silent
}

// run sends events to out until the answer ends; it never closes out.
func (p pump) run(out chan<- Event) {
	emit := func(ev Event, must bool) {
		if !must {
			select {
			case out <- ev:
			default: // the text is cumulative, a dropped delta costs nothing
			}
			return
		}
		select {
		case out <- ev:
		case <-time.After(5 * time.Second):
		}
	}
	var (
		dec     *stream.Decoder
		cur     int // number of the answer stream being followed
		status  int
		convID  string
		msgID   string
		text    string
		title   string
		images  []Image
		started bool
		stopped = p.stopped
		grace   <-chan time.Time
	)
	done := func() {
		emit(Event{Kind: "done", ConversationID: convID, MessageID: msgID, Text: text, Title: title, Images: images}, true)
	}
	fail := func(msg string) { emit(Event{Kind: "error", Err: errors.New(msg)}, true) }

	silence := time.NewTimer(p.silence)
	defer silence.Stop()
	for {
		select {
		case <-p.dead:
			fail(errEngineStopped.Error())
			return
		case <-stopped:
			stopped = nil // a closed channel would fire on every loop
			t := time.NewTimer(p.grace)
			defer t.Stop()
			grace = t.C
			continue
		case <-grace:
			done() // a stop is a normal end, with the text so far
			return
		case <-silence.C:
			if p.onSilence != nil {
				p.onSilence()
			}
			fail(fmt.Sprintf("ChatGPT sent nothing for %d seconds", int(p.silence.Seconds())))
			return
		case m := <-p.in:
			if !silence.Stop() {
				select {
				case <-silence.C:
				default:
				}
			}
			silence.Reset(p.silence)
			switch m.K {
			case "start":
				if cur == 0 && isAnswer(m.M, m.U) {
					cur, status, dec = m.I, m.S, stream.New()
				}
			case "chunk":
				if m.I != cur || cur == 0 || status != 200 {
					continue
				}
				for _, u := range dec.Feed([]byte(m.D)) {
					if u.ConversationID != "" {
						convID = u.ConversationID
					}
					if u.MessageID != "" {
						msgID = u.MessageID
					}
					if u.Title != "" {
						title = u.Title
					}
					newImages := len(u.Images) != len(images)
					if newImages {
						images = u.Images
					}
					if (u.Text != "" && u.Text != text) || newImages {
						if u.Text != "" {
							text = u.Text
						}
						kind := "delta"
						if !started {
							started, kind = true, "start"
						}
						emit(Event{Kind: kind, ConversationID: convID, MessageID: msgID, Text: text, Images: images}, false)
					}
					if u.Done {
						done()
						return
					}
				}
			case "end":
				if m.I != cur || cur == 0 {
					continue
				}
				switch {
				case status != 200:
					fail(refusal(status))
				case text != "" || len(images) > 0 || grace != nil:
					done()
				case m.E != "":
					fail("ChatGPT broke the answer off before any text (" + m.E + ")")
				default:
					fail("ChatGPT ended the answer without any text")
				}
				return
			}
		}
	}
}

// refusal turns a failed answer request into a sentence for the user.
func refusal(status int) string {
	switch status {
	case 401, 403:
		return fmt.Sprintf("ChatGPT refused the message (HTTP %d). Run: gpttui login", status)
	case 429:
		return "ChatGPT says you sent too many messages (HTTP 429). Wait a while and try again"
	}
	return fmt.Sprintf("ChatGPT refused the message (HTTP %d)", status)
}

// ---------- sign-in ----------

// ErrWindowOpen is why Login refuses while a window uses the engine: Login
// restarts the browser, which would pull the page from under the window.
var ErrWindowOpen = errors.New("a gpttui window is using ChatGPT: close the gpttui window first, then run gpttui login")

func windowLock() string { return filepath.Join(dataDir(), "window.pid") }

// LockWindow records that this process's window uses the engine; release
// removes the mark. A second window is refused, as Login is.
func LockWindow() (release func(), err error) {
	if windowOpen() {
		return nil, errors.New("a gpttui window is open already")
	}
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return nil, err
	}
	pid := strconv.Itoa(os.Getpid())
	if err := os.WriteFile(windowLock(), []byte(pid), 0o600); err != nil {
		return nil, err
	}
	return func() {
		if b, err := os.ReadFile(windowLock()); err == nil && strings.TrimSpace(string(b)) == pid {
			os.Remove(windowLock())
		}
	}, nil
}

// windowOpen says whether another live process holds the window mark; a
// stale mark (the process is gone) does not count.
// WindowOpen says whether a gpttui window is using the engine now.
func WindowOpen() bool { return windowOpen() }

func windowOpen() bool {
	b, err := os.ReadFile(windowLock())
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return false
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Login opens a visible ChatGPT window, calls opened once it is up, and
// waits until the user is signed in, then closes it. It returns false when
// the window was closed first, or after 15 minutes.
func Login(opened func()) (bool, error) {
	if windowOpen() {
		return false, ErrWindowOpen
	}
	if browserUp() {
		closeBrowser()
	}
	cmd, err := startBrowser(false)
	if err != nil {
		return false, err
	}
	if opened != nil {
		opened()
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	misses := 0
	for deadline := time.Now().Add(15 * time.Minute); time.Now().Before(deadline); {
		select {
		case <-exited:
			return false, nil
		case <-time.After(2 * time.Second):
		}
		c, err := connect()
		if err != nil {
			// On macOS closing the last window leaves Chrome running with no
			// page; a few misses in a row mean the user closed it.
			misses++
			if misses >= 3 && browserUp() {
				closeBrowser()
				return false, nil
			}
			continue
		}
		misses = 0
		e := &Engine{c: c}
		ok, _, err := e.SignedIn()
		c.close()
		if err == nil && ok {
			closeBrowser()
			return true, nil
		}
	}
	closeBrowser()
	return false, nil
}

// NewInProject shows a project's page, whose message box starts a new chat
// in that project when Send is used (a project chat cannot be temporary).
func (e *Engine) NewInProject(id string) error {
	if err := CheckProjectID(id); err != nil {
		return err
	}
	if !e.page.TryLock() {
		return ErrBusy
	}
	defer e.page.Unlock()
	if err := e.routeWhere("/g/"+id+"/project", func(p string) bool { return strings.HasPrefix(p, "/g/"+id) && strings.HasSuffix(p, "/project") }); err != nil {
		return err
	}
	// The address changes before the project page is drawn, and the home
	// page's message box is still there until then: text typed into it is
	// lost. The project page is drawn when its Sources tab is.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(buttonPoll) {
		raw, err := e.c.eval(projectDrawnJS, 5*time.Second)
		if err != nil {
			return err
		}
		if string(raw) == "true" {
			time.Sleep(500 * time.Millisecond)
			return nil
		}
	}
	return errors.New("ChatGPT did not draw the project page in time")
}

// projectDrawnJS says whether a project page has drawn its tabs.
const projectDrawnJS = `[...document.querySelectorAll('main button,main [role=tab]')].some(b=>(b.innerText||'').trim()==='Sources'&&b.getBoundingClientRect().width>0)`
