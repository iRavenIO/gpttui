package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"regexp"
	"strings"
)

// ChatGPT's newer answers carry tags its web app turns into widgets:
//
//	<Cite refs={["turn3search1"]}/>   a source: the site, clickable
//	<Entity value="Go" category=... disambig=.../>   a named thing
//	<AsyncImage query="..."/>          a picture the web app searches for
//	<box> <row> <text> <divider/> <icon/>   a card layout
//
// renderWidgets turns them into markdown the chat can draw: sources become
// "↗ site" links, entities their name in bold, a bordered box a quoted
// card, a row its columns side by side, small or grey text italic. Code is
// left alone, and a tag it does not know stays as it is.

var (
	reWidgetToken = regexp.MustCompile(`<(/?)([A-Za-z][A-Za-z0-9]*)((?:\s+[^<>]*?)?)(/?)>`)
	reWidgetAttr  = regexp.MustCompile(`([A-Za-z][A-Za-z0-9-]*)(?:=(?:"([^"]*)"|\{(.*?)\}))?`)
	reRefName     = regexp.MustCompile(`"([^"]+)"`)
	reRefID       = regexp.MustCompile(`"(turn[0-9]+[a-z_]+[0-9]+)"`)
	reIndent      = regexp.MustCompile(`\n[ \t]+`)
	reManyBlank   = regexp.MustCompile(`\n{3,}`)
)

// widgetTags are the tags renderWidgets takes; a tag with a name here that
// closes itself stands alone, the others hold what is inside.
var widgetTags = map[string]bool{
	"box": false, "row": false, "text": false,
	"divider": true, "icon": true, "Entity": true, "Cite": true, "AsyncImage": true,
}

type wnode struct {
	tag   string // "" for text
	text  string
	attrs map[string]string
	kids  []*wnode
}

func (n *wnode) has(attr string) bool { _, ok := n.attrs[attr]; return ok }

// parseWidgets reads s into a tree. Tags it does not know are text.
func parseWidgets(s string) *wnode {
	root := &wnode{tag: "root"}
	stack := []*wnode{root}
	top := func() *wnode { return stack[len(stack)-1] }
	add := func(n *wnode) { top().kids = append(top().kids, n) }
	text := func(t string) {
		if t != "" {
			add(&wnode{text: t})
		}
	}
	last := 0
	for _, loc := range reWidgetToken.FindAllStringSubmatchIndex(s, -1) {
		closing, name, attrs, selfClose := s[loc[2]:loc[3]], s[loc[4]:loc[5]], s[loc[6]:loc[7]], s[loc[8]:loc[9]] == "/"
		alone, known := widgetTags[name]
		if !known {
			continue // stays in the text
		}
		text(s[last:loc[0]])
		last = loc[1]
		switch {
		case closing == "/":
			// close the nearest open tag of this name; a stray one is dropped
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].tag == name {
					stack = stack[:i]
					break
				}
			}
		case alone || selfClose:
			add(&wnode{tag: name, attrs: parseAttrs(attrs)})
		default:
			n := &wnode{tag: name, attrs: parseAttrs(attrs)}
			add(n)
			stack = append(stack, n)
		}
	}
	text(s[last:])
	return root
}

func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range reWidgetAttr.FindAllStringSubmatch(s, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		out[m[1]] = v
	}
	return out
}

// widgetCtx is what rendering needs besides the tree.
type widgetCtx struct {
	sources map[string]Source
	speech  bool // for reading aloud: no chips, no cards
	quoted  bool // inside a quoted card already
	depth   int  // tags this is inside
}

// renderWidgets is md with its widget tags turned into markdown. sources
// resolve the <Cite> tags; with none they vanish.
func renderWidgets(md string, sources map[string]Source, speech bool) string {
	if !strings.Contains(md, "<") {
		return md
	}
	md = dropPartialTag(md)
	return mapProse(md, func(s string) string {
		if !strings.Contains(s, "<") {
			return s
		}
		root := parseWidgets(s)
		out := (&widgetCtx{sources: sources, speech: speech}).render(root)
		return reManyBlank.ReplaceAllString(out, "\n\n")
	})
}

func (c *widgetCtx) kids(n *wnode) string {
	in := *c
	if n.tag != "root" {
		in.depth++
	}
	var b strings.Builder
	for _, k := range n.kids {
		b.WriteString(in.render(k))
	}
	return b.String()
}

func block(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return "\n\n" + s + "\n\n"
}

func (c *widgetCtx) render(n *wnode) string {
	switch n.tag {
	case "":
		if c.depth > 0 {
			// the model indents what is inside a tag; four spaces would
			// make it code
			return reIndent.ReplaceAllString(n.text, "\n")
		}
		return n.text
	case "root":
		return c.kids(n)
	case "Entity":
		// the name alone: it often stands inside bold text already
		return strings.TrimSpace(n.attrs["value"])
	case "Cite":
		return c.cite(n)
	case "AsyncImage", "icon":
		return ""
	case "divider":
		if c.speech {
			return ""
		}
		return "\n\n---\n\n"
	case "text":
		inner := strings.TrimSpace(c.kids(n))
		if inner == "" {
			return ""
		}
		quiet := n.attrs["color"] == "secondary" || n.attrs["color"] == "subtle" || n.attrs["size"] == "xs" || n.attrs["size"] == "sm"
		if quiet && !c.speech && !strings.ContainsAny(inner, "*`\n") {
			inner = "*" + inner + "*"
		}
		return block(inner)
	case "row":
		var cols []string
		oneLine := true
		in := *c
		in.depth++
		for _, k := range n.kids {
			t := strings.TrimSpace(in.render(k))
			if t == "" {
				continue
			}
			oneLine = oneLine && !strings.Contains(t, "\n")
			cols = append(cols, t)
		}
		if oneLine && len(cols) > 1 {
			return block(strings.Join(cols, "  │  "))
		}
		return block(strings.Join(cols, "\n\n"))
	case "box":
		cc := c
		card := (n.has("border") || n.has("background")) && !c.quoted && !c.speech
		if card {
			inner := *c
			inner.quoted = true
			cc = &inner
		}
		text := strings.TrimSpace(cc.kids(n))
		if text == "" {
			return ""
		}
		if card {
			return block(quote(text))
		}
		return block(text)
	}
	return ""
}

// quote makes every line of s a quote line; a run of empty lines is one.
func quote(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			if len(out) > 0 && out[len(out)-1] != ">" {
				out = append(out, ">")
			}
			continue
		}
		out = append(out, "> "+l)
	}
	return strings.Join(out, "\n")
}

// cite is the chips of a <Cite>: one "↗ site" link per distinct page.
func (c *widgetCtx) cite(n *wnode) string {
	if c.speech {
		return ""
	}
	seen := map[string]bool{}
	var chips []string
	for _, m := range reRefName.FindAllStringSubmatch(n.attrs["refs"], -1) {
		src, ok := c.sources[m[1]]
		if !ok || src.URL == "" || seen[src.URL] {
			continue
		}
		seen[src.URL] = true
		name := strings.TrimPrefix(strings.ToLower(src.Domain), "www.")
		if name == "" {
			name = shortURL(src.URL)
		}
		chips = append(chips, "["+"↗ "+name+"]("+src.URL+")")
	}
	if len(chips) == 0 {
		return ""
	}
	return " " + strings.Join(chips, " ")
}

// display is the text of an answer as it is shown: its widget tags turned
// into markdown (see renderWidgets).
func (m *window) display(text string) string {
	if !strings.Contains(text, "<") {
		return text
	}
	if v, ok := m.dispMemo[text]; ok {
		return v
	}
	if len(m.dispMemo) > 300 {
		m.dispMemo = nil
	}
	if m.dispMemo == nil {
		m.dispMemo = map[string]string{}
	}
	v := renderWidgets(text, m.sources, false)
	m.dispMemo[text] = v
	return v
}

// setSources replaces the pages the answers cite and drops what was made
// from the old ones.
func (m *window) setSources(src map[string]Source) {
	m.sources, m.linkMemo, m.dispMemo = src, nil, nil
}

type sourcesMsg struct {
	id  string
	src map[string]Source
	err error
}

// fetchSources reads the sources of the open chat once its answer is
// complete, when an answer has citation tags that cannot be resolved yet.
func (m *window) fetchSources() tea.Cmd {
	if !m.wantSrc || m.streaming() {
		return nil
	}
	m.wantSrc = false
	sr, ok := m.b.(Sourcer)
	id := m.thread.ID
	if !ok || id == "" || m.temporary {
		return nil
	}
	need := false
	for _, msg := range m.thread.Messages {
		if msg.Role != "assistant" {
			continue
		}
		for _, mt := range reRefID.FindAllStringSubmatch(msg.Text, -1) {
			if _, have := m.sources[mt[1]]; !have && strings.Contains(msg.Text, "<Cite") {
				need = true
			}
		}
	}
	if !need {
		return nil
	}
	return func() tea.Msg {
		src, err := sr.Sources(id)
		return sourcesMsg{id: id, src: src, err: err}
	}
}

func (m *window) sourcesLoaded(msg sourcesMsg) {
	if msg.err != nil || msg.id != m.thread.ID || len(msg.src) == 0 {
		if msg.err != nil && m.opts.Log != nil {
			m.opts.Log("no sources for the chat: %v", msg.err)
		}
		return
	}
	merged := map[string]Source{}
	for k, v := range m.sources {
		merged[k] = v
	}
	for k, v := range msg.src {
		merged[k] = v
	}
	m.setSources(merged)
}

// dropPartialTag cuts a widget tag that is still being written off the end
// of md, so a streaming answer never shows half a tag.
func dropPartialTag(md string) string {
	i := strings.LastIndexByte(md, '<')
	if i < 0 || strings.ContainsRune(md[i:], '>') {
		return md
	}
	name := strings.TrimPrefix(md[i+1:], "/")
	if j := strings.IndexAny(name, " \t\n"); j >= 0 {
		name = name[:j]
	}
	if name == "" && md[i+1:] != "" && md[i+1:] != "/" {
		return md // "a < b": a space after the sign is no tag
	}
	for tag := range widgetTags {
		if strings.HasPrefix(tag, name) {
			return md[:i]
		}
	}
	return md
}
