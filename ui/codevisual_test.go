package ui

import (
	"testing"

	tk "gitlab.com/koushamad/tuikit/ui"
)

func TestCodeVisual(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// no right-to-left text: untouched, colour codes too
		{"\x1b[31mfunc\x1b[0m main()", "\x1b[31mfunc\x1b[0m main()"},
		// the box keeps its columns; only the words turn
		{"        |     چت، کارت‌ها     |", "        |     " + tk.Visual("چت، کارت‌ها") + "     |"},
		// a stretch ends at a left-to-right letter
		{"        |  پنجرهٔ susu  |", "        |  " + tk.Visual("پنجرهٔ") + " susu  |"},
		{"نشست Claude Code دیگر", tk.Visual("نشست") + " Claude Code " + tk.Visual("دیگر")},
		{`    A["ایمیل جدید"] --> B`, `    A["` + tk.Visual("ایمیل جدید") + `"] --> B`},
		// digits between Persian words stay inside the stretch
		{"کار 3 تا", tk.Visual("کار 3 تا")},
		// a colour code inside the stretch comes after it
		{"\x1b[32mسلام\x1b[0m x", "\x1b[32m" + tk.Visual("سلام") + "\x1b[0m x"},
	} {
		if got := codeVisual(c.in); got != c.want {
			t.Errorf("codeVisual(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}
