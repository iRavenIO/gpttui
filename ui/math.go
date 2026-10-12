package ui

import (
	"regexp"
	"strings"
	"unicode"
)

// LaTeX as readable Unicode: x², ≤, √, α, a/b. Only what a chat answer
// uses; anything unknown stays as its plain name.

var mathSymbols = map[string]string{
	// greek
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε",
	"zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ",
	"lambda": "λ", "mu": "μ", "nu": "ν", "xi": "ξ", "pi": "π", "varpi": "ϖ", "rho": "ρ",
	"varrho": "ϱ", "sigma": "σ", "varsigma": "ς", "tau": "τ", "upsilon": "υ", "phi": "φ",
	"varphi": "φ", "chi": "χ", "psi": "ψ", "omega": "ω",
	"Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ", "Pi": "Π",
	"Sigma": "Σ", "Upsilon": "Υ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω",
	// relations and operators
	"leq": "≤", "le": "≤", "geq": "≥", "ge": "≥", "neq": "≠", "ne": "≠", "approx": "≈",
	"equiv": "≡", "sim": "∼", "simeq": "≃", "cong": "≅", "propto": "∝", "ll": "≪", "gg": "≫",
	"times": "×", "cdot": "·", "div": "÷", "pm": "±", "mp": "∓", "ast": "∗", "star": "⋆",
	"circ": "∘", "bullet": "•", "oplus": "⊕", "otimes": "⊗",
	"infty": "∞", "partial": "∂", "nabla": "∇", "emptyset": "∅", "varnothing": "∅",
	"hbar": "ℏ", "ell": "ℓ", "degree": "°", "angle": "∠", "perp": "⟂", "parallel": "∥",
	"in": "∈", "notin": "∉", "ni": "∋", "subset": "⊂", "supset": "⊃", "subseteq": "⊆",
	"supseteq": "⊇", "cup": "∪", "cap": "∩", "setminus": "∖",
	"forall": "∀", "exists": "∃", "neg": "¬", "lnot": "¬", "land": "∧", "wedge": "∧",
	"lor": "∨", "vee": "∨",
	"sum": "∑", "prod": "∏", "int": "∫", "oint": "∮", "iint": "∬",
	// arrows
	"to": "→", "rightarrow": "→", "leftarrow": "←", "gets": "←", "leftrightarrow": "↔",
	"Rightarrow": "⇒", "Leftarrow": "⇐", "Leftrightarrow": "⇔", "implies": "⇒", "iff": "⇔",
	"mapsto": "↦", "uparrow": "↑", "downarrow": "↓", "longrightarrow": "⟶",
	// dots
	"ldots": "…", "dots": "…", "cdots": "⋯", "vdots": "⋮", "ddots": "⋱",
	// spacing
	"quad": " ", "qquad": " ", ",": " ", ";": " ", ":": " ", "!": "", " ": " ",
	// escaped characters
	"%": "%", "$": "$", "&": "&", "#": "#", "_": "_", "{": "{", "}": "}", "|": "‖", "\\": " ",
	// functions
	"sin": "sin", "cos": "cos", "tan": "tan", "cot": "cot", "sec": "sec", "csc": "csc",
	"arcsin": "arcsin", "arccos": "arccos", "arctan": "arctan", "sinh": "sinh", "cosh": "cosh",
	"tanh": "tanh", "log": "log", "ln": "ln", "lg": "lg", "exp": "exp", "lim": "lim",
	"max": "max", "min": "min", "sup": "sup", "inf": "inf", "det": "det", "gcd": "gcd",
	"deg": "deg", "dim": "dim", "ker": "ker", "Pr": "Pr", "arg": "arg",
}

// mathWrappers keep their argument and drop the command.
var mathWrappers = map[string]bool{
	"text": true, "mathrm": true, "mathbf": true, "mathit": true, "mathsf": true, "mathtt": true,
	"mathcal": true, "mathbb": true, "mathfrak": true, "operatorname": true, "textbf": true,
	"textit": true, "boldsymbol": true, "bm": true, "displaystyle": true, "textstyle": true,
	"scriptstyle": true, "mbox": true, "hbox": true, "boxed": true, "bigl": true, "bigr": true,
	"Bigl": true, "Bigr": true, "biggl": true, "biggr": true, "big": true, "Big": true,
}

var mathDropped = map[string]bool{"left": true, "right": true, "limits": true, "nolimits": true, "nonumber": true, "notag": true}

// mathAccents are combining marks put after the letter.
var mathAccents = map[string]string{
	"bar": "̄", "overline": "̄", "hat": "̂", "widehat": "̂",
	"tilde": "̃", "widetilde": "̃", "vec": "⃗", "dot": "̇", "ddot": "̈",
}

var supChars = map[rune]rune{
	'0': '⁰', '1': '¹', '2': '²', '3': '³', '4': '⁴', '5': '⁵', '6': '⁶', '7': '⁷', '8': '⁸', '9': '⁹',
	'+': '⁺', '-': '⁻', '−': '⁻', '=': '⁼', '(': '⁽', ')': '⁾',
	'a': 'ᵃ', 'b': 'ᵇ', 'c': 'ᶜ', 'd': 'ᵈ', 'e': 'ᵉ', 'f': 'ᶠ', 'g': 'ᵍ', 'h': 'ʰ', 'i': 'ⁱ',
	'j': 'ʲ', 'k': 'ᵏ', 'l': 'ˡ', 'm': 'ᵐ', 'n': 'ⁿ', 'o': 'ᵒ', 'p': 'ᵖ', 'r': 'ʳ', 's': 'ˢ',
	't': 'ᵗ', 'u': 'ᵘ', 'v': 'ᵛ', 'w': 'ʷ', 'x': 'ˣ', 'y': 'ʸ', 'z': 'ᶻ', 'T': 'ᵀ', '°': '°',
}

var subChars = map[rune]rune{
	'0': '₀', '1': '₁', '2': '₂', '3': '₃', '4': '₄', '5': '₅', '6': '₆', '7': '₇', '8': '₈', '9': '₉',
	'+': '₊', '-': '₋', '−': '₋', '=': '₌', '(': '₍', ')': '₎',
	'a': 'ₐ', 'e': 'ₑ', 'h': 'ₕ', 'i': 'ᵢ', 'j': 'ⱼ', 'k': 'ₖ', 'l': 'ₗ', 'm': 'ₘ', 'n': 'ₙ',
	'o': 'ₒ', 'p': 'ₚ', 'r': 'ᵣ', 's': 'ₛ', 't': 'ₜ', 'u': 'ᵤ', 'v': 'ᵥ', 'x': 'ₓ',
}

// script maps s to super- or subscript characters when every character
// has one.
func script(s string, table map[rune]rune) (string, bool) {
	var b strings.Builder
	for _, r := range s {
		c, ok := table[r]
		if !ok && isScriptRune(r, table) {
			c, ok = r, true // already a script character
		}
		if !ok {
			return "", false
		}
		b.WriteRune(c)
	}
	return b.String(), s != ""
}

func isScriptRune(r rune, table map[rune]rune) bool {
	for _, v := range table {
		if v == r {
			return true
		}
	}
	return false
}

// mathParser reads one LaTeX expression.
type mathParser struct {
	r []rune
	i int
}

// latexToUnicode is a LaTeX expression as readable text.
func latexToUnicode(s string) string {
	p := &mathParser{r: []rune(s)}
	out := p.expr(false)
	return strings.TrimSpace(collapseSpaces(out))
}

var reSpaces = regexp.MustCompile(`[ \t\n]{2,}`)

func collapseSpaces(s string) string { return reSpaces.ReplaceAllString(s, " ") }

// expr reads until the end, or until the } that closes a group.
func (p *mathParser) expr(inGroup bool) string {
	var b strings.Builder
	for p.i < len(p.r) {
		c := p.r[p.i]
		switch {
		case c == '}' && inGroup:
			p.i++
			return b.String()
		case c == '}':
			p.i++
		case c == '{':
			p.i++
			b.WriteString(p.expr(true))
		case c == '^' || c == '_':
			p.i++
			b.WriteString(p.script(c))
		case c == '&':
			p.i++
			b.WriteByte(' ')
		case c == '\\':
			p.i++
			b.WriteString(p.command())
		default:
			b.WriteRune(c)
			p.i++
		}
	}
	return b.String()
}

// arg reads one argument: a group, a command, or one character.
func (p *mathParser) arg() string {
	for p.i < len(p.r) && p.r[p.i] == ' ' {
		p.i++
	}
	if p.i >= len(p.r) {
		return ""
	}
	switch c := p.r[p.i]; c {
	case '{':
		p.i++
		return p.expr(true)
	case '\\':
		p.i++
		return p.command()
	default:
		p.i++
		return string(c)
	}
}

// script reads the argument of ^ or _.
func (p *mathParser) script(op rune) string {
	t := strings.TrimSpace(p.arg())
	table := supChars
	if op == '_' {
		table = subChars
	}
	if s, ok := script(t, table); ok {
		return s
	}
	if t == "" {
		return ""
	}
	if len([]rune(t)) == 1 {
		return string(op) + t
	}
	return string(op) + "(" + t + ")"
}

// name reads the letters of a command name, or one symbol.
func (p *mathParser) name() string {
	start := p.i
	for p.i < len(p.r) && unicode.IsLetter(p.r[p.i]) && p.r[p.i] < 128 {
		p.i++
	}
	if p.i == start && p.i < len(p.r) {
		p.i++
	}
	return string(p.r[start:p.i])
}

func (p *mathParser) command() string {
	name := p.name()
	switch {
	case name == "frac" || name == "dfrac" || name == "tfrac":
		a, b := strings.TrimSpace(p.arg()), strings.TrimSpace(p.arg())
		return paren(a) + "/" + paren(b)
	case name == "sqrt":
		root := ""
		if p.i < len(p.r) && p.r[p.i] == '[' {
			end := p.i
			for end < len(p.r) && p.r[end] != ']' {
				end++
			}
			if end < len(p.r) {
				n := latexToUnicode(string(p.r[p.i+1 : end]))
				p.i = end + 1
				switch n {
				case "3":
					root = "∛"
				case "4":
					root = "∜"
				default:
					if s, ok := script(n, supChars); ok {
						root = s + "√"
					} else {
						root = "(" + n + ")√"
					}
				}
			}
		}
		if root == "" {
			root = "√"
		}
		a := strings.TrimSpace(p.arg())
		if single(a) {
			return root + a
		}
		return root + "(" + a + ")"
	case name == "begin" || name == "end":
		p.arg()
		if name == "begin" && p.i < len(p.r) && p.r[p.i] == '{' {
			p.arg() // the column spec of an array
		}
		return " "
	case mathWrappers[name]:
		return p.arg()
	case mathDropped[name]:
		return ""
	}
	if mark, ok := mathAccents[name]; ok {
		a := p.arg()
		r := []rune(a)
		if len(r) == 0 {
			return ""
		}
		return string(r[0]) + mark + string(r[1:])
	}
	if s, ok := mathSymbols[name]; ok {
		return s
	}
	return name
}

// single is whether s reads as one token (no parentheses needed).
func single(s string) bool {
	s = strings.TrimLeft(s, "√∛∜")
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("²³¹⁰⁴⁵⁶⁷⁸⁹.", r) || r > 0x2070 && r < 0x209F) {
			return false
		}
	}
	return s != ""
}

func paren(s string) string {
	if single(s) || (strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") && !strings.Contains(s[1:len(s)-1], "(")) {
		return s
	}
	return "(" + s + ")"
}
