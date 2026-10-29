package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/tuikit/cmdline"
)

// The command line, as in vim: ":" and a command. Tab completes (the
// commands, conversation titles, models, voices, code blocks), up and down
// go through the history.

// commands are the ":" commands with what they take and what they do.
var commands = []struct{ name, args, help string }{
	{"new", "", "a new chat (also n)"},
	{"temp", "", "a new temporary chat, not saved in your history (also t)"},
	{"open", "TITLE", "open the conversation with this title (tab completes)"},
	{"rename", "TITLE", "give the selected (or open) conversation a new title in ChatGPT (also e on the list)"},
	{"pin", "", "pin or unpin the selected (or open) conversation; no limit (also p)"},
	{"delete", "", "delete the selected (or open) conversation from your ChatGPT account; asks first (also D)"},
	{"tool", "[NAME]", "use a ChatGPT tool for the next message: search, research, image, sketch, think; off clears (also +)"},
	{"link", "[N]", "open link N of the selected answer in your browser; alone, open the only one (also O)"},
	{"model", "[SLUG]", "use this model for new chats; alone, list them"},
	{"voice", "[NAME]", "the voice for reading aloud; alone, show it"},
	{"copy", "[N|KIND]", "copy the selected answer, or its block N, or its first KIND (code, table, list, quote, heading, text); a table as cells with :copy table 1 tsv (also y, Ny)"},
	{"image", "[N]", "open the selected answer's picture N (the first) in the viewer (also o)"},
	{"read", "", "read the selected answer aloud; while reading, pause or resume (also r)"},
	{"pause", "", "pause reading aloud (also r)"},
	{"resume", "", "go on reading aloud after a pause (also r)"},
	{"silence", "", "stop reading aloud (also R)"},
	{"seek", "PLACE", "move what is read aloud: +10 or -5 seconds, or to 1:20 (also < and >, 5 s)"},
	{"stop", "", "stop the answer being written (also s)"},
	{"share", "", "make a public link to this conversation and copy it; asks first (also S)"},
	{"unshare", "", "remove the last link made in this window; asks first"},
	{"attach", "PATH...", "attach files to the next message (tab completes; also a)"},
	{"detach", "[N]", "take attached file N off, or all of them"},
	{"dictate", "", "dictate into the composer; again stops (also d, ctrl+d)"},
	{"talk", "", "voice mode: talk with ChatGPT out loud; again ends it (also v)"},
	{"chats", "", "show the chats (also gt, gT)"},
	{"projects", "", "show your projects (also gt, gT)"},
	{"project", "SUBCOMMAND", "work with projects: new, open, rename, instructions, memory, delete, chat, source ..."},
	{"library", "SUBCOMMAND", "work with the Library: search, filter, folder, upload, rename, move, favorite, trash ..."},
	{"rtl", "[MODE]", "how Persian and Arabic are drawn: shape (we join the letters) or off (the terminal does); alone, show it"},
	{"search", "[TEXT]", "filter the conversations by title (also /)"},
	{"reload", "", "load the conversations again"},
	{"help", "", "every key and command (also ?)"},
	{"quit", "", "leave gpttui (also :q, ctrl-c)"},
}

// tools are the page's tools ":tool" can choose.
var tools = []struct{ name, help string }{
	{"search", "Web search: real-time news and info"},
	{"research", "Deep research: a detailed report (long; asks first)"},
	{"image", "Create image"},
	{"sketch", "Sketch: draw and attach an image"},
	{"think", "Thinking: for detailed answers"},
	{"off", "no tool"},
}

// voices are ChatGPT's read aloud voices.
var voices = []string{"arbor", "breeze", "cove", "ember", "juniper", "maple", "sol", "spruce", "vale"}

func (m *window) openCmdline(text string) {
	if m.cmd == nil {
		m.cmd = cmdline.New(m.opts.HistoryPath)
	}
	m.popup = popCmdline
	m.cmd.Open(text, m)
}

func (m *window) cmdlineKey(k tea.KeyMsg) tea.Cmd {
	res, line := m.cmd.Key(k, m)
	if res == cmdline.Editing && (k.String() == "tab" || k.String() == "enter") {
		m.keepFolderOpen()
	}
	switch res {
	case cmdline.Run:
		m.popup = popNone
		return m.execute(line)
	case cmdline.Closed:
		m.popup, m.renameID = popNone, ""
	}
	return nil
}

// Suggest is gpttui's side of the command line (cmdline.Provider).
func (m *window) Suggest(l *cmdline.Line) ([]cmdline.Suggestion, int) {
	word, from, _, fields := l.Word()
	typing := word != ""
	argN := len(fields)
	if typing {
		argN--
	}
	if argN == 0 {
		var opts []cmdline.Suggestion
		for _, c := range commands {
			opts = append(opts, cmdline.Suggestion{Insert: c.name, Label: c.name, Detail: c.help})
		}
		if !typing {
			return nil, from
		}
		return cmdline.Match(opts, word), from
	}
	switch resolveCommand(fields[0]) {
	case "project", "library":
		return m.sectionComplete(resolveCommand(fields[0]), fields[1:argN], word), from
	case "attach", "detach":
		return m.suggestAttach(l, resolveCommand(fields[0]))
	case "open":
		// the whole rest of the line is the title
		before := l.Before()
		start := len([]rune("open")) + 1
		for start < len([]rune(before)) && []rune(before)[start] == ' ' {
			start++
		}
		q := fold(string([]rune(before)[min(start, len([]rune(before))):]))
		var opts []cmdline.Suggestion
		for _, c := range m.convs {
			if c.Archived || c.Title == "" {
				continue
			}
			if q == "" || strings.Contains(fold(c.Title), q) {
				opts = append(opts, cmdline.Suggestion{Insert: c.Title, Label: c.Title, Detail: dateLabel(c.Updated), ID: c.ID})
			}
			if len(opts) == 50 {
				break
			}
		}
		return opts, start
	case "model":
		var opts []cmdline.Suggestion
		for _, md := range m.models {
			opts = append(opts, cmdline.Suggestion{Insert: md.Slug, Label: md.Slug, Detail: md.Title})
		}
		return cmdline.Match(opts, word), from
	case "link":
		return cmdline.Match(m.suggestLinks(word), word), from
	case "tool":
		var opts []cmdline.Suggestion
		for _, t := range tools {
			opts = append(opts, cmdline.Suggestion{Insert: t.name, Label: t.name, Detail: t.help})
		}
		return cmdline.Match(opts, word), from
	case "voice":
		var opts []cmdline.Suggestion
		for _, v := range voices {
			opts = append(opts, cmdline.Suggestion{Insert: v, Label: v})
		}
		return cmdline.Match(opts, word), from
	case "rtl":
		var opts []cmdline.Suggestion
		for _, r := range rtlModes {
			opts = append(opts, cmdline.Suggestion{Insert: r.name, Label: r.name, Detail: r.help})
		}
		return cmdline.Match(opts, word), from
	case "copy":
		msg, ok := m.selected()
		if !ok {
			return nil, from
		}
		var opts []cmdline.Suggestion
		kinds := map[string]bool{}
		for _, b := range copyableBlocks(m.display(msg.Text)) {
			first := strings.SplitN(strings.TrimSpace(b.src), "\n", 2)[0]
			opts = append(opts, cmdline.Suggestion{Insert: strconv.Itoa(b.n), Label: fmt.Sprintf("%d  %s", b.n, b.label()), Detail: first})
			kinds[b.kindName()] = true
		}
		for k := range kinds {
			opts = append(opts, cmdline.Suggestion{Insert: k, Label: k, Detail: "the first " + k + " of the answer; " + k + " 2 the second"})
		}
		return cmdline.Match(opts, word), from
	}
	return nil, from
}

// Hint is the line under the prompt: what the command takes.
func (m *window) Hint(text string) string {
	f := strings.Fields(text)
	if len(f) == 0 {
		return "a command; tab lists them"
	}
	name := resolveCommand(f[0])
	for _, c := range commands {
		if c.name == name {
			return strings.TrimSpace(":"+c.name+" "+c.args) + "  " + c.help
		}
	}
	return ""
}

// resolveCommand turns a short name into the command (q, h, ...).
func resolveCommand(name string) string {
	switch name {
	case "q", "q!", "qa", "exit":
		return "quit"
	case "h":
		return "help"
	case "n":
		return "new"
	case "t", "temporary":
		return "temp"
	case "o", "e":
		return "open"
	case "de":
		return "detach" // delete is spelled out
	case "y":
		return "copy"
	}
	var hits []string
	for _, c := range commands {
		if c.name == name {
			return name
		}
		if strings.HasPrefix(c.name, name) {
			hits = append(hits, c.name)
		}
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return name
}

// parsed is one command line taken apart.
type parsed struct {
	name string
	args []string
	rest string // everything after the name, as typed
}

func parseCommand(line string) (parsed, error) {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ":"))
	args, err := cmdline.SplitArgs(line)
	if err != nil {
		return parsed{}, err
	}
	if len(args) == 0 {
		return parsed{}, fmt.Errorf("no command")
	}
	rest := ""
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		rest = strings.TrimSpace(line[i:])
	}
	return parsed{name: resolveCommand(args[0]), args: args[1:], rest: rest}, nil
}

func (m *window) execute(line string) tea.Cmd {
	p, err := parseCommand(line)
	if err != nil {
		return m.fail(err)
	}
	switch p.name {
	case "chats":
		return m.switchSection(secChats)
	case "projects":
		return m.switchSection(secProjects)
	case "project", "library":
		return m.sectionCommand(p.name, p.args, p.rest)
	case "quit":
		return m.quit()
	case "help":
		m.popup, m.helpTop = popHelp, 0
	case "new":
		return m.newChat(false)
	case "temp":
		return m.newChat(true)
	case "open":
		title := strings.Trim(p.rest, `"'`)
		if title == "" {
			return m.say(":open needs a title; tab lists them", true)
		}
		if m.cmd != nil {
			if id := m.cmd.Picked[title]; id != "" {
				return m.open(id)
			}
		}
		if c, ok := m.findConversation(title); ok {
			return m.open(c.ID)
		}
		return m.say(fmt.Sprintf("No conversation named %q among the loaded ones", title), true)
	case "rename":
		return m.rename(p.rest)
	case "pin":
		return m.togglePin()
	case "delete":
		return m.deleteChat()
	case "model":
		if len(p.args) == 0 {
			return m.setModel("")
		}
		return m.setModel(p.args[0])
	case "link":
		return m.linkCommand(p.args)
	case "tool":
		return m.setTool(p.args)
	case "voice":
		if len(p.args) == 0 {
			return m.say("Voice: "+firstOf(m.voice, "the account's"), false)
		}
		m.voice = strings.ToLower(p.args[0])
		return m.say("Voice: "+m.voice, false)
	case "copy":
		return m.copyCommand(p.args)
	case "image":
		n := 1
		if len(p.args) > 0 {
			var err error
			if n, err = strconv.Atoi(p.args[0]); err != nil || n < 1 {
				return m.say(":image takes the number of a picture, as :image 2", true)
			}
		}
		return m.openImage(n - 1)
	case "read":
		return m.readAloud()
	case "pause":
		return m.pauseSpeaking()
	case "resume":
		if !m.speech.paused {
			return m.say("Nothing is paused", true)
		}
		return m.resumeSpeaking()
	case "silence":
		return m.readStop()
	case "seek":
		if len(p.args) != 1 {
			return m.say(":seek takes a place: +10, -5 or 1:20", true)
		}
		d, abs, ok := parsePlace(p.args[0])
		if !ok {
			return m.say(":seek takes a place: +10, -5 or 1:20", true)
		}
		return m.seek(d, abs)
	case "stop":
		return m.stop()
	case "share":
		return m.share()
	case "unshare":
		return m.unshare()
	case "attach":
		return m.attachFiles(p.args)
	case "detach":
		n := 0
		if len(p.args) > 0 {
			var err error
			if n, err = strconv.Atoi(p.args[0]); err != nil || n < 1 {
				return m.say(":detach takes the number of an attached file, as :detach 2", true)
			}
		}
		return m.detach(n)
	case "dictate":
		return m.dictate()
	case "talk":
		return m.voiceMode()
	case "rtl":
		return m.setRTL(p.args)
	case "search":
		m.focus, m.filter, m.listSel, m.listTop = paneList, p.rest, 0, 0
		m.filtering = p.rest == ""
	case "reload":
		cmd := m.requestList(true)
		if m.loading {
			return cmd
		}
		wait := max(time.Second, m.nextListAt().Sub(m.now())).Round(time.Second)
		return tea.Batch(cmd, m.say(fmt.Sprintf("The list refreshes in %d s: ChatGPT allows it about once a minute", int(wait.Seconds())), false))
	default:
		return m.say(fmt.Sprintf("Unknown command %q; press ? for the list", p.name), true)
	}
	return nil
}

// findConversation is the loaded conversation with this title: the same
// title first, then one that contains it.
func (m *window) findConversation(title string) (Conversation, bool) {
	q := fold(title)
	for _, c := range m.convs {
		if fold(c.Title) == q {
			return c, true
		}
	}
	for _, c := range m.convs {
		if strings.Contains(fold(c.Title), q) {
			return c, true
		}
	}
	return Conversation{}, false
}

// setTool chooses the tool for the next message; alone it shows the tool.
func (m *window) setTool(args []string) tea.Cmd {
	if _, ok := m.b.(Tooler); !ok {
		return m.say("Tools are not available", true)
	}
	if len(args) == 0 {
		if m.tool == "" {
			return m.say("No tool. :tool search, research, image, sketch or think", false)
		}
		return m.say("Tool for the next message: "+m.tool, false)
	}
	if len(args) > 1 {
		return m.say("One tool per message (deep research already searches the web): :tool research", true)
	}
	name := strings.ToLower(args[0])
	if name == "off" || name == "none" {
		m.tool = ""
		return m.say("No tool", false)
	}
	for _, t := range tools {
		if t.name == name && name != "off" {
			m.tool = name
			return m.say("Next message uses: "+t.help, false)
		}
	}
	return m.say(fmt.Sprintf("There is no tool %q; tab lists them", name), true)
}
