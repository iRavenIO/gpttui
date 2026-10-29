package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

func (m *window) key(k tea.KeyMsg) tea.Cmd {
	if m.ask != nil {
		// a yes/no question takes the next key, wherever the focus is
		return m.askKey(k)
	}
	if k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste && m.popup == popNone && !m.filtering && m.focus != paneComposer {
		// Keys typed fast arrive as one message ("1y"): take them one by
		// one, as each may change where the next one goes. A question
		// (share's y/n) drops the rest: only a key typed after it answers.
		// Pasted text is never taken as keys.
		var cmds []tea.Cmd
		for _, r := range k.Runes {
			cmds = append(cmds, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: k.Alt}))
			if m.ask != nil {
				break
			}
		}
		return tea.Batch(cmds...)
	}
	switch m.popup {
	case popHelp:
		return m.helpKey(k)
	case popCmdline:
		return m.cmdlineKey(k)
	}
	if m.sec != secChats {
		return m.sectionKey(k)
	}
	if m.talk.on {
		return m.voiceKey(k)
	}
	if m.filtering {
		return m.filterKey(k)
	}
	if m.focus == paneComposer {
		return m.composerKey(k)
	}
	return m.normalKey(k)
}

func (m *window) helpKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc", "q", "?", "enter":
		m.popup = popNone
	case "j", "down":
		m.helpTop++
	case "k", "up":
		m.helpTop = max(0, m.helpTop-1)
	case "ctrl+d", "pgdown", " ":
		m.helpTop += max(1, m.h/2)
	case "ctrl+u", "pgup":
		m.helpTop = max(0, m.helpTop-max(1, m.h/2))
	case "g", "home":
		m.helpTop = 0
	case "G", "end":
		m.helpTop = 1 << 20
	case "ctrl+c":
		return m.quit()
	}
	return nil
}

func (m *window) filterKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc", "ctrl+c":
		m.filtering, m.filter, m.listSel, m.listTop = false, "", 0, 0
	case "enter":
		m.filtering = false
		if v := m.visible(); len(v) > 0 {
			return m.open(m.convs[v[min(m.listSel, len(v)-1)]].ID)
		}
	case "down", "ctrl+n":
		m.moveList(1)
	case "up", "ctrl+p":
		m.moveList(-1)
	case "backspace":
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		} else {
			m.filtering = false
		}
		m.listSel, m.listTop = 0, 0
	case "ctrl+u":
		m.filter, m.listSel, m.listTop = "", 0, 0
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			if k.Type == tea.KeySpace {
				m.filter += " "
			} else {
				m.filter += string(k.Runes)
			}
			m.listSel, m.listTop = 0, 0
		}
	}
	return nil
}

func (m *window) composerKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.leaveComposer(paneChat)
		return nil
	case "tab":
		m.leaveComposer(paneList)
		return nil
	case "shift+tab":
		m.leaveComposer(paneChat)
		return nil
	case "ctrl+d":
		return m.dictate()
	case "pgup":
		return m.page(-1)
	case "pgdown":
		return m.page(1)
	case "ctrl+c":
		switch {
		case m.streaming():
			return m.stop()
		case m.ta.Value() != "":
			m.ta.Reset()
		default:
			m.leaveComposer(paneChat)
		}
		return nil
	}
	if m.streaming() {
		if k.String() == "s" {
			return m.stop()
		}
		return nil // the composer waits for the answer
	}
	if cmd, ok := m.attachKey(k); ok {
		return cmd
	}
	if k.String() == "enter" {
		return m.send()
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(k)
	return cmd
}

// toggleList hides the list so the chat runs the whole width, or shows it
// again. A narrow window shows one pane anyway: there b goes between them.
func (m *window) toggleList() {
	if m.narrow() {
		if m.focus == paneList {
			m.focus = paneChat
		} else {
			m.focus = paneList
		}
		return
	}
	m.listOff = !m.listOff
	if m.listOff {
		m.focus = paneChat
	}
}

func (m *window) normalKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	m.sel = textSel{}
	if m.opts.Log != nil {
		m.opts.Log("key %s (%d messages, selected %d, thread %t)", key, len(m.thread.Messages), m.msgSel, m.thread.ID != "")
	}
	if m.pendG && (key == "t" || key == "T") {
		m.pendG = false
		if key == "T" {
			return m.stepSection(-1)
		}
		return m.stepSection(1)
	}
	if key != "g" {
		defer func() { m.pendG = false }()
	}
	// a count before y: 2y copies code block 2
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' && (key != "0" || m.count > 0) {
		m.count = min(m.count*10+int(key[0]-'0'), 999)
		return nil
	}
	count := m.count
	m.count = 0
	if m.walk.on && key != "]" && key != "[" && key != "y" && key != "enter" && key != "esc" {
		m.walk.on = false
	}
	// going to the list shows it again
	defer func() {
		if m.focus == paneList {
			m.listOff = false
		}
	}()
	switch key {
	case "ctrl+c":
		return m.quit()
	case "q":
		return m.say(quitHint, false)
	case "?":
		m.popup, m.helpTop = popHelp, 0
	case ":":
		m.openCmdline("")
	case "/":
		m.focus, m.filtering = paneList, true
		m.listSel, m.listTop = 0, 0
	case "]":
		return m.walkBlock(1)
	case "[":
		return m.walkBlock(-1)
	case "o":
		return m.openImage(0)
	case "esc":
		if m.walk.on {
			m.walk.on = false
			return nil
		}
		if m.filter != "" {
			m.filter, m.listSel, m.listTop = "", 0, 0
		}
	case "i":
		m.focusComposer()
	case "a":
		m.openCmdline("attach ")
	case "tab":
		if m.focus == paneList {
			m.focus = paneChat
		} else {
			m.focusComposer()
		}
	case "shift+tab":
		if m.focus == paneChat {
			m.focus = paneList
		} else {
			m.focusComposer()
		}
	case "h", "left":
		m.focus = paneList
	case "l", "right":
		m.focus = paneChat
	case "b":
		m.toggleList()
	case "j", "down":
		m.move(max(1, count))
	case "k", "up":
		m.move(-max(1, count))
	case "g":
		if m.pendG {
			m.pendG = false
			m.home()
		} else {
			m.pendG = true
		}
	case "home":
		m.home()
	case "G", "end":
		return m.end()
	case "ctrl+d", "pgdown":
		return m.page(1)
	case "ctrl+u", "pgup":
		return m.page(-1)
	case "ctrl+e":
		m.scrollChat(1)
	case "ctrl+y":
		m.scrollChat(-1)
	case "enter":
		if m.walk.on {
			return m.copyWalked()
		}
		if m.focus == paneList {
			if v := m.visible(); m.listSel < len(v) {
				return m.open(m.convs[v[m.listSel]].ID)
			}
			return nil
		}
		m.focusComposer()
	case "n":
		return m.newChat(false)
	case "O":
		if links := m.linksOf(m.msgSel); len(links) > 1 {
			m.openCmdline("link ")
			return nil
		}
		return m.linkCommand(nil)
	case "+":
		m.openCmdline("tool ")
	case "p":
		return m.togglePin()
	case "e":
		return m.startRename()
	case "D":
		return m.deleteChat()
	case "t":
		return m.newChat(true)
	case "y":
		if count > 0 {
			return m.copyBlock(count, "")
		}
		if m.walk.on {
			return m.copyWalked()
		}
		return m.copyAnswer()
	case "Y":
		return m.copyLastCode()
	case "r":
		return m.readAloud()
	case "R":
		return m.readStop()
	case "<":
		return m.seek(-seekStep, false)
	case ">":
		return m.seek(seekStep, false)
	case "s":
		return m.stop()
	case "S":
		return m.share()
	case "d":
		return m.dictate()
	case "v":
		return m.voiceMode()
	}
	return nil
}

// quitHint answers a q alone: gpttui closes only by :q (or ctrl-c), so a
// slip of the hand does not close it.
const quitHint = "To close gpttui type :q"

func (m *window) quit() tea.Cmd {
	m.stopSpeaking()
	m.pics.cleanup() // while the alternate screen is still on
	return tea.Quit
}

// move goes d rows in the list or d messages in the chat.
func (m *window) move(d int) tea.Cmd {
	if m.focus == paneList {
		return m.moveList(d)
	}
	n := len(m.thread.Messages)
	if n == 0 {
		return nil
	}
	switch {
	case m.msgSel < 0:
		m.msgSel = n - 1
	case m.offScreen() && m.topMsg >= 0:
		// the reader scrolled away from the selected message: carry on from
		// what they are looking at instead of pulling the view back to it
		if d < 0 {
			m.msgSel = m.topMsg
		} else {
			m.msgSel = m.botMsg
		}
	case m.selLast >= 0 && ((d > 0 && m.selLast >= m.scroll+m.selArea) || (d < 0 && m.selFirst-1 < m.scroll)):
		// the selected message runs past the screen: scroll through it
		// line by line before moving on to the next one
		m.scrollChat(d)
		return nil
	default:
		m.msgSel = max(0, min(n-1, m.msgSel+d))
	}
	m.follow = false
	m.reveal = revealDown
	if d < 0 {
		m.reveal = revealUp
	}
	return nil
}

// offScreen says whether no part of the selected message is in view, as the
// chat was last drawn.
func (m *window) offScreen() bool {
	if m.selFirst < 0 || m.selArea <= 0 {
		return false
	}
	return m.selLast < m.scroll || m.selFirst >= m.scroll+m.selArea
}

func (m *window) moveList(d int) tea.Cmd {
	v := m.visible()
	if len(v) == 0 {
		return m.moreIfNeeded()
	}
	m.listSel = max(0, min(len(v)-1, m.listSel+d))
	return m.moreIfNeeded()
}

// moreIfNeeded loads the next page when the selection reaches the end.
func (m *window) moreIfNeeded() tea.Cmd {
	v := m.visible()
	if m.loading || !m.more || m.listSel < len(v)-1-3 {
		return nil
	}
	return m.requestList(false)
}

func (m *window) home() {
	if m.focus == paneList {
		m.listSel, m.listTop = 0, 0
		return
	}
	if len(m.thread.Messages) > 0 {
		m.msgSel, m.scroll, m.follow = 0, 0, false
	}
}

func (m *window) end() tea.Cmd {
	if m.focus == paneList {
		if v := m.visible(); len(v) > 0 {
			m.listSel = len(v) - 1
		}
		return m.moreIfNeeded()
	}
	m.msgSel = len(m.thread.Messages) - 1
	m.follow = true
	return nil
}

func (m *window) page(d int) tea.Cmd {
	if m.focus == paneList {
		return m.moveList(d * max(1, m.listRows()/2))
	}
	m.scrollChat(d * max(1, m.chatRows()/2))
	return nil
}

func (m *window) scrollChat(d int) {
	m.scroll = max(0, m.scroll+d)
	m.follow = false
	m.reveal = revealNone
}
