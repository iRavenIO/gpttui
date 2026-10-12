package ui

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/gpttui/listcache"
)

// Pinning, renaming and deleting conversations. Pins are kept by gpttui
// itself (ChatGPT limits its own to a few); rename and delete change the
// account, so delete asks first.

type renamedMsg struct {
	id, title string
	err       error
}

type deletedMsg struct {
	id  string
	err error
}

// isPinned says the conversation is pinned in ChatGPT or here.
func (m *window) isPinned(c Conversation) bool { return c.Pinned || m.pins[c.ID] }

// sortConvs puts the pinned conversations first, keeping the order within
// each group.
func (m *window) sortConvs() {
	sort.SliceStable(m.convs, func(i, j int) bool {
		return m.isPinned(m.convs[i]) && !m.isPinned(m.convs[j])
	})
}

// target is the conversation a pin, rename or delete is about: the one
// selected in the list when the list has the focus, else the open one.
func (m *window) target() (Conversation, bool) {
	if m.focus == paneList {
		if v := m.visible(); m.listSel < len(v) {
			return m.convs[v[m.listSel]], true
		}
		return Conversation{}, false
	}
	if m.thread.ID != "" && !m.temporary {
		for _, c := range m.convs {
			if c.ID == m.thread.ID {
				return c, true
			}
		}
		return Conversation{ID: m.thread.ID, Title: m.thread.Title}, true
	}
	return Conversation{}, false
}

func (m *window) loadPins() {
	m.pins = map[string]bool{}
	if m.opts.PinPath != "" {
		m.pins = listcache.LoadPins(m.opts.PinPath)
	}
}

// togglePin pins the conversation here, or takes the pin off. A chat
// pinned in ChatGPT itself is unpinned there, not here.
func (m *window) togglePin() tea.Cmd {
	c, ok := m.target()
	if !ok {
		return m.say("Select a conversation first", true)
	}
	if c.Pinned && !m.pins[c.ID] {
		return m.say("This chat is pinned in ChatGPT; unpin it there", true)
	}
	name := firstOf(strings.TrimSpace(c.Title), "New chat")
	m.keepSelection(func() {
		if m.pins[c.ID] {
			delete(m.pins, c.ID)
		} else {
			m.pins[c.ID] = true
		}
		m.sortConvs()
	})
	if m.opts.PinPath != "" {
		if err := listcache.SavePins(m.opts.PinPath, m.pins); err != nil {
			return m.fail(err)
		}
	}
	if m.pins[c.ID] {
		return m.say("Pinned: "+name, false)
	}
	return m.say("Unpinned: "+name, false)
}

// startRename opens the command line with the title to edit.
func (m *window) startRename() tea.Cmd {
	c, ok := m.target()
	if !ok {
		return m.say("Select a conversation first", true)
	}
	m.renameID = c.ID
	m.openCmdline("rename " + strings.TrimSpace(c.Title))
	return nil
}

// rename gives the target conversation a new title in the account.
func (m *window) rename(title string) tea.Cmd {
	title = strings.TrimSpace(strings.Trim(title, `"'`))
	c, ok := m.target()
	if m.renameID != "" { // the key chose the conversation
		c, ok = Conversation{ID: m.renameID}, true
	}
	m.renameID = ""
	if !ok {
		return m.say("Select a conversation first", true)
	}
	if title == "" {
		return m.say(":rename needs the new title", true)
	}
	mg, can := m.b.(Manager)
	if !can {
		return m.say("Renaming is not available", true)
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	id := c.ID
	return tea.Batch(m.say("Renaming…", false), func() tea.Msg {
		return renamedMsg{id: id, title: title, err: mg.Rename(id, title)}
	})
}

func (m *window) renamed(msg renamedMsg) tea.Cmd {
	if msg.err != nil {
		return m.fail(msg.err)
	}
	for i := range m.convs {
		if m.convs[i].ID == msg.id {
			m.convs[i].Title = msg.title
		}
	}
	if m.thread.ID == msg.id {
		m.thread.Title = msg.title
	}
	m.saveCache()
	return m.say("Renamed: "+msg.title, false)
}

// deleteChat asks, then deletes the target conversation from the account.
func (m *window) deleteChat() tea.Cmd {
	c, ok := m.target()
	if !ok {
		return m.say("Select a conversation first", true)
	}
	mg, can := m.b.(Manager)
	if !can {
		return m.say("Deleting is not available", true)
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	id := c.ID
	name := firstOf(strings.TrimSpace(c.Title), "New chat")
	m.ask = &confirm{
		text: fmt.Sprintf("Delete %q from your ChatGPT account? y/n", name),
		no:   "Not deleted",
		yes: func() tea.Cmd {
			return func() tea.Msg { return deletedMsg{id: id, err: mg.Delete(id)} }
		},
	}
	return nil
}

func (m *window) deleted(msg deletedMsg) tea.Cmd {
	if msg.err != nil {
		return m.fail(msg.err)
	}
	m.keepSelection(func() {
		for i, c := range m.convs {
			if c.ID == msg.id {
				m.convs = append(m.convs[:i:i], m.convs[i+1:]...)
				break
			}
		}
	})
	if v := m.visible(); m.listSel >= len(v) {
		m.listSel = max(0, len(v)-1)
	}
	m.saveCache()
	if m.pins[msg.id] {
		delete(m.pins, msg.id)
		if m.opts.PinPath != "" {
			_ = listcache.SavePins(m.opts.PinPath, m.pins)
		}
	}
	if m.thread.ID == msg.id {
		return tea.Batch(m.say("Deleted", false), m.newChat(false))
	}
	return m.say("Deleted", false)
}
