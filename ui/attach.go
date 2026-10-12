package ui

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Files waiting to be sent are chips on the composer; Send takes them with
// the text.

const (
	maxAttachSize = 512 << 20
	// pasteLines is how many lines make a paste a file, whatever its length.
	pasteLines   = 40
	chipNameMax  = 24
	clipboardCap = 3 * time.Second
)

// attachment is a file to send. temp ones are files gpttui made (a paste)
// and deletes when they are sent or taken off.
type attachment struct {
	path, name string
	size       int64
	temp       bool
}

// attachState is the files waiting and the files being sent.
type attachState struct {
	pending []attachment
	sending []attachment // taken from pending by send; back if Send is refused
	// run starts a program and returns its output; replaced in tests so
	// they never touch the real clipboard.
	run  func(name string, args ...string) ([]byte, error)
	goos string
	// clipBusy is a clipboard read in progress (ctrl+v again waits)
	clipBusy bool
}

// clipMsg is what the clipboard held: a saved image, or text.
type clipMsg struct {
	path, text string
}

func runProgram(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardCap)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

func (m *window) pasteDir() string {
	if m.opts.PasteDir != "" {
		return m.opts.PasteDir
	}
	return filepath.Join(os.TempDir(), "gpttui-paste")
}

// --- adding and removing ---------------------------------------------------------

// expandPath makes p absolute: ~ is the home folder, a relative path is
// relative to the working directory.
func expandPath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// addFile puts a file among the pending ones. A duplicate is skipped
// silently; a file that cannot be sent is refused with a sentence.
func (m *window) addFile(path string, temp bool) (added bool, refused string) {
	path = expandPath(path)
	st, err := os.Stat(path)
	switch {
	case err != nil:
		return false, fmt.Sprintf("There is no file %s", path)
	case st.IsDir():
		return false, fmt.Sprintf("%s is a folder: attach files", path)
	case !st.Mode().IsRegular():
		return false, fmt.Sprintf("%s is not a regular file", path)
	case st.Size() > maxAttachSize:
		return false, fmt.Sprintf("%s is over 512 MB", filepath.Base(path))
	}
	for _, a := range m.att.pending {
		if a.path == path {
			return false, ""
		}
	}
	m.att.pending = append(m.att.pending, attachment{path: path, name: filepath.Base(path), size: st.Size(), temp: temp})
	return true, ""
}

func (m *window) attachFiles(paths []string) tea.Cmd {
	if len(paths) == 0 {
		return m.say(":attach needs a file; tab completes the path", true)
	}
	n, last := 0, ""
	for _, p := range paths {
		ok, why := m.addFile(p, false)
		if why != "" {
			return m.say(why, true)
		}
		if ok {
			n++
			last = filepath.Base(expandPath(p))
		}
	}
	switch n {
	case 0:
		return nil
	case 1:
		return m.say("Attached "+last, false)
	}
	return m.say(fmt.Sprintf("Attached %d files", n), false)
}

// detach takes chip n (from 1) off; 0 takes them all.
func (m *window) detach(n int) tea.Cmd {
	if len(m.att.pending) == 0 {
		return m.say("Nothing is attached", false)
	}
	if n == 0 {
		for _, a := range m.att.pending {
			removeTemp(a)
		}
		m.att.pending = nil
		return m.say("Took all files off", false)
	}
	if n < 1 || n > len(m.att.pending) {
		return m.say(fmt.Sprintf("There is no file %d; %d attached", n, len(m.att.pending)), true)
	}
	m.removeChip(n - 1)
	return m.say("Took the file off", false)
}

func (m *window) removeChip(i int) {
	if i < 0 || i >= len(m.att.pending) {
		return
	}
	removeTemp(m.att.pending[i])
	m.att.pending = append(m.att.pending[:i:i], m.att.pending[i+1:]...)
}

func removeTemp(a attachment) {
	if a.temp {
		os.Remove(a.path)
	}
}

// takeForSend moves the chips to the send in progress and returns their
// paths and how the thread shows them.
func (m *window) takeForSend() ([]string, []Attachment) {
	m.att.sending = m.att.pending
	m.att.pending = nil
	var paths []string
	var shown []Attachment
	for _, a := range m.att.sending {
		paths = append(paths, a.path)
		shown = append(shown, Attachment{Name: a.name, Mime: mime.TypeByExtension(filepath.Ext(a.name)), Size: a.size})
	}
	return paths, shown
}

// restoreSend puts the chips of a refused send back, before any added since.
func (m *window) restoreSend() {
	back := append([]attachment{}, m.att.sending...)
	for _, a := range m.att.pending {
		dup := false
		for _, b := range back {
			if b.path == a.path {
				dup = true
				break
			}
		}
		if !dup {
			back = append(back, a)
		}
	}
	m.att.pending, m.att.sending = back, nil
}

// sendDone deletes the temporary files of the send that finished.
func (m *window) sendDone() {
	for _, a := range m.att.sending {
		removeTemp(a)
	}
	m.att.sending = nil
}

// cleanupAttachments deletes every temporary file left; the window calls
// it when it closes.
func (m *window) cleanupAttachments() {
	for _, a := range append(m.att.sending, m.att.pending...) {
		removeTemp(a)
	}
	m.att.sending, m.att.pending = nil, nil
}

// --- keys ------------------------------------------------------------------------

// attachKey takes the composer keys that concern files: a paste, ctrl+v,
// and backspace on an empty composer. ok says it took the key.
func (m *window) attachKey(k tea.KeyMsg) (tea.Cmd, bool) {
	switch {
	case k.Type == tea.KeyRunes && k.Paste:
		return m.pasted(string(k.Runes))
	case k.String() == "ctrl+v":
		return m.pasteClipboard(), true
	case k.Type == tea.KeyBackspace && m.ta.Value() == "" && len(m.att.pending) > 0:
		m.removeChip(len(m.att.pending) - 1)
		return nil, true
	}
	return nil, false
}

// pasted applies the paste rule to text: files dropped on the terminal are
// attached, a long text becomes a file, anything else goes into the
// composer (ok false: the composer takes it as typed).
func (m *window) pasted(text string) (tea.Cmd, bool) {
	if paths := droppedPaths(text); len(paths) > 0 {
		for _, p := range paths {
			if sensitivePath(p) {
				m.ta.InsertString(text)
				return m.say("Pasted as text; use :attach to send that file", false), true
			}
		}
		return m.attachFiles(paths), true
	}
	limit := m.opts.PasteAsFile
	if limit <= 0 {
		return nil, false
	}
	if utf8.RuneCountInString(text) <= limit && strings.Count(strings.TrimRight(text, "\n"), "\n")+1 <= pasteLines {
		return nil, false
	}
	return m.pasteAsFile(text), true
}

func (m *window) pasteAsFile(text string) tea.Cmd {
	path, err := m.pasteFile("Pasted text", ".txt", []byte(text))
	if err != nil {
		return m.say("Could not save the paste as a file: "+err.Error(), true)
	}
	added, why := m.addFile(path, true)
	if !added {
		os.Remove(path)
	}
	if why != "" {
		return m.say(why, true)
	}
	return m.say(fmt.Sprintf("Pasted %s characters as a file", thousands(utf8.RuneCountInString(text))), false)
}

// pasteFile writes data to a new numbered file in the paste folder.
func (m *window) pasteFile(base, ext string, data []byte) (string, error) {
	dir := m.pasteDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for n := 1; n < 1000; n++ {
		name := base + ext
		if n > 1 {
			name = fmt.Sprintf("%s %d%s", base, n, ext)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", errors.New("too many pasted files")
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// droppedPaths is the files text names when it is only that: absolute
// paths or file:// URIs, one per line or separated by spaces, quoted or
// escaped as a shell does. Anything else gives nil.
func droppedPaths(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// a whole line that is one existing path (a name with spaces)
		if p, ok := existingFile(line); ok {
			out = append(out, p)
			continue
		}
		words, err := cmdline.SplitArgs(line)
		if err != nil || len(words) == 0 {
			return nil
		}
		for _, w := range words {
			p, ok := existingFile(w)
			if !ok {
				return nil
			}
			out = append(out, p)
		}
	}
	return out
}

func existingFile(s string) (string, bool) {
	if strings.HasPrefix(s, "file://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", false
		}
		s = u.Path
	}
	if !filepath.IsAbs(s) {
		return "", false
	}
	st, err := os.Stat(s)
	if err != nil || st.IsDir() {
		return "", false
	}
	return s, true
}

// sensitivePath says a pasted path is not attached by itself: a dotfile or
// a file in a hidden folder (which covers ~/.ssh, ~/.gnupg, ~/.config,
// ~/.aws, ~/.kube), or a key by its name.
func sensitivePath(p string) bool {
	for _, q := range []string{p, evalPath(p)} {
		if strings.HasSuffix(q, ".pem") || strings.HasSuffix(q, ".key") || strings.HasPrefix(filepath.Base(q), "id_") {
			return true
		}
		for _, part := range strings.Split(filepath.ToSlash(q), "/") {
			if strings.HasPrefix(part, ".") && part != "." && part != ".." {
				return true
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, d := range []string{".ssh", ".gnupg", ".config", ".aws", ".kube"} {
			dir := filepath.Join(home, d) + string(filepath.Separator)
			if strings.HasPrefix(p, dir) || strings.HasPrefix(evalPath(p), dir) {
				return true
			}
		}
	}
	return false
}

func evalPath(p string) string {
	if q, err := filepath.EvalSymlinks(p); err == nil {
		return q
	}
	return p
}

// sweepPaste deletes the paste files an earlier run left (a kill): only
// names starting "Pasted ", only older than a day.
func (m *window) sweepPaste() {
	entries, err := os.ReadDir(m.pasteDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "Pasted ") || !e.Type().IsRegular() {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(m.pasteDir(), e.Name()))
		}
	}
}

// --- the clipboard -----------------------------------------------------------------

// pasteClipboard reads the clipboard away from the window (the programs
// can be slow); clipPasted takes the result.
func (m *window) pasteClipboard() tea.Cmd {
	if m.att.clipBusy {
		return nil
	}
	m.att.clipBusy = true
	return func() tea.Msg {
		if path, ok := m.clipboardImage(); ok {
			return clipMsg{path: path}
		}
		return clipMsg{text: m.clipboardText()}
	}
}

func (m *window) clipPasted(msg clipMsg) tea.Cmd {
	m.att.clipBusy = false
	if msg.path != "" {
		added, why := m.addFile(msg.path, true)
		if !added {
			os.Remove(msg.path)
		}
		if why != "" {
			return m.say(why, true)
		}
		return m.say("Attached the image from the clipboard", false)
	}
	if msg.text == "" {
		return m.say("The clipboard has no image and no text", false)
	}
	if cmd, ok := m.pasted(msg.text); ok {
		return cmd
	}
	m.ta.InsertString(msg.text)
	return nil
}

func (m *window) clipRun(name string, args ...string) ([]byte, error) {
	if m.att.run != nil {
		return m.att.run(name, args...)
	}
	return runProgram(name, args...)
}

func (m *window) clipOS() string {
	if m.att.goos != "" {
		return m.att.goos
	}
	return runtime.GOOS
}

var imageExt = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
	"image/webp": ".webp", "image/bmp": ".bmp",
}

// pickImageType is the image type to ask for from the clipboard's list of
// types: png when offered.
func pickImageType(list string) string {
	best := ""
	for _, t := range strings.Fields(list) {
		if _, ok := imageExt[t]; !ok {
			continue
		}
		if t == "image/png" {
			return t
		}
		if best == "" {
			best = t
		}
	}
	return best
}

// clipboardImage saves an image on the clipboard as a numbered file in the
// paste folder and returns its path.
func (m *window) clipboardImage() (string, bool) {
	if m.clipOS() == "darwin" {
		return m.clipboardImageMac()
	}
	for _, c := range []struct{ list, get []string }{
		{[]string{"wl-paste", "--list-types"}, []string{"wl-paste", "--type"}},
		{[]string{"xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"}, []string{"xclip", "-selection", "clipboard", "-o", "-t"}},
	} {
		out, err := m.clipRun(c.list[0], c.list[1:]...)
		if err != nil {
			continue
		}
		t := pickImageType(string(out))
		if t == "" {
			continue
		}
		data, err := m.clipRun(c.get[0], append(append([]string{}, c.get[1:]...), t)...)
		if err != nil || len(data) == 0 {
			continue
		}
		path, err := m.pasteFile("Pasted image", imageExt[t], data)
		if err != nil {
			return "", false
		}
		return path, true
	}
	return "", false
}

func (m *window) clipboardImageMac() (string, bool) {
	path, err := m.pasteFile("Pasted image", ".png", nil)
	if err != nil {
		return "", false
	}
	script := []string{
		"-e", `set f to open for access POSIX file "` + path + `" with write permission`,
		"-e", "write (the clipboard as «class PNGf») to f",
		"-e", "close access f",
	}
	if _, err := m.clipRun("osascript", script...); err != nil {
		os.Remove(path)
		return "", false
	}
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		os.Remove(path)
		return "", false
	}
	return path, true
}

// clipboardText is the text on the clipboard, or "".
func (m *window) clipboardText() string {
	cmds := [][]string{{"wl-paste", "-n"}, {"xclip", "-selection", "clipboard", "-o"}}
	if m.clipOS() == "darwin" {
		cmds = [][]string{{"pbpaste"}}
	}
	for _, c := range cmds {
		if out, err := m.clipRun(c[0], c[1:]...); err == nil && len(out) > 0 {
			return string(out)
		}
	}
	return ""
}

// --- chips ---------------------------------------------------------------------

func formatSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n) / 1024
	for _, u := range []string{"KB", "MB", "GB"} {
		if v < 1024 || u == "GB" {
			if v < 10 {
				return fmt.Sprintf("%.1f %s", v, u)
			}
			return fmt.Sprintf("%.0f %s", v, u)
		}
		v /= 1024
	}
	return ""
}

func truncName(name string, w int) string {
	if runewidth.StringWidth(name) <= w {
		return name
	}
	return runewidth.Truncate(name, w, "…")
}

func moreLabel(n int) string { return fmt.Sprintf("+%d more", n) }

// chipPlace is one chip on the row: where it starts, how wide it is and
// its text; its ✕ is the last two cells.
type chipPlace struct {
	x, w, index int
	text        string
}

// chipRows is how many rows the chips take in the composer.
func (m *window) chipRows() int {
	if len(m.att.pending) > 0 {
		return 1
	}
	return 0
}

// layoutChips places the chips on a row iw wide; more is how many do not
// fit.
func (m *window) layoutChips(iw int) (places []chipPlace, more int) {
	n := len(m.att.pending)
	x := 0
	for i, a := range m.att.pending {
		size := formatSize(a.size)
		reserve := 0
		if i < n-1 {
			reserve = 1 + runewidth.StringWidth(moreLabel(n-i-1))
		}
		fixed := runewidth.StringWidth("📎  ·  ✕") + runewidth.StringWidth(size)
		gap := 0
		if i > 0 {
			gap = 2
		}
		room := iw - x - gap - reserve - fixed
		name := truncName(a.name, min(chipNameMax, max(3, room)))
		text := "📎 " + name + " · " + size + " ✕"
		w := runewidth.StringWidth(text)
		if i > 0 && x+gap+w+reserve > iw {
			return places, n - i
		}
		places = append(places, chipPlace{x: x + gap, w: w, index: i, text: text})
		x += gap + w
	}
	return places, 0
}

func (m *window) drawChips(cv *tk.Canvas, x, y, iw int) {
	places, more := m.layoutChips(iw)
	end := 0
	for _, p := range places {
		cv.Text(x+p.x, y, p.text, tk.Style{FG: m.theme.Accent()}, p.w)
		m.hits = append(m.hits, hit{x: x + p.x + p.w - 2, y: y, w: 2, h: 1, kind: hitChip, index: p.index})
		end = p.x + p.w
	}
	if more > 0 {
		cv.Text(x+end+1, y, moreLabel(more), tk.Style{Faint: true}, max(0, iw-end-1))
	}
}

// userBubbleLines are the rows inside a user's bubble: the text, then one
// row per attached file.
func (m *window) userBubbleLines(msg Message, inner int) []string {
	var lines []string
	if strings.TrimSpace(msg.Text) != "" || len(msg.Attachments) == 0 {
		lines = tk.Wrap(msg.Text, inner)
	}
	for _, a := range msg.Attachments {
		size := ""
		if a.Size > 0 {
			size = " · " + formatSize(a.Size)
		}
		fixed := runewidth.StringWidth("📎 " + size)
		lines = append(lines, "📎 "+truncName(a.Name, max(3, inner-fixed))+size)
	}
	return lines
}

// --- the command line --------------------------------------------------------------

// pathToken is the path being typed at the end of before: where it starts
// (in runes) and its value with quotes and escapes taken off.
func pathToken(before string) (from int, value string) {
	r := []rune(before)
	quote, esc := rune(0), false
	start := 0
	for i, c := range r {
		switch {
		case esc:
			esc = false
		case c == '\\' && quote != '\'':
			esc = true
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ' ' || c == '\t':
			start = i + 1
		}
	}
	raw := string(r[start:])
	if v, err := cmdline.SplitArgs(raw); err == nil && len(v) == 1 {
		return start, v[0]
	}
	return start, strings.Trim(raw, `"'`)
}

func escapePath(p string) string {
	return strings.NewReplacer(`\`, `\\`, ` `, `\ `, `'`, `\'`, `"`, `\"`).Replace(p)
}

// completePath lists what a path being typed could continue to: folders
// end in /.
func completePath(value string) []cmdline.Suggestion {
	dirPart, base := "", value
	if i := strings.LastIndex(value, "/"); i >= 0 {
		dirPart, base = value[:i+1], value[i+1:]
	}
	dir := "."
	switch {
	case dirPart != "":
		dir = expandPath(dirPart)
	case value == "~":
		dirPart, base, dir = "~/", "", expandPath("~")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	var out []cmdline.Suggestion
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".")) {
			continue
		}
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.IsDir() {
				isDir = true
			}
		}
		insert, label, detail := dirPart+name, name, ""
		if isDir {
			insert, label, detail = insert+"/", label+"/", "folder"
		} else if info, err := e.Info(); err == nil {
			detail = formatSize(info.Size())
		}
		out = append(out, cmdline.Suggestion{Insert: escapePath(insert), Label: label, Detail: detail})
		if len(out) == 50 {
			break
		}
	}
	return out
}

// suggestAttach is the completion for :attach and :detach.
func (m *window) suggestAttach(l *cmdline.Line, name string) ([]cmdline.Suggestion, int) {
	if name == "detach" {
		var opts []cmdline.Suggestion
		for i, a := range m.att.pending {
			opts = append(opts, cmdline.Suggestion{Insert: strconv.Itoa(i + 1), Label: strconv.Itoa(i+1) + "  " + a.name, Detail: formatSize(a.size)})
		}
		word, from, _, _ := l.Word()
		return cmdline.Match(opts, word), from
	}
	from, value := pathToken(l.Before())
	return completePath(value), from
}

// keepFolderOpen takes the space the menu adds after a folder, so the path
// goes on inside it.
func (m *window) keepFolderOpen() {
	if m.cmd == nil || m.cmd.Cursor < 2 {
		return
	}
	r := []rune(m.cmd.Text)
	if m.cmd.Cursor > len(r) || r[m.cmd.Cursor-1] != ' ' || r[m.cmd.Cursor-2] != '/' {
		return
	}
	if f := strings.Fields(m.cmd.Text); len(f) > 0 && resolveCommand(f[0]) == "attach" {
		m.cmd.Key(tea.KeyMsg{Type: tea.KeyBackspace}, m)
	}
}
