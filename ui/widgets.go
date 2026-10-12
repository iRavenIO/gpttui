package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"regexp"
	"strconv"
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
	reRefName   = regexp.MustCompile(`"([^"]+)"`)
	reRefID     = regexp.MustCompile(`"(turn[0-9]+[a-z_]+[0-9]+)"`)
	reIndent    = regexp.MustCompile(`\n[ \t]+`)
	reManyBlank = regexp.MustCompile(`\n{3,}`)
)

// widgetTags are the tags renderWidgets takes. true: the tag stands alone;
// false: it holds what is inside, up to its closing tag.
var widgetTags = map[string]bool{
	"box": false, "row": false, "text": false, "title": false,
	"grid": false, "grid-item": false, "radio-group": false, "radio": false,
	"button": false, "CodeBlock": false,
	"badge": false, "checkbox": false,
	"divider": true, "icon": true, "Entity": true, "Cite": true, "AsyncImage": true, "Chart": true,
}

type wnode struct {
	tag   string // "" for text
	text  string
	attrs map[string]string
	kids  []*wnode
}

func (n *wnode) has(attr string) bool { _, ok := n.attrs[attr]; return ok }

// wtok is one widget tag found in a text.
type wtok struct {
	start, end int // where it sits in the text
	name       string
	closing    bool
	self       bool // written <name ... />
	attrs      string
}

// scanTag reads a widget tag that starts at s[i] == '<'. Attribute values
// may be {code} with quotes and > inside, so the end is found by walking
// the text, not by a pattern. ok is false when it is no known tag; partial
// is true when the text ends inside a known tag.
func scanTag(s string, i int) (t wtok, ok, partial bool) {
	j := i + 1
	if j < len(s) && s[j] == '/' {
		t.closing = true
		j++
	}
	k := j
	for k < len(s) && (s[k] >= 'a' && s[k] <= 'z' || s[k] >= 'A' && s[k] <= 'Z' || s[k] >= '0' && s[k] <= '9' || s[k] == '-') {
		k++
	}
	t.name = s[j:k]
	if t.name == "" && k >= len(s) {
		return t, false, true // the text ends at "<" or "</"
	}
	if t.name == "" || !(t.name[0] >= 'a' && t.name[0] <= 'z' || t.name[0] >= 'A' && t.name[0] <= 'Z') {
		return t, false, false
	}
	if _, known := widgetTags[t.name]; !known {
		if k >= len(s) { // the name may still be growing: <Ci
			for tag := range widgetTags {
				if strings.HasPrefix(tag, t.name) {
					return t, false, true
				}
			}
		}
		return t, false, false
	}
	if k < len(s) && s[k] != ' ' && s[k] != '\t' && s[k] != '\n' && s[k] != '>' && s[k] != '/' {
		return t, false, false // <box2, not a tag
	}
	depth := 0
	var quote byte
	for p := k; p < len(s); p++ {
		c := s[p]
		switch {
		case quote != 0:
			if c == '\\' && p+1 < len(s) {
				p++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || (depth > 0 && (c == '\'' || c == '`')):
			quote = c
		case c == '{':
			depth++
		case c == '}':
			if depth > 0 {
				depth--
			}
		case c == '>' && depth == 0:
			attrs := s[k:p]
			if strings.HasSuffix(strings.TrimSpace(attrs), "/") {
				t.self = true
				attrs = strings.TrimSuffix(strings.TrimSpace(attrs), "/")
			}
			t.attrs, t.start, t.end = attrs, i, p+1
			return t, true, false
		case c == '<' && depth == 0 && quote == 0:
			return t, false, false // a new tag starts: this one was never closed
		}
	}
	return t, false, true
}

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
	for i := 0; i < len(s); {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		t, ok, _ := scanTag(s, i)
		if !ok {
			i++
			continue
		}
		text(s[last:i])
		last = t.end
		i = t.end
		alone := widgetTags[t.name]
		switch {
		case t.closing:
			for k := len(stack) - 1; k > 0; k-- {
				if stack[k].tag == t.name {
					stack = stack[:k]
					break
				}
			}
		case alone || t.self:
			add(&wnode{tag: t.name, attrs: parseAttrs(t.attrs)})
		case t.name == "CodeBlock":
			// its content is code, not tags
			n := &wnode{tag: t.name, attrs: parseAttrs(t.attrs)}
			end := strings.Index(s[t.end:], "</CodeBlock>")
			body := s[t.end:]
			if end >= 0 {
				body = s[t.end : t.end+end]
				i = t.end + end + len("</CodeBlock>")
			} else {
				i = len(s)
			}
			last = i
			n.kids = []*wnode{{text: body}}
			add(n)
		default:
			n := &wnode{tag: t.name, attrs: parseAttrs(t.attrs)}
			add(n)
			stack = append(stack, n)
		}
	}
	text(s[last:])
	return root
}

// parseAttrs reads name, name="text", name='text' and name={code} (braces
// may nest); a name alone is true.
func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
			i++
		}
		st := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' {
			i++
		}
		name := s[st:i]
		if name == "" {
			break
		}
		if i >= len(s) || s[i] != '=' {
			out[name] = ""
			continue
		}
		i++
		if i >= len(s) {
			out[name] = ""
			break
		}
		switch s[i] {
		case '"', '\'':
			q := s[i]
			j := i + 1
			for j < len(s) && s[j] != q {
				j++
			}
			out[name] = s[i+1 : min(j, len(s))]
			i = j + 1
		case '{':
			depth, j := 0, i
			var quote byte
			for ; j < len(s); j++ {
				c := s[j]
				if quote != 0 {
					if c == '\\' {
						j++
					} else if c == quote {
						quote = 0
					}
					continue
				}
				if c == '"' || c == '\'' || c == '`' {
					quote = c
				} else if c == '{' {
					depth++
				} else if c == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			out[name] = s[i+1 : min(j, len(s))]
			i = j + 1
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '\n' {
				j++
			}
			out[name] = s[i:j]
			i = j
		}
	}
	return out
}

// widgetCtx is what rendering needs besides the tree.
type widgetCtx struct {
	sources map[string]Source
	speech  bool              // for reading aloud: no chips, no cards
	quoted  bool              // inside a quoted card already
	state   map[string]string // useState defaults: the choice a radio group starts on
	depth   int               // tags this is inside
}

// renderWidgets is md with its widget tags turned into markdown. sources
// resolve the <Cite> tags; with none they vanish.
func renderWidgets(md string, sources map[string]Source, speech bool) string {
	if !strings.Contains(md, "<") && !strings.Contains(md, "{@") {
		return md
	}
	md = dropPartialTag(md)
	state := stateDefaults(md)
	return renderMermaid(cleanDSL(mapProse(md, func(s string) string {
		if !strings.Contains(s, "<") {
			return s
		}
		root := parseWidgets(s)
		out := (&widgetCtx{sources: sources, speech: speech, state: state}).render(root)
		return reManyBlank.ReplaceAllString(out, "\n\n")
	})))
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
	case "badge":
		if t := strings.TrimSpace(c.kids(n)); t != "" {
			return "`" + t + "`"
		}
		return ""
	case "checkbox":
		if t := strings.TrimSpace(c.kids(n)); t != "" {
			return block("☐ " + t)
		}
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
		strong := n.attrs["weight"] == "medium" || n.attrs["weight"] == "semibold" || n.attrs["weight"] == "bold"
		if !c.speech && !strings.ContainsAny(inner, "*`\n") {
			switch {
			case strong:
				inner = "**" + inner + "**"
			case quiet:
				inner = "*" + inner + "*"
			}
		}
		return block(inner)
	case "title":
		inner := strings.TrimSpace(c.kids(n))
		if inner == "" {
			return ""
		}
		if c.speech {
			return block(inner)
		}
		switch n.attrs["size"] {
		case "lg", "xl", "2xl":
			return block("## " + inner)
		case "sm", "xs":
			return block("**" + inner + "**")
		}
		return block("### " + inner)
	case "grid":
		return c.grid(n)
	case "grid-item":
		return block(c.kids(n))
	case "radio-group":
		in := *c
		in.depth++
		chosen := c.resolve(n.attrs["value"])
		var lines []string
		for _, k := range n.kids {
			if k.tag == "radio" {
				if t := strings.TrimSpace(in.render(&wnode{tag: "root", kids: k.kids})); t != "" {
					mark := "○ "
					if chosen != "" && c.resolve(k.attrs["value"]) == chosen {
						mark = "● "
					}
					lines = append(lines, mark+t)
				}
			}
		}
		return block(strings.Join(lines, "  \n"))
	case "radio":
		if t := strings.TrimSpace(c.kids(n)); t != "" {
			return block("○ " + t)
		}
		return ""
	case "button":
		if c.speech {
			return ""
		}
		label := strings.TrimSpace(strings.ReplaceAll(c.kids(n), "`", ""))
		if label == "" {
			return ""
		}
		return block("`[ " + label + " ]`")
	case "CodeBlock":
		if c.speech || len(n.kids) == 0 {
			return ""
		}
		return block(fenced(n.attrs["language"], n.kids[0].text))
	case "Chart":
		if c.speech {
			return ""
		}
		return chartMarkdown(n.attrs["content"])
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
		if card && !hasBlockMarkup(text) { // a table or code inside a quote would not be drawn as one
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
	for i := 0; i < len(md); {
		lt := strings.IndexByte(md[i:], '<')
		if lt < 0 {
			return md
		}
		i += lt
		t, ok, partial := scanTag(md, i)
		switch {
		case ok:
			i = t.end
		case partial:
			if rest := md[i+1:]; rest == "" || rest[0] != ' ' { // "a < b" is no tag
				return md[:i]
			}
			i++
		default:
			i++
		}
	}
	return md
}

var reTableRow = regexp.MustCompile(`(?m)^\s*\|.*\|\s*$`)

// hasBlockMarkup says md holds a fenced block or a table.
func hasBlockMarkup(md string) bool {
	return strings.Contains(md, "```") || strings.Contains(md, "~~~") || reTableRow.MatchString(md)
}

// fenced is code as a fenced block: the indentation it was written with
// goes, and the fence is longer than any run of backticks inside.
func fenced(lang, code string) string {
	lines := strings.Split(strings.Trim(code, "\n"), "\n")
	indent := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if indent < 0 || n < indent {
			indent = n
		}
	}
	for i, l := range lines {
		if len(l) >= max(indent, 0) {
			lines[i] = strings.TrimRight(l[max(indent, 0):], " \t")
		} else {
			lines[i] = strings.TrimSpace(l)
		}
	}
	fence := "```"
	for strings.Contains(code, fence) {
		fence += "`"
	}
	return fence + strings.TrimSpace(lang) + "\n" + strings.Join(lines, "\n") + "\n" + fence
}

var (
	reUseState = regexp.MustCompile(`\{@\w+\s+const\s+\[\s*(\w+)\s*,\s*\w+\s*\]\s*=\s*\w+\.useState\(\s*(?:"([^"]*)"|'([^']*)'|([\w.-]+))?\s*\)\s*\}`)
	reIdent    = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

// stateDefaults reads the useState defaults a card starts with:
// {@body const [kind,setKind] = DIL.useState("football")} gives kind=football.
func stateDefaults(md string) map[string]string {
	if !strings.Contains(md, "useState") {
		return nil
	}
	out := map[string]string{}
	for _, m := range reUseState.FindAllStringSubmatch(md, -1) {
		out[m[1]] = m[2] + m[3] + m[4]
	}
	return out
}

// resolve is an attribute value: a state name gives its default, anything
// else is the text itself.
func (c *widgetCtx) resolve(v string) string {
	v = strings.TrimSpace(v)
	if reIdent.MatchString(v) {
		if d, ok := c.state[v]; ok {
			return d
		}
	}
	return v
}

// grid lays its items out in columns as a table, each cell on one line;
// with block content inside or one column it stays a list of blocks.
func (c *widgetCtx) grid(n *wnode) string {
	cols, _ := strconv.Atoi(strings.TrimSpace(n.attrs["columns"]))
	var cells []string
	in := *c
	in.quoted = true // a card in a cell is no quote
	for _, k := range n.kids {
		if k.tag != "grid-item" {
			continue
		}
		t := strings.TrimSpace(in.kids(k))
		if t == "" {
			continue
		}
		if hasBlockMarkup(t) || strings.Contains(t, "\n- ") {
			return block(c.kids(n))
		}
		t = strings.Join(strings.Fields(strings.NewReplacer("\n\n", " · ", "\n", " ", "|", "\\|").Replace(t)), " ")
		cells = append(cells, t)
	}
	if cols < 2 || len(cells) < 2 || c.speech {
		return block(c.kids(n))
	}
	cols = min(cols, len(cells))
	var b strings.Builder
	for i := 0; i < len(cells); i += cols {
		row := make([]string, cols)
		copy(row, cells[i:min(i+cols, len(cells))])
		b.WriteString("| " + strings.Join(row, " | ") + " |\n")
		if i == 0 {
			b.WriteString("|" + strings.Repeat("---|", cols) + "\n")
		}
	}
	return block(b.String())
}
