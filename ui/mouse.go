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
	// a row wins over the panel it is in
	var at *hit
	for i := range m.hits {
		h := &m.hits[i]
		if msg.X < h.x || msg.X >= h.x+h.w || msg.Y < h.y || msg.Y >= h.y+h.h {
			continue
		}
		if at == nil || h.kind == hitConv || h.kind == hitMessage {
			at = h
		}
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
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return nil
	}
	if m.filtering {
		m.filtering = false
	}
	switch at.kind {
	case hitConv:
		m.focus, m.listSel = paneList, at.index
		if m.ta.Focused() {
			m.ta.Blur()
		}
		if v := m.visible(); at.index < len(v) {
			return m.open(m.convs[v[at.index]].ID)
		}
	case hitList:
		m.leaveComposer(paneList)
	case hitMessage:
		m.leaveComposer(paneChat)
		m.msgSel = at.index
	case hitChat:
		m.leaveComposer(paneChat)
	case hitComposer:
		m.focusComposer()
	}
	return nil
}
