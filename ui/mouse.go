package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

func (m *window) mouse(msg tea.MouseMsg) tea.Cmd {
	if m.popup == popHelp {
		switch msg.Button {
		case tea.MouseButtonWheelDown:
			m.helpTop += 3
		case tea.MouseButtonWheelUp:
			m.helpTop = max(0, m.helpTop-3)
		}
		return nil
	}
	if m.popup != popNone {
		return nil
	}
	at := m.hitAt(msg.X, msg.Y)
	if at != nil && at.kind == hitTab && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		return m.switchSection(sectionID(at.index))
	}
	if at != nil && at.kind == hitSearch && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.sec == secChats {
		m.focus, m.filtering = paneList, true
		m.listSel, m.listTop = 0, 0
		return nil
	}
	if m.sec != secChats {
		if s := m.secs[m.sec]; s != nil {
			return s.mouse(msg)
		}
		return nil
	}
	if cmd, ok := m.dragMouse(msg); ok {
		return cmd
	}
	if msg.Action == tea.MouseActionMotion {
		// only the action row reacts to the mouse passing over it
		m.hover = hit{}
		if at != nil && (at.kind == hitAction || at.kind == hitCopy || at.kind == hitLink) {
			m.hover = *at
		}
		return nil
	}
	if at == nil {
		return nil
	}
	inList := at.kind == hitConv || at.kind == hitList
	switch msg.Button {
	case tea.MouseButtonWheelDown, tea.MouseButtonWheelUp:
		d := 3
		if msg.Button == tea.MouseButtonWheelUp {
			d = -3
		}
		if inList {
			m.listTop = max(0, m.listTop+d)
			v := m.visible()
			m.listSel = max(m.listTop, min(m.listSel, m.listTop+m.listRows()-1))
			m.listSel = max(0, min(m.listSel, len(v)-1))
			if d > 0 && m.listTop+m.listRows() >= len(v) {
				return m.moreIfNeeded()
			}
			return nil
		}
		if at.kind == hitMessage || at.kind == hitChat {
			m.scrollChat(d)
		}
		return nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft || m.ask != nil {
		return nil
	}
	if m.filtering {
		m.filtering = false
	}
	if at.kind != hitCopy {
		m.walk.on = false
	}
	m.sel = textSel{}
	switch at.kind {
	case hitCopy:
		m.leaveComposer(paneChat)
		m.msgSel = at.index
		return m.copyBlock(at.act, "")
	case hitConv:
		m.focus, m.listSel = paneList, at.index
		if m.ta.Focused() {
			m.ta.Blur()
		}
		if v := m.visible(); at.index < len(v) {
			return m.open(m.convs[v[at.index]].ID)
		}
	case hitLink:
		m.leaveComposer(paneChat)
		m.msgSel = at.index
		return m.openLink(at.index, at.act)
	case hitList:
		m.leaveComposer(paneList)
	case hitMessage:
		m.leaveComposer(paneChat)
		m.msgSel = at.index
		m.pressChat(msg.X, msg.Y)
	case hitChat:
		m.leaveComposer(paneChat)
		m.pressChat(msg.X, msg.Y)
	case hitAction:
		m.leaveComposer(paneChat)
		return m.doAction(at.index, at.act)
	case hitChip:
		m.removeChip(at.index)
	case hitComposer:
		if !m.talk.on {
			m.focusComposer()
		}
	}
	return nil
}

// hitAt is what the last View placed at x, y: an action wins over its
// row, a row over the panel it is in.
func (m *window) hitAt(x, y int) *hit {
	rank := func(k hitKind) int {
		switch k {
		case hitAction, hitChip, hitCopy, hitLink:
			return 2
		case hitConv, hitMessage:
			return 1
		}
		return 0
	}
	var at *hit
	for i := range m.hits {
		h := &m.hits[i]
		if x < h.x || x >= h.x+h.w || y < h.y || y >= h.y+h.h {
			continue
		}
		if at == nil || rank(h.kind) >= rank(at.kind) {
			at = h
		}
	}
	return at
}
