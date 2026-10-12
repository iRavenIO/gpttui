package ui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ChatGPT's interactive cards are written in a small template language:
// {@body const roadmap = [...]} declares data, {#each} / {#if} loop over it,
// and <badge> / <checkbox> are the parts. A terminal cannot run it, so the
// data is shown as a plain list and the template lines around it go.

var (
	reWritingOpen  = regexp.MustCompile(`<WritingBlock(?:\s[^<>]*)?>`)
	reDataDecl     = regexp.MustCompile(`(?s)^\{@\w+\s+const\s+(\w+)\s*=\s*(.*)\}\s*$`)
	reBareKey      = regexp.MustCompile(`([{,]\s*)([A-Za-z_][A-Za-z0-9_]*)\s*:`)
	reTemplateMark = regexp.MustCompile(`\{[#/:@]|\{[A-Za-z_][A-Za-z0-9_.]*[.(\[]`)
)

// cleanDSL turns the template cards of md into plain markdown. Fenced code
// is left alone.
func cleanDSL(md string) string {
	if !strings.Contains(md, "{@") && !strings.Contains(md, "<WritingBlock") {
		return md
	}
	md = reWritingOpen.ReplaceAllString(md, "\n\n---\n*Document:*\n\n")
	md = strings.ReplaceAll(md, "</WritingBlock>", "\n\n---\n\n")
	if !strings.Contains(md, "{@") {
		return md
	}
	lines := strings.Split(md, "\n")
	var out, lists []string
	inCode, fch, flen := false, byte(0), 0
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if inCode {
			out = append(out, l)
			if _, ch, n, rest, ok := fence(l); ok && ch == fch && n >= flen && rest == "" {
				inCode = false
			}
			continue
		}
		if _, ch, n, _, ok := fence(l); ok {
			inCode, fch, flen = true, ch, n
			out = append(out, l)
			continue
		}
		if strings.HasPrefix(l, "{@") {
			decl, next := l, i
			for braceDepth(decl) > 0 && next+1 < len(lines) {
				next++
				decl += "\n" + lines[next]
			}
			i = next
			if m := reDataDecl.FindStringSubmatch(decl); m != nil {
				if s := dataList(m[2]); s != "" {
					lists = append(lists, s)
				}
			}
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(l, " "), ">") {
			j := i
			for j+1 < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[j+1], " "), ">") {
				j++
			}
			block := strings.Join(lines[i:j+1], "\n")
			if reTemplateMark.MatchString(block) {
				// the card is a template: its data stands in its place
				if len(lists) > 0 {
					out = append(out, strings.Join(lists, "\n\n"))
					lists = nil
				}
				i = j
				continue
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// braceDepth is how many { are still open in s (quoted text aside).
func braceDepth(s string) int {
	depth, quote := 0, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{':
			depth++
		case c == '}':
			depth--
		}
	}
	return depth
}

// dataList reads a JavaScript array or object literal and shows it as a
// nested markdown list; "" when it is not plain data.
func dataList(lit string) string {
	lit = strings.TrimSpace(lit)
	var v any
	if json.Unmarshal([]byte(reBareKey.ReplaceAllString(lit, `$1"$2":`)), &v) != nil {
		return ""
	}
	var b strings.Builder
	writeData(&b, v, 0)
	return strings.TrimRight(b.String(), "\n")
}

func writeData(b *strings.Builder, v any, depth int) {
	pad := strings.Repeat("  ", depth)
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			switch e := it.(type) {
			case map[string]any:
				head, rest := dataHead(e)
				fmt.Fprintf(b, "%s- %s\n", pad, head)
				for _, k := range rest {
					writeData(b, e[k], depth+1)
				}
			case []any:
				writeData(b, e, depth+1)
			default:
				fmt.Fprintf(b, "%s- %v\n", pad, e)
			}
		}
	case map[string]any:
		head, rest := dataHead(x)
		fmt.Fprintf(b, "%s- %s\n", pad, head)
		for _, k := range rest {
			writeData(b, x[k], depth+1)
		}
	default:
		fmt.Fprintf(b, "%s- %v\n", pad, x)
	}
}

// dataHead joins an object's text values into one line and returns the
// keys left over (lists and objects), in a stable order.
func dataHead(m map[string]any) (string, []string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts, rest []string
	for _, k := range keys {
		switch m[k].(type) {
		case []any, map[string]any:
			rest = append(rest, k)
		default:
			parts = append(parts, fmt.Sprint(m[k]))
		}
	}
	return strings.Join(parts, " — "), rest
}
