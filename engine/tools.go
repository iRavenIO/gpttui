package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The composer's tools menu (measured live 2026-10-12, see
// docs/composer-tools.md). Its button opens only for a real mouse press, so
// the clicks here go through the browser's input, not through a script.

// toolTitles maps gpttui's tool names to the menu item's title line.
var toolTitles = map[string]string{
	"search":   "Web search",
	"research": "Deep research",
	"image":    "Create image",
	"sketch":   "Sketch",
	"think":    "Thinking",
}

// ToolNames are the tools SetTool takes, sorted.
func ToolNames() []string {
	out := make([]string, 0, len(toolTitles))
	for n := range toolTitles {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// SetTool chooses the tool for the next message ("" for none). It is
// picked in the page when the message is sent.
func (e *Engine) SetTool(name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if name != "" {
		if _, ok := toolTitles[name]; !ok {
			return fmt.Errorf("there is no tool %q: %s", name, strings.Join(ToolNames(), ", "))
		}
	}
	e.mu.Lock()
	e.tool = name
	e.mu.Unlock()
	return nil
}

const (
	plusButtonJS  = `(` + formJS + `||document).querySelector('button[aria-label="Add files and more"]')`
	thinkButtonJS = `[...(` + formJS + `||document).querySelectorAll('button')].find(b=>(b.innerText||'').trim()==='Think')`
)

// menuItemJS finds the tools menu item with this title line.
func menuItemJS(title string) string {
	q, _ := json.Marshal(title)
	return `[...document.querySelectorAll('button')].find(b=>!b.closest('form')&&b.getBoundingClientRect().width>0&&(b.innerText||'').trim().split('\n')[0]===` + string(q) + `)`
}

// realClick presses and releases the mouse on the element the expression
// finds, waiting up to wait for it to be there.
func (e *Engine) realClick(find string, wait time.Duration) error {
	js := `(()=>{const b=` + find + `;if(!b||b.disabled||b.getAttribute('aria-disabled')==='true')return '';const r=b.getBoundingClientRect();if(!r.width)return '';return JSON.stringify([r.x+r.width/2,r.y+r.height/2])})()`
	for deadline := time.Now().Add(wait); ; {
		raw, err := e.c.eval(js, 5*time.Second)
		if err != nil {
			return err
		}
		var s string
		var xy [2]float64
		if json.Unmarshal(raw, &s) == nil && s != "" && json.Unmarshal([]byte(s), &xy) == nil {
			for _, ty := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
				if _, err := e.c.call("Input.dispatchMouseEvent", map[string]any{"type": ty, "x": xy[0], "y": xy[1], "button": "left", "clickCount": 1}, 5*time.Second); err != nil {
					return err
				}
				time.Sleep(50 * time.Millisecond)
			}
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("a button of the ChatGPT page is not there")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// thinkPressed says whether the composer's Think switch is on.
func (e *Engine) thinkPressed() (bool, error) {
	raw, err := e.c.eval(`(()=>{const b=`+thinkButtonJS+`;return b?b.getAttribute('aria-pressed'):'none'})()`, 5*time.Second)
	if err != nil {
		return false, err
	}
	switch string(raw) {
	case `"true"`:
		return true, nil
	case `"false"`:
		return false, nil
	}
	return false, errors.New("the ChatGPT page has no Think switch")
}

// pickTool chooses the tool in the page. Thinking is the Think switch;
// the others are items of the "+" menu and leave a token in the message
// box. The message box must be empty when it is called.
func (e *Engine) pickTool(name string) error {
	title, ok := toolTitles[name]
	if !ok {
		return fmt.Errorf("there is no tool %q", name)
	}
	if name == "think" {
		on, err := e.thinkPressed()
		if err != nil || on {
			return err
		}
		if err := e.realClick(thinkButtonJS, 3*time.Second); err != nil {
			return err
		}
		time.Sleep(400 * time.Millisecond)
		if on, err = e.thinkPressed(); err != nil || !on {
			return errors.New("could not turn Think on")
		}
		return nil
	}
	if err := e.realClick(plusButtonJS, 5*time.Second); err != nil {
		return err
	}
	if err := e.realClick(menuItemJS(title), 3*time.Second); err != nil {
		if name == "research" {
			return ErrNoResearch
		}
		return fmt.Errorf("the tools menu has no %q: %w", title, err)
	}
	// the page puts a token for the tool into the message box
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		raw, err := e.c.eval(composerStateJS, 5*time.Second)
		if err != nil {
			return err
		}
		var st struct{ Text int }
		var s string
		if json.Unmarshal(raw, &s) == nil && json.Unmarshal([]byte(s), &st) == nil && st.Text > 0 {
			return nil
		}
	}
	return fmt.Errorf("%s was not chosen: the message box did not change", title)
}
