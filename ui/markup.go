package ui

import (
	"regexp"
	"strings"
)

// ChatGPT's answers carry markup its web app turns into widgets: tags such
// as <FileCite ... />, citation marks in the private-use area (U+E200 ...
// U+E201, parts split by U+E202) and LaTeX. cleanMarkup removes the first
// two; renderMath turns the LaTeX into Unicode. Neither touches fenced
// code or inline code.

var (
	reWidgetTag = regexp.MustCompile(`<[A-Z][A-Za-z0-9]*(?:\s[^<>]*)?/>`)
	reCitation  = regexp.MustCompile("[^]*?")
	rePrivate   = regexp.MustCompile("[-]")
	reBeforeTag = regexp.MustCompile(`(\S)[ \t]+\x00`)

	reDisplayDollar  = regexp.MustCompile(`(?s)\$\$(.+?)\$\$`)
	reDisplayBracket = regexp.MustCompile(`(?s)\\\[(.+?)\\\]`)
	reInlineParen    = regexp.MustCompile(`(?s)\\\((.+?)\\\)`)
	reInlineDollar   = regexp.MustCompile(`\$([^\s$](?:[^$\n]*?[^\s$])?)\$`)
	reMathHint       = regexp.MustCompile(`[\\^_{}=]`)
	reMathLetter     = regexp.MustCompile(`^[A-Za-z]$`)
	reMathExpr       = regexp.MustCompile(`^[A-Za-z0-9 ]*[A-Za-z][A-Za-z0-9 ]*([+\-*/<>][A-Za-z0-9 ]+)+$`)
)

// prepare is an answer ready to show or read: markup gone, math readable.
func prepare(md string) string { return renderMath(cleanMarkup(md)) }

// cleanMarkup removes the widget tags and citation marks.
func cleanMarkup(md string) string {
	if !strings.Contains(md, "<") && !strings.ContainsAny(md, "") && !hasPrivate(md) {
		return md
	}
	return mapProse(md, func(s string) string {
		s = reCitation.ReplaceAllString(s, "\x00")
		s = reWidgetTag.ReplaceAllString(s, "\x00")
		// the spaces before a removed mark go with it
		s = reBeforeTag.ReplaceAllString(s, "$1")
		s = strings.ReplaceAll(s, "\x00", "")
		return rePrivate.ReplaceAllString(s, "")
	})
}

func hasPrivate(s string) bool {
	for _, r := range s {
		if r >= 0xE000 && r <= 0xF8FF {
			return true
		}
	}
	return false
}

// renderMath turns the LaTeX of the prose into Unicode. Display math
// stands on its own line.
func renderMath(md string) string {
	if !strings.ContainsAny(md, `$\`) {
		return md
	}
	return mapProse(md, func(s string) string {
		s = strings.ReplaceAll(s, `\$`, "\x01")
		display := func(sub []string) string { return "\n\n" + latexToUnicode(sub[1]) + "\n\n" }
		s = replaceSub(reDisplayDollar, s, display)
		s = replaceSub(reDisplayBracket, s, display)
		s = replaceSub(reInlineParen, s, func(sub []string) string { return latexToUnicode(sub[1]) })
		s = replaceSub(reInlineDollar, s, func(sub []string) string {
			if !clearlyMath(sub[1]) {
				return sub[0]
			}
			return latexToUnicode(sub[1])
		})
		return strings.ReplaceAll(s, "\x01", "$")
	})
}

// replaceSub replaces each match with f of its submatches.
func replaceSub(re *regexp.Regexp, s string, f func(sub []string) string) string {
	return re.ReplaceAllStringFunc(s, func(m string) string { return f(re.FindStringSubmatch(m)) })
}

// clearlyMath is whether the text between two dollar signs is a formula and
// not two prices: it has a LaTeX mark, is one letter, or is an expression
// of names, numbers and operators with a letter in it.
func clearlyMath(s string) bool {
	return reMathHint.MatchString(s) || reMathLetter.MatchString(s) || reMathExpr.MatchString(s)
}

// mapProse applies f to the prose of md: not to fenced code, and not to
// inline code spans.
func mapProse(md string, f func(string) string) string {
	lines := strings.Split(md, "\n")
	var out []string
	var prose []string
	flush := func() {
		if len(prose) == 0 {
			return
		}
		out = append(out, strings.Split(mapInline(strings.Join(prose, "\n"), f), "\n")...)
		prose = nil
	}
	in, fch, flen := false, byte(0), 0
	for _, l := range lines {
		if !in {
			if _, ch, n, _, ok := fence(l); ok {
				flush()
				in, fch, flen = true, ch, n
				out = append(out, l)
				continue
			}
			prose = append(prose, l)
			continue
		}
		out = append(out, l)
		if _, ch, n, rest, ok := fence(l); ok && ch == fch && n >= flen && rest == "" {
			in = false
		}
	}
	flush()
	return strings.Join(out, "\n")
}

// mapInline applies f to s outside its inline code spans.
func mapInline(s string, f func(string) string) string {
	if !strings.Contains(s, "`") {
		return f(s)
	}
	var b strings.Builder
	rest := s
	for {
		i := strings.IndexByte(rest, '`')
		if i < 0 {
			break
		}
		n := 0
		for i+n < len(rest) && rest[i+n] == '`' {
			n++
		}
		end := closingRun(rest[i+n:], n)
		if end < 0 {
			break
		}
		b.WriteString(f(rest[:i]))
		stop := i + n + end + n
		b.WriteString(rest[i:stop])
		rest = rest[stop:]
	}
	b.WriteString(f(rest))
	return b.String()
}

// closingRun is where the next run of exactly n backticks starts in s, or -1.
func closingRun(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if j-i == n {
			return i
		}
		i = j
	}
	return -1
}
