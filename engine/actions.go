package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var idRE = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// validID says whether s can be a conversation or share id. Ids go into
// backend paths, so nothing else is let through.
func validID(s string) bool { return idRE.MatchString(s) }

// CheckID refuses an id that cannot be a conversation or share id ("what"
// says which), with a sentence for the user.
func CheckID(what, id string) error {
	if !validID(id) {
		return fmt.Errorf("%q is not a ChatGPT %s id", id, what)
	}
	return nil
}

// ---------- share ----------

// shareRequest is the body of POST /backend-api/share/v2/create.
func shareRequest(conversationID, node string) string {
	b, _ := json.Marshal(map[string]any{
		"conversation_id": conversationID,
		"current_node_id": node,
		"is_anonymous":    true,
	})
	return string(b)
}

// parseShare reads the create answer: the public link and the share id
// Unshare needs.
func parseShare(body string) (link, shareID string, err error) {
	var r struct {
		ShareID  string `json:"share_id"`
		ShareURL string `json:"share_url"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return "", "", err
	}
	if r.ShareID == "" {
		return "", "", errors.New("ChatGPT did not make a share link")
	}
	if r.ShareURL == "" {
		r.ShareURL = "https://chatgpt.com/share/" + url.PathEscape(r.ShareID)
	}
	return r.ShareURL, r.ShareID, nil
}

// Share makes a public link to the conversation as it is now (up to its
// current message). Anyone with the link can read it.
func (e *Engine) Share(conversationID string) (link, shareID string, err error) {
	if conversationID == "" {
		return "", "", errors.New("open a conversation to share first")
	}
	if err := CheckID("conversation", conversationID); err != nil {
		return "", "", err
	}
	body, err := e.call("conversation", 30*time.Second, conversationID)
	if err != nil {
		return "", "", err
	}
	node, err := currentNode(body)
	if err != nil {
		return "", "", err
	}
	res, err := e.call("request", 30*time.Second, "POST", "/backend-api/share/v2/create", shareRequest(conversationID, node))
	if err != nil {
		return "", "", err
	}
	return parseShare(res)
}

// Unshare removes a share link; the link stops working.
func (e *Engine) Unshare(shareID string) error {
	if shareID == "" {
		return errors.New("which link? gpttui unshare SHARE_ID")
	}
	if err := CheckID("share", shareID); err != nil {
		return err
	}
	_, err := e.call("request", 30*time.Second, "DELETE", "/backend-api/share/"+url.PathEscape(shareID), nil)
	return err
}

// Delete deletes a conversation the way the page does: it is hidden from
// the account's history.
func (e *Engine) Delete(id string) error {
	if err := CheckID("conversation", id); err != nil {
		return err
	}
	_, err := e.call("request", 30*time.Second, "PATCH", "/backend-api/conversation/"+url.PathEscape(id), `{"is_visible":false}`)
	return err
}

// hideConversation is Delete, for the tests that clean up what they made.
func (e *Engine) hideConversation(id string) error { return e.Delete(id) }

// renameRequest is the body of PATCH /backend-api/conversation/ID that
// sets the title.
func renameRequest(title string) string {
	b, _ := json.Marshal(map[string]any{"title": title})
	return string(b)
}

// Rename sets the conversation's title, as the page's own rename does.
func (e *Engine) Rename(id, title string) error {
	if err := CheckID("conversation", id); err != nil {
		return err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("a title cannot be empty")
	}
	_, err := e.call("request", 30*time.Second, "PATCH", "/backend-api/conversation/"+url.PathEscape(id), renameRequest(title))
	return err
}

// ---------- page buttons ----------

// click clicks the button with this aria-label, waiting up to wait for it
// to appear and become enabled (the page enables its buttons a moment
// after it loads).
func (e *Engine) click(label string, wait time.Duration) (bool, error) {
	deadline := time.Now().Add(wait)
	for {
		raw, err := e.c.eval(clickJS(label), pageWait)
		if err != nil {
			return false, err
		}
		if string(raw) == `"ok"` {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(buttonPoll)
	}
}

// pageInfo is where the page is.
type pageInfo struct {
	Path string `json:"p"`
	Href string `json:"h"`
	Temp bool   `json:"temp"` // a temporary chat
}

// where reads pageJS: the one place the page's address is parsed.
func (e *Engine) where() (pageInfo, error) {
	raw, err := e.c.eval(pageJS, pageWait)
	if err != nil {
		return pageInfo{}, err
	}
	var s string
	var pg pageInfo
	if json.Unmarshal(raw, &s) != nil || json.Unmarshal([]byte(s), &pg) != nil {
		return pageInfo{}, errors.New("could not read the ChatGPT page")
	}
	return pg, nil
}

// buttons says which of the labels are on the page now.
func (e *Engine) buttons(labels ...string) (map[string]bool, error) {
	return buttonsOn(e.c, labels...)
}

// buttonsOn says which of the labels are on the page behind c now.
func buttonsOn(c *cdp, labels ...string) (map[string]bool, error) {
	raw, err := c.eval(buttonsJS(labels...), pageWait)
	if err != nil {
		return nil, err
	}
	var s string
	var list []string
	if json.Unmarshal(raw, &s) != nil || json.Unmarshal([]byte(s), &list) != nil {
		return nil, errors.New("could not read the ChatGPT page")
	}
	out := map[string]bool{}
	for _, l := range list {
		out[l] = true
	}
	return out, nil
}

// waitButtons polls until ok says the buttons are right, or wait is over.
func (e *Engine) waitButtons(wait time.Duration, ok func(map[string]bool) bool, labels ...string) (bool, error) {
	for deadline := time.Now().Add(wait); ; {
		b, err := e.buttons(labels...)
		if err != nil {
			return false, err
		}
		if ok(b) {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(buttonPoll)
	}
}

func (e *Engine) clearComposer() error {
	raw, err := e.c.eval(clearComposerJS, pageWait)
	if err != nil {
		return err
	}
	if string(raw) != "true" {
		return errors.New("could not find the ChatGPT message box")
	}
	return nil
}

func (e *Engine) composerText() (string, error) {
	raw, err := e.c.eval(composerTextJS, pageWait)
	if err != nil {
		return "", err
	}
	var s string
	json.Unmarshal(raw, &s)
	return strings.TrimSpace(s), nil
}

// ---------- dictation ----------

// Dictation states. DictateStop takes over only from dictOn, so a stop
// while it starts can never free the page twice.
const (
	dictIdle = iota
	dictStarting
	dictOn
)

// DictateStart starts ChatGPT's dictation: the page records the microphone.
// The page stays held until DictateStop.
func (e *Engine) DictateStart() error {
	if !e.page.TryLock() {
		return ErrBusy
	}
	e.mu.Lock()
	e.dictation = dictStarting
	e.mu.Unlock()
	state := func(st int) {
		e.mu.Lock()
		e.dictation = st
		e.mu.Unlock()
	}
	fail := func(err error, clicked bool) error {
		if clicked {
			e.cancelDictation()
		}
		state(dictIdle)
		e.page.Unlock()
		return err
	}
	// A draft left in the page would end up in front of the words.
	if err := e.clearComposer(); err != nil {
		return fail(err, false)
	}
	ok, err := e.click(labelDictate, 15*time.Second)
	if err != nil {
		return fail(err, true)
	}
	if !ok {
		return fail(errors.New("ChatGPT shows no Dictate button here"), false)
	}
	ok, err = e.waitButtons(10*time.Second, func(b map[string]bool) bool { return b[labelStopDictation] }, labelStopDictation)
	if err != nil {
		return fail(err, true)
	}
	if !ok {
		return fail(errors.New("ChatGPT did not start listening: is there a microphone?"+micHint), true)
	}
	state(dictOn)
	return nil
}

// DictateStop ends the recording, waits for ChatGPT to write the words into
// the page's composer, and returns them. The composer is left empty, and
// the recording is never left running: when Stop does not work it is
// cancelled (or the page loaded again).
func (e *Engine) DictateStop() (string, error) {
	e.mu.Lock()
	st := e.dictation
	if st == dictOn {
		e.dictation = dictIdle
	}
	e.mu.Unlock()
	switch st {
	case dictStarting:
		return "", errors.New("dictation is still starting")
	case dictIdle:
		return "", errors.New("dictation is not running")
	}
	defer e.page.Unlock()
	ok, err := e.click(labelStopDictation, 2*time.Second)
	if err != nil || !ok {
		e.cancelDictation()
		return "", errors.New("ChatGPT could not stop listening, so the recording was cancelled")
	}
	// The words land once the recording controls are gone; a long recording
	// takes a while to transcribe.
	gone := func(b map[string]bool) bool { return !b[labelStopDictation] && !b[labelCancelDictation] }
	ok, err = e.waitButtons(60*time.Second, gone, labelStopDictation, labelCancelDictation)
	if err != nil || !ok {
		e.cancelDictation()
		return "", errors.New("ChatGPT did not finish writing down the words")
	}
	var text string
	for deadline := time.Now().Add(5 * time.Second); ; {
		if text, err = e.composerText(); err != nil {
			return "", err
		}
		if text != "" || time.Now().After(deadline) {
			break
		}
		time.Sleep(buttonPoll)
	}
	if err := e.clearComposer(); err != nil {
		return "", err
	}
	if text == "" {
		return "", errors.New("ChatGPT heard no words")
	}
	return text, nil
}

// cancelDictation ends a recording for sure, never by loading the page
// again: Cancel dictation, then Dictate must come back; if not, Escape and
// Cancel dictation once more; only when that fails too is the browser
// closed, so no microphone is left on. The composer is emptied.
func (e *Engine) cancelDictation() {
	back := func() bool {
		ok, err := e.waitButtons(voiceEndWait, func(b map[string]bool) bool {
			return b[labelDictate] && !b[labelStopDictation] && !b[labelCancelDictation]
		}, labelDictate, labelStopDictation, labelCancelDictation)
		return err == nil && ok
	}
	e.click(labelCancelDictation, 2*time.Second)
	if !back() {
		pressEscape(e.c)
		e.click(labelCancelDictation, 2*time.Second)
		if !back() {
			logf("dictation did not end on the page; closing the browser")
			shutBrowser()
			return
		}
	}
	e.clearComposer()
}
