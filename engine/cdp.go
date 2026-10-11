package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

// The engine is Chrome for Testing running chatgpt.com. We drive it over the
// Chrome DevTools Protocol, bound to 127.0.0.1 only.

const debugPort = 9445

func profileDir() string { return filepath.Join(dataDir(), "chromium") }

type cdp struct {
	url     string // the websocket address, to connect again
	ws      *websocket.Conn
	writeMu sync.Mutex
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan cdpReply
	onEvent func(method string, params json.RawMessage)
	dead    chan struct{}
}

type cdpReply struct {
	result json.RawMessage
	err    error
}

type cdpTarget struct {
	Type  string `json:"type"`
	URL   string `json:"url"`
	WSURL string `json:"webSocketDebuggerUrl"`
}

var httpc = &http.Client{Timeout: 2 * time.Second}

var errEngineStopped = errors.New("the browser engine stopped")

// ErrPageChanged is what a read of the page gets while the page loads
// another address. CDP says it in its own words ("Inspected target
// navigated or closed", ...); those never reach the user.
var ErrPageChanged = errors.New("the ChatGPT page was changing; try again")

// errTimeout is a page that did not answer a command in time.
var errTimeout = errors.New("the ChatGPT page did not answer in time")

// pageGone are CDP's words for a page that changed under a command.
var pageGone = []string{
	"Inspected target navigated or closed",
	"Execution context was destroyed",
	"Cannot find context with specified id",
	"Cannot find default execution context",
}

// cdpError turns a CDP error message into one for the user.
func cdpError(msg string) error {
	for _, g := range pageGone {
		if strings.Contains(msg, g) {
			return ErrPageChanged
		}
	}
	return errors.New(msg)
}

// browserCmd is the browser this process started, killed when it does not
// close by itself.
var (
	browserMu  sync.Mutex
	browserCmd *exec.Cmd
)

func browserUp() bool {
	resp, err := httpc.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", debugPort))
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// startBrowser launches the engine detached from the TUI. Hidden runs
// headless with the normal user agent; visible is the sign-in window. It
// prints nothing: the callers run Setup (with its progress) first.
func startBrowser(headless bool) (*exec.Cmd, error) {
	st, err := setupEngine(false, nil)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return nil, err
	}
	args := append(platformFlags(),
		"--user-data-dir="+profileDir(),
		fmt.Sprintf("--remote-debugging-port=%d", debugPort),
		"--remote-debugging-address=127.0.0.1",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
	)
	args = append(args, mediaFlags(os.Getenv("GPTTUI_FAKE_MIC"), headless)...)
	if headless {
		args = append(args,
			"--headless=new",
			"--window-size=1400,1000",
			"--disable-blink-features=AutomationControlled",
			"--user-agent="+userAgent(runtime.GOOS, st.ChromeVersion),
			// An empty first page: the window and every command open a
			// chatgpt.com tab of their own, so none uses another's page.
			"about:blank")
	} else {
		args = append(args, "--app=https://chatgpt.com/")
	}
	// The log may hold page URLs: only the user may read it.
	logPath := filepath.Join(dataDir(), "engine.log")
	logf, _ := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	os.Chmod(logPath, 0o600)
	cmd := exec.Command(st.Chrome, args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	browserMu.Lock()
	browserCmd = cmd
	browserMu.Unlock()
	return cmd, nil
}

// mediaFlags let the page use the microphone and play voice answers
// without a click. The microphone is granted without a prompt only in the
// hidden browser (which gpttui drives); the visible sign-in window asks as
// a browser does. fakeMic, a wav file (GPTTUI_FAKE_MIC, tests only),
// replaces the microphone and mutes the browser, so a test never records
// or plays anything real.
func mediaFlags(fakeMic string, headless bool) []string {
	f := []string{"--autoplay-policy=no-user-gesture-required"}
	if headless {
		f = append(f, "--use-fake-ui-for-media-stream")
	}
	if fakeMic != "" {
		// Chrome runs in another directory: the path must be absolute.
		if abs, err := filepath.Abs(fakeMic); err == nil {
			fakeMic = abs
		}
		f = append(f, "--use-fake-device-for-media-stream",
			"--use-file-for-fake-audio-capture="+fakeMic+"%noloop",
			"--mute-audio")
	}
	return f
}

// ensureBrowser starts the hidden browser unless it is up already.
func ensureBrowser() error {
	if browserUp() {
		return nil
	}
	if _, err := startBrowser(true); err != nil {
		return err
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if browserUp() {
			return nil
		}
	}
	return errors.New("the browser engine did not start")
}

// browserCall sends one command to the browser-level CDP endpoint.
func browserCall(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	resp, err := httpc.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", debugPort))
	if err != nil {
		return nil, errEngineStopped
	}
	var v struct {
		WSURL string `json:"webSocketDebuggerUrl"`
	}
	err = json.NewDecoder(resp.Body).Decode(&v)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	c, err := dial(v.WSURL)
	if err != nil {
		return nil, err
	}
	defer c.close()
	return c.call(method, params, timeout)
}

// closeBrowser asks the engine to exit and waits until it is gone. A
// browser that is still up after closeWait is killed, so a microphone can
// never outlive a quit.
func closeBrowser() {
	browserCall("Browser.close", map[string]any{}, 2*time.Second)
	for deadline := time.Now().Add(closeWait); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if !browserUp() {
			return
		}
	}
	killBrowser()
}

const closeWait = 5 * time.Second

// killBrowser kills the browser this process started (its whole process
// group) and any other Chrome on gpttui's profile.
func killBrowser() {
	browserMu.Lock()
	cmd := browserCmd
	browserMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // Setsid: pid is the group
		cmd.Process.Kill()
	}
	for _, pid := range profilePids() {
		syscall.Kill(pid, syscall.SIGKILL)
	}
	for i := 0; i < 30 && browserUp(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
}

// profilePids are the processes whose command line names gpttui's profile.
func profilePids() []int {
	out, err := exec.Command("ps", "-axww", "-o", "pid=", "-o", "args=").Output()
	if err != nil {
		return nil
	}
	return pidsWith(string(out), "--user-data-dir="+profileDir(), os.Getpid())
}

// pidsWith reads ps output ("pid args" lines) and returns the pids whose
// arguments contain needle, leaving self out.
func pidsWith(ps, needle string, self int) []int {
	var out []int
	for _, line := range strings.Split(ps, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.Contains(line, needle) {
			continue
		}
		var pid int
		if _, err := fmt.Sscan(f[0], &pid); err != nil || pid <= 1 || pid == self {
			continue
		}
		out = append(out, pid)
	}
	return out
}

// openTab opens a page of its own (in its own window, so neither page is
// in the background) and returns its target id and websocket URL.
func openTab() (id, wsURL string, err error) {
	res, err := browserCall("Target.createTarget", map[string]any{"url": "about:blank", "newWindow": true}, 10*time.Second)
	if err != nil {
		return "", "", err
	}
	var r struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(res, &r); err != nil || r.TargetID == "" {
		return "", "", errors.New("the engine did not open a page")
	}
	return r.TargetID, fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", debugPort, r.TargetID), nil
}

func closeTab(id string) {
	browserCall("Target.closeTarget", map[string]any{"targetId": id}, 5*time.Second)
}

// connect attaches to the main chatgpt.com page (the window's).
func connect() (*cdp, error) {
	resp, err := httpc.Get(fmt.Sprintf("http://127.0.0.1:%d/json", debugPort))
	if err != nil {
		return nil, err
	}
	var targets []cdpTarget
	err = json.NewDecoder(resp.Body).Decode(&targets)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	var url string
	for _, t := range targets {
		if t.Type != "page" {
			continue
		}
		if strings.Contains(t.URL, "chatgpt.com") {
			url = t.WSURL
			break
		}
		if url == "" {
			url = t.WSURL
		}
	}
	if url == "" {
		return nil, errors.New("no page in the engine")
	}
	return dial(url)
}

func dial(url string) (*cdp, error) {
	ws, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		return nil, err
	}
	c := &cdp{url: url, ws: ws, pending: map[int64]chan cdpReply{}, dead: make(chan struct{})}
	go c.readLoop()
	return c, nil
}

func (c *cdp) readLoop() {
	defer close(c.dead)
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.pending {
				ch <- cdpReply{err: errEngineStopped}
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var m struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.ID == 0 {
			c.mu.Lock()
			h := c.onEvent
			c.mu.Unlock()
			if h != nil && m.Method != "" {
				h(m.Method, m.Params)
			}
			continue
		}
		c.mu.Lock()
		ch := c.pending[m.ID]
		delete(c.pending, m.ID)
		c.mu.Unlock()
		if ch == nil {
			continue
		}
		if m.Error != nil {
			ch <- cdpReply{err: cdpError(m.Error.Message)}
		} else {
			ch <- cdpReply{result: m.Result}
		}
	}
}

// call sends one CDP command and waits for its reply.
func (c *cdp) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan cdpReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	c.writeMu.Lock()
	err := c.ws.WriteJSON(map[string]any{"id": id, "method": method, "params": params})
	c.writeMu.Unlock()
	if err != nil {
		forget()
		return nil, errEngineStopped
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-c.dead:
		forget()
		return nil, errEngineStopped
	case <-time.After(timeout):
		forget()
		return nil, errTimeout
	}
}

// isDead says whether the connection to the page is gone.
func (c *cdp) isDead() bool {
	select {
	case <-c.dead:
		return true
	default:
		return false
	}
}

// setOnEvent sets the handler the read loop gives every event to.
func (c *cdp) setOnEvent(h func(method string, params json.RawMessage)) {
	c.mu.Lock()
	c.onEvent = h
	c.mu.Unlock()
}

// eval runs an expression in the page; promises are awaited and the value
// comes back as JSON.
func (c *cdp) eval(expr string, timeout time.Duration) (json.RawMessage, error) {
	res, err := c.call("Runtime.evaluate", map[string]any{
		"expression": expr, "awaitPromise": true, "returnByValue": true,
	}, timeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	if out.Exception != nil {
		msg := out.Exception.Exception.Description
		if msg == "" {
			msg = out.Exception.Text
		}
		msg = strings.TrimPrefix(strings.SplitN(msg, "\n", 2)[0], "Error: ")
		return nil, cdpError(msg)
	}
	return out.Result.Value, nil
}

func (c *cdp) close() { c.ws.Close() }
