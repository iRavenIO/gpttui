package ui

import (
	"os"
	"path/filepath"
	"regexp"

	tk "gitlab.com/koushamad/tuikit/ui"
)

// palette is the window's colours: tuikit's Apple ones, or on Omarchy the
// current theme's, so gpttui looks like the rest of the desktop.
// GPTTUI_THEME=apple keeps Apple's.
type palette struct {
	tk.Theme
	accent, sel, pop, line, orange string
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func (p palette) Accent() string { return firstOf(p.accent, p.Theme.Accent()) }
func (p palette) Sel() string    { return firstOf(p.sel, p.Theme.Sel()) }
func (p palette) Pop() string    { return firstOf(p.pop, p.Theme.Pop()) }
func (p palette) Line() string   { return firstOf(p.line, p.Theme.Line()) }

// Orange marks a temporary chat, as ChatGPT does.
func (p palette) Orange() string { return firstOf(p.orange, "#FF9F0A") }

// Bubble is the background of your own messages.
func (p palette) Bubble() string {
	if p.pop != "" {
		return p.pop
	}
	if p.Dark {
		return "#2C2C2E"
	}
	return "#F2F2F7"
}

func newPalette(dark bool) palette {
	p := palette{Theme: tk.Theme{Dark: dark}}
	home, err := os.UserHomeDir()
	if err != nil || os.Getenv("GPTTUI_THEME") == "apple" {
		return p
	}
	data, err := os.ReadFile(filepath.Join(home, ".local", "state", "omarchy", "current", "theme", "colors.toml"))
	if err != nil {
		return p
	}
	c := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(\w+)\s*=\s*"(#[0-9a-fA-F]{6})"`).FindAllStringSubmatch(string(data), -1) {
		c[m[1]] = m[2]
	}
	if m := regexp.MustCompile(`(?m)^\s*mode\s*=\s*"(\w+)"`).FindStringSubmatch(string(data)); m != nil {
		p.Dark = m[1] != "light"
	}
	p.accent = c["accent"]
	p.sel = firstOf(c["selection"], c["lighter_background"])
	p.pop = firstOf(c["lighter_background"], c["dark_background"])
	p.line = c["muted"]
	p.orange = firstOf(c["yellow"], c["bright_yellow"])
	return p
}

// Soot is the colour of the soot sprites in voice mode: near black on a
// light terminal, a dusty grey on a dark one so they still show.
func (p palette) Soot() string {
	if p.Dark {
		return "#8E8E93"
	}
	return "#1C1C1E"
}
