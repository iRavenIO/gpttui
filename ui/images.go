package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Pictures in an answer (charts): fetched through the Backend's Imager,
// only for the messages on screen and one at a time, kept as
// <dir>/<file id>.png, drawn after the answer's text (see pictures.go), or
// stood in for by one line of text. "o" opens a picture in the system
// viewer.

const (
	imgNew = iota
	imgLoading
	imgReady
	imgFailed
	imgRetry // failed, to be tried again at retryAt
)

const (
	imgTries   = 3
	imgBackoff = 5 * time.Second
)

// retryMsg wakes the window when a failed picture may be fetched again.
type retryMsg struct{}

// imgState is what is known of one picture.
type imgState struct {
	status  int
	path    string
	w, h    int
	tries   int
	retryAt time.Time
}

// imageMsg is a picture fetched, or the reason it was not.
type imageMsg struct {
	id   string
	path string
	w, h int
	open bool // open it in the viewer when it is here
	err  error
}

// imagesOn is the setting "images": on unless it says off.
func (m *window) imagesOn() bool {
	switch strings.ToLower(strings.TrimSpace(m.opts.Images)) {
	case "off", "no", "false", "0":
		return false
	}
	return true
}

// canDraw is whether pictures are drawn in the chat: the setting is on, the
// terminal draws them and the Backend can fetch them.
func (m *window) canDraw() bool {
	if !m.imagesOn() || m.pics == nil || m.pics.proto == protoNone {
		return false
	}
	_, ok := m.b.(Imager)
	return ok
}

// imageSize is the pixels of a picture: as fetched when known.
func (m *window) imageSize(im Image) (int, int) {
	if st := m.imgs[im.FileID]; st != nil && st.w > 0 {
		return st.w, st.h
	}
	return im.W, im.H
}

// imageLines are the rows picture n of message msg takes in a chat aw cells
// wide: the room for the picture, or one line of text.
func (m *window) imageLines(msg, n int, im Image, aw int) []chatLine {
	if st := m.imgs[im.FileID]; !m.canDraw() || (st != nil && st.status == imgFailed) {
		return []chatLine{{kind: lineImageNote, msg: msg, img: n}}
	}
	w, h := m.imageSize(im)
	cols, rows, _ := m.pics.fit(w, h, aw)
	out := make([]chatLine, rows)
	for r := range out {
		out[r] = chatLine{kind: lineImage, msg: msg, img: n, row: r, rows: rows, cols: cols}
	}
	return out
}

// imageOf is the picture a chat line stands for.
func (m *window) imageOf(l chatLine) (Image, bool) {
	pics := m.picList(l.msg)
	if l.msg < 0 || l.img >= len(pics) {
		return Image{}, false
	}
	return pics[l.img], true
}

func (m *window) drawImageNote(cv *tk.Canvas, x, y, w int, l chatLine) {
	im, ok := m.imageOf(l)
	if !ok {
		return
	}
	text := "▣ Chart"
	if addr, ok := strings.CutPrefix(im.FileID, WebImagePrefix); ok {
		text = "▣ Picture · " + shortURL(addr)
	}
	if im.W > 0 && im.H > 0 {
		text += fmt.Sprintf(" · %d×%d", im.W, im.H)
	}
	if m.imagesOn() {
		text += " · o opens it"
	}
	text = " " + text + " "
	st := tk.Style{BG: m.theme.Sel()}
	n := min(w, runewidth.StringWidth(text))
	cv.Fill(x, y, n, 1, st)
	cv.Text(x, y, text, st, n)
}

// drawImageRow draws one row of the room for a picture: blank where the
// picture goes, or a note while it is on its way.
func (m *window) drawImageRow(cv *tk.Canvas, x, y, w int, l chatLine) {
	if l.row != l.rows/2 {
		return
	}
	im, ok := m.imageOf(l)
	if !ok {
		return
	}
	if st := m.imgs[im.FileID]; st == nil || st.status != imgReady {
		what := "chart"
		if strings.HasPrefix(im.FileID, WebImagePrefix) {
			what = "picture"
		}
		cv.Text(x, y, "◌ Loading the "+what+"…", tk.Style{Faint: true}, w)
	}
}

// placeImage notes where a picture goes, when all of its rows are in view:
// row is the position of l in the chat panel, area its height.
func (m *window) placeImage(x, y int, l chatLine, row, area int) {
	if l.row != 0 || row+l.rows > area || m.popup != popNone {
		return
	}
	im, ok := m.imageOf(l)
	if !ok {
		return
	}
	st := m.imgs[im.FileID]
	if st == nil || st.status != imgReady {
		return
	}
	w, h := m.imageSize(im)
	_, _, capped := m.pics.fit(w, h, l.cols)
	m.place = append(m.place, placement{x: x, y: y, cols: l.cols, rows: l.rows, capped: capped, id: im.FileID, path: st.path})
}

// --- fetching ----------------------------------------------------------------------

// Update is the window's: the pictures are looked after around the
// update itself.
func (m *window) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch v := msg.(type) {
	case imageMsg:
		cmd = m.imageLoaded(v)
	case retryMsg:
		m.retryArmed = false
	case previewMsg:
		m.previewLoaded(v)
	case sourcesMsg:
		m.sourcesLoaded(v)
	case prevRetryMsg:
		m.prevArmed = false
	case copiedClearMsg:
		if v.seq == m.copied.seq {
			m.copied.on = false
		}
	case tea.WindowSizeMsg:
		m.pics.resize()
		_, cmd = m.update(msg)
	default:
		_, cmd = m.update(msg)
	}
	return m, tea.Batch(cmd, m.wantImages(), m.wantPreviews(), m.fetchSources())
}

// wantImages fetches the next picture on screen that is not here yet. One
// at a time, so the page is asked no faster than a person scrolling would.
func (m *window) wantImages() tea.Cmd {
	if m.imgBusy || !m.canDraw() || m.talk.on || len(m.thread.Messages) == 0 || m.w < 50 || m.h < 12 {
		return nil
	}
	if m.narrow() && m.focus == paneList {
		return nil
	}
	has := false
	for i := range m.thread.Messages {
		if len(m.picList(i)) > 0 {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	_, _, w, h, _, _ := m.chatBox()
	area := h - 2
	lines := m.layout(w - 4)
	m.settleScroll(lines, area)
	streamed := -1 // the answer being written is fetched when it is done
	if m.placeholder() != nil {
		streamed = len(m.thread.Messages) - 1
	}
	now := m.now()
	var wait time.Duration
	for i := m.scroll; i < min(len(lines), m.scroll+area); i++ {
		if lines[i].kind != lineImage || lines[i].msg == streamed {
			continue
		}
		im, ok := m.imageOf(lines[i])
		if !ok {
			continue
		}
		st := m.imgs[im.FileID]
		switch {
		case st == nil:
			return m.fetchImage(im.FileID, false)
		case st.status == imgRetry && !now.Before(st.retryAt):
			return m.fetchImage(im.FileID, false)
		case st.status == imgRetry:
			if d := st.retryAt.Sub(now); wait == 0 || d < wait {
				wait = d
			}
		}
	}
	if wait > 0 && !m.retryArmed {
		m.retryArmed = true
		return tea.Tick(wait, func(time.Time) tea.Msg { return retryMsg{} })
	}
	return nil
}

// fetchImage starts fetching a picture.
func (m *window) fetchImage(id string, open bool) tea.Cmd {
	st := m.imgs[id]
	if st == nil {
		st = &imgState{}
		m.imgs[id] = st
	}
	st.status = imgLoading
	m.imgBusy = true
	imager, _ := m.b.(Imager)
	dir, pics := m.opts.ImageDir, m.pics
	return func() tea.Msg {
		path, data, cfgW, cfgH, err := loadImage(imager, dir, id)
		if err == nil && pics != nil {
			err = pics.transmit(id, data)
		}
		return imageMsg{id: id, path: path, w: cfgW, h: cfgH, open: open, err: err}
	}
}

func (m *window) imageLoaded(msg imageMsg) tea.Cmd {
	m.imgBusy = false
	st := m.imgs[msg.id]
	if st == nil {
		st = &imgState{}
		m.imgs[msg.id] = st
	}
	if msg.err != nil {
		st.tries++
		if st.tries < imgTries && !msg.open {
			st.status, st.retryAt = imgRetry, m.now().Add(imgBackoff)
			return nil
		}
		st.status = imgFailed
		if msg.open {
			st.status, st.retryAt = imgRetry, m.now().Add(imgBackoff)
		}
		return m.say("Could not load the picture: "+strings.TrimSuffix(plainError(msg.err), "."), true)
	}
	st.status, st.path, st.w, st.h = imgReady, msg.path, msg.w, msg.h
	if msg.open {
		return m.launch(msg.path)
	}
	return nil
}

var reUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// imagePath is where the picture with this file id is kept.
func imagePath(dir, id string) string {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "gpttui-images")
	}
	if strings.HasPrefix(id, WebImagePrefix) {
		sum := sha256.Sum256([]byte(id))
		return filepath.Join(dir, "web-"+hex.EncodeToString(sum[:12])+".png")
	}
	name := strings.Trim(reUnsafe.ReplaceAllString(id, "_"), "._")
	if name == "" {
		name = "image"
	}
	return filepath.Join(dir, name+".png")
}

// loadImage returns the picture's file (made from the Imager's bytes when it
// is not on disk yet), its PNG bytes and its size.
func loadImage(imager Imager, dir, id string) (path string, data []byte, w, h int, err error) {
	path = imagePath(dir, id)
	if b, rerr := os.ReadFile(path); rerr == nil {
		if png, cfg, perr := toPNG(b); perr == nil {
			return path, png, cfg.Width, cfg.Height, nil
		}
	}
	if imager == nil {
		return "", nil, 0, 0, fmt.Errorf("pictures are not available")
	}
	raw, err := imager.Image(id)
	if err != nil {
		return "", nil, 0, 0, err
	}
	png, cfg, err := toPNG(raw)
	if err != nil {
		return "", nil, 0, 0, fmt.Errorf("the picture could not be read: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", nil, 0, 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".img-*")
	if err != nil {
		return "", nil, 0, 0, err
	}
	_, werr := tmp.Write(png)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return "", nil, 0, 0, werr
	}
	return path, png, cfg.Width, cfg.Height, nil
}

// --- opening -----------------------------------------------------------------------

// openImage opens picture n of the selected answer in the system viewer,
// fetching it first when it is not on disk.
func (m *window) openImage(n int) tea.Cmd {
	_, ok := m.selected()
	switch {
	case !ok || len(m.picList(m.msgSel)) == 0:
		return m.say("This message has no picture", true)
	case n < 0 || n >= len(m.picList(m.msgSel)):
		return m.say(fmt.Sprintf("There is no picture %d; this message has %s", n+1, plural(len(m.picList(m.msgSel)), "picture")), true)
	case !m.imagesOn():
		return m.say("Pictures are off: set images = on in ~/.config/gpttui/config", true)
	}
	if _, ok := m.b.(Imager); !ok {
		return m.say("Pictures are not available", true)
	}
	id := m.picList(m.msgSel)[n].FileID
	if st := m.imgs[id]; st != nil && st.status == imgReady {
		return m.launch(st.path)
	}
	if m.imgBusy {
		return m.say("A picture is loading: try again in a moment", true)
	}
	return tea.Batch(m.say("Getting the picture…", false), m.fetchImage(id, true))
}

// viewer is the program that opens a file on this system.
func viewer() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// launch opens the file in the system viewer.
func (m *window) launch(path string) tea.Cmd {
	name := viewer()
	if _, err := m.sys.LookPath(name); err != nil {
		return m.say(fmt.Sprintf("No viewer found (%s); the picture is in %s", name, path), true)
	}
	sys := m.sys
	return func() tea.Msg {
		p, err := sys.Start(name, path)
		if err != nil {
			return statusMsg{plainError(err), true}
		}
		go p.Wait()
		return statusMsg{"Opened the picture", false}
	}
}
