package ui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-sixel"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Pictures in the terminal. Where the terminal draws kitty graphics (kitty,
// Ghostty, WezTerm) that is used; else Sixel (foot, WezTerm, iTerm2, ...);
// else nothing, and the window shows a line of text instead. The terminal
// is asked once at start. GPTTUI_IMAGES=kitty|sixel|off overrides it.
//
// Bubble Tea rewrites only the lines that changed, so a picture is
// attached to the end of the last line it covers (save the cursor, jump,
// draw, restore), and that line carries a marker made from every line
// under the picture: when one of them changes, the last line changes too
// and the picture is drawn again.
//
// Kitty keeps its pictures apart from the text, so they stay when the text
// is rewritten: the first line of the frame deletes every placement, and
// carries a marker of where the pictures are, so it is sent again when one
// moves; every placement line also carries that marker and is drawn again
// with it. The picture's bytes are sent once, right after they arrive,
// outside the frames.

type protocol int

const (
	protoNone protocol = iota
	protoKitty
	protoSixel
)

const (
	maxImageRows   = 20
	kittyDeleteAll = "\x1b_Ga=d,d=a,q=2\x1b\\"
	kittyChunk     = 4096
)

// placement is a picture to draw at a place of the window.
type placement struct {
	x, y, cols, rows int
	capped           bool // the 20 rows limit decided the size: give the rows, not the columns
	id, path         string
}

type pictures struct {
	proto        protocol
	cellW, cellH int
	out          io.Writer // where kitty pictures are sent (the terminal)

	mu    sync.Mutex
	sixel map[string]string // file@cols x rows -> sixel
	ids   map[string]int    // file id -> kitty image number
	used  bool              // a kitty picture was placed
	hist  []rowSet          // sixel: the rows of the last frames' pictures
	marks map[string]markState
	// busy is the sixel pictures being encoded; notify wakes the window
	// when one is ready (nil: encode on the spot)
	busy   map[string]bool
	notify func(msg any)
}

// markState is the last marker given to a line of the frame, and what it
// was made from.
type markState struct {
	h    uint32
	mark uint32
}

const markSpace = 9973

// sixelMsg tells the window a Sixel picture is ready to be drawn.
type sixelMsg struct{}

type rowSet struct {
	sig  string
	rows []int
}

// detectPictures asks the terminal what it draws; it must run before the
// window starts reading keys.
func detectPictures() *pictures {
	p := &pictures{out: os.Stdout}
	switch strings.ToLower(os.Getenv("GPTTUI_IMAGES")) {
	case "off":
		return p
	case "kitty":
		p.proto = protoKitty
	case "sixel":
		p.proto = protoSixel
	default:
		p.proto = detectProtocol()
	}
	p.resize()
	return p
}

func detectProtocol() protocol {
	if os.Getenv("TMUX") != "" {
		return protoNone // tmux does not pass the pictures on
	}
	tname, prog := os.Getenv("TERM"), os.Getenv("TERM_PROGRAM")
	if tname == "xterm-kitty" || prog == "ghostty" || prog == "WezTerm" ||
		os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return protoKitty
	}
	if strings.HasPrefix(tname, "foot") {
		return protoSixel
	}
	kitty, sixel := probeTerminal()
	switch {
	case kitty:
		return protoKitty
	case sixel:
		return protoSixel
	}
	return protoNone
}

// resize keeps the cell size right after the window changes. A terminal
// that does not tell its pixels leaves the sizes at a guess (8x16), good
// enough for kitty, which scales the picture itself; Sixel needs the pixels.
func (p *pictures) resize() {
	if p.proto == protoNone || p.out == nil {
		return
	}
	if f, ok := p.out.(*os.File); ok {
		if ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 0 && ws.Row > 0 && ws.Xpixel > 0 && ws.Ypixel > 0 {
			p.cellW, p.cellH = int(ws.Xpixel)/int(ws.Col), int(ws.Ypixel)/int(ws.Row)
			return
		}
	}
	if p.cellW > 0 {
		return
	}
	if p.proto == protoSixel {
		p.proto = protoNone
		return
	}
	p.cellW, p.cellH = 8, 16
}

// probeTerminal sends a kitty graphics query and the device attributes
// request (DA1); a terminal answers in order, so the second answer ends
// the wait.
func probeTerminal() (kitty, sixel bool) {
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(out) {
		return false, false
	}
	old, err := term.MakeRaw(in)
	if err != nil {
		return false, false
	}
	defer term.Restore(in, old)
	if _, err := os.Stdout.WriteString("\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\\x1b[c"); err != nil {
		return false, false
	}
	var reply []byte
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		fds := []unix.PollFd{{Fd: int32(in), Events: unix.POLLIN}}
		if n, err := unix.Poll(fds, int(time.Until(deadline).Milliseconds())+1); n <= 0 || err != nil {
			break
		}
		buf := make([]byte, 256)
		n, err := unix.Read(in, buf)
		if n <= 0 || err != nil {
			break
		}
		reply = append(reply, buf[:n]...)
		if k, s, done := parseProbe(reply); done {
			return k, s
		}
	}
	// a late answer must not reach the window as keys
	drainInput(in, 150*time.Millisecond)
	return parseProbeEnd(reply)
}

// drainInput reads and drops what the terminal sends for d.
func drainInput(fd int, d time.Duration) {
	deadline := time.Now().Add(d)
	buf := make([]byte, 256)
	for time.Now().Before(deadline) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(fds, int(time.Until(deadline).Milliseconds())+1); n <= 0 || err != nil {
			return
		}
		if n, err := unix.Read(fd, buf); n <= 0 || err != nil {
			return
		}
	}
}

// parseProbe reads the terminal's answers: done is true once DA1's has
// come in.
func parseProbe(reply []byte) (kitty, sixel, done bool) {
	i := bytes.Index(reply, []byte("\x1b[?"))
	if i < 0 {
		return false, false, false
	}
	j := bytes.IndexByte(reply[i:], 'c')
	if j < 0 {
		return false, false, false
	}
	for _, f := range strings.Split(string(reply[i+3:i+j]), ";") {
		if f == "4" {
			sixel = true
		}
	}
	return bytes.Contains(reply, []byte("\x1b_Gi=31;OK")), sixel, true
}

func parseProbeEnd(reply []byte) (bool, bool) {
	return bytes.Contains(reply, []byte("\x1b_Gi=31;OK")), false
}

// fit is the size in cells of a picture w x h pixels shown at most maxCols
// wide and 20 rows high, its shape kept. capped says the rows limit
// decided.
func (p *pictures) fit(w, h, maxCols int) (cols, rows int, capped bool) {
	cw, ch := max(p.cellW, 1), max(p.cellH, 1)
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	cols = max(1, maxCols)
	ph := cols * cw * h / w
	rows = max(1, (ph+ch-1)/ch)
	if rows > maxImageRows {
		rows, capped = maxImageRows, true
		cols = max(1, min(cols, maxImageRows*ch*w/h/cw))
	}
	return
}

// --- kitty -----------------------------------------------------------------------

func (p *pictures) kittyID(fileID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ids == nil {
		p.ids = map[string]int{}
	}
	if id, ok := p.ids[fileID]; ok {
		return id
	}
	id := 1000 + len(p.ids)
	p.ids[fileID] = id
	return id
}

// transmit sends a PNG to the terminal under the picture's number, without
// showing it. One write, so no frame comes in between. The terminal is
// told to stay quiet: an answer would arrive as keys.
func (p *pictures) transmit(fileID string, data []byte) error {
	if p.proto != protoKitty || p.out == nil {
		return nil
	}
	enc := base64.StdEncoding.EncodeToString(data)
	id := p.kittyID(fileID)
	var b strings.Builder
	for i := 0; i < len(enc); i += kittyChunk {
		part := enc[i:min(len(enc), i+kittyChunk)]
		more := 0
		if i+kittyChunk < len(enc) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(&b, "\x1b_Ga=t,f=100,t=d,i=%d,q=2,m=%d;%s\x1b\\", id, more, part)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d,q=2;%s\x1b\\", more, part)
		}
	}
	_, err := io.WriteString(p.out, b.String())
	return err
}

// cleanup frees gpttui's own pictures in the terminal, by number, so the
// user's other pictures stay. It must run while the alternate screen is
// still on.
func (p *pictures) cleanup() {
	if p == nil || p.proto != protoKitty || p.out == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var b strings.Builder
	for _, id := range p.ids {
		fmt.Fprintf(&b, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
	}
	if b.Len() > 0 {
		io.WriteString(p.out, b.String())
	}
	p.used = false
}

// mark is a number from 1 to markSpace for line key, made of rows and
// extra. When what it is made of changed since the last frame, the number
// differs from the last one, so the line is always sent again.
func (p *pictures) mark(key string, rows []string, extra string) uint32 {
	h := fnv.New32a()
	for _, l := range rows {
		h.Write([]byte(l))
		h.Write([]byte{0})
	}
	h.Write([]byte(extra))
	return p.markOf(key, h.Sum32())
}

func (p *pictures) markOf(key string, h uint32) uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.marks == nil {
		p.marks = map[string]markState{}
	}
	st, ok := p.marks[key]
	if ok && st.h == h {
		return st.mark
	}
	mk := h%markSpace + 1
	if ok && mk == st.mark {
		mk = mk%markSpace + 1
	}
	p.marks[key] = markState{h, mk}
	return mk
}

func hash32(parts ...string) uint32 {
	h := fnv.New32a()
	for _, s := range parts {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return h.Sum32()
}

// overlay adds the pictures to the frame (see the top of the file).
func (p *pictures) overlay(frame string, pics []placement) string {
	switch p.proto {
	case protoKitty:
		return p.overlayKitty(frame, pics)
	case protoSixel:
		return p.overlaySixel(frame, pics)
	}
	return frame
}

func (p *pictures) overlayKitty(frame string, pics []placement) string {
	if len(pics) == 0 && !p.used {
		return frame
	}
	lines := strings.Split(frame, "\n")
	var sig strings.Builder
	for _, pic := range pics {
		fmt.Fprintf(&sig, "%s@%d,%d,%d,%d;", pic.id, pic.x, pic.y, pic.cols, pic.rows)
	}
	if len(pics) > 0 {
		p.used = true
	}
	lines[0] += fmt.Sprintf("\x1b7\x1b[%dC%s\x1b8", p.markOf("first", hash32(sig.String())), kittyDeleteAll)
	first := hash32(lines[0], sig.String())
	for _, pic := range pics {
		last := pic.y + pic.rows - 1
		if pic.y < 1 || last >= len(lines) {
			continue
		}
		size := fmt.Sprintf("c=%d", pic.cols)
		if pic.capped {
			size = fmt.Sprintf("r=%d", pic.rows)
		}
		place := fmt.Sprintf("\x1b_Ga=p,i=%d,p=1,%s,C=1,q=2\x1b\\", p.kittyID(pic.id), size)
		mark := p.mark("pic"+pic.id, lines[pic.y:last+1], fmt.Sprint(first))
		lines[last] += fmt.Sprintf("\x1b7\x1b[%d;%dH%s\x1b[%dC\x1b8", pic.y+1, pic.x+1, place, mark)
	}
	return strings.Join(lines, "\n")
}

// --- sixel -----------------------------------------------------------------------

// sixelOf is the picture file as Sixel, cols x rows cells at most, its
// shape kept. A picture not encoded yet is encoded away from the frame
// (the window is woken when it is done) and drawn then.
func (p *pictures) sixelOf(path string, cols, rows int) string {
	pw, ph := cols*p.cellW, rows*p.cellH
	key := fmt.Sprintf("%s@%dx%d", path, pw, ph)
	p.mu.Lock()
	if s, ok := p.sixel[key]; ok {
		p.mu.Unlock()
		return s
	}
	if p.busy[key] {
		p.mu.Unlock()
		return ""
	}
	if p.busy == nil {
		p.busy = map[string]bool{}
	}
	notify := p.notify
	if notify != nil {
		p.busy[key] = true
	}
	p.mu.Unlock()
	work := func() string {
		s := ""
		if f, err := os.Open(path); err == nil {
			if img, _, err := image.Decode(f); err == nil {
				s = encodeSixel(img, pw, ph)
			}
			f.Close()
		}
		p.mu.Lock()
		if p.sixel == nil || len(p.sixel) > 24 {
			p.sixel = map[string]string{}
		}
		p.sixel[key] = s
		delete(p.busy, key)
		p.mu.Unlock()
		return s
	}
	if notify == nil {
		return work()
	}
	go func() {
		work()
		notify(sixelMsg{})
	}()
	return ""
}

// encodeSixel fits img into pw x ph pixels, its shape kept.
func encodeSixel(img image.Image, pw, ph int) string {
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 || pw < 12 || ph < 12 {
		return ""
	}
	w, h := pw, pw*b.Dy()/b.Dx()
	if h > ph {
		h, w = ph, ph*b.Dx()/b.Dy()
	}
	h -= h % 6
	if w < 6 || h < 6 {
		return ""
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, xdraw.Src, nil)
	flatten(dst)
	var buf bytes.Buffer
	enc := sixel.NewEncoder(&buf)
	enc.Dither = true
	if err := enc.Encode(dst); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

// flatten puts transparent areas on white, as a chart is meant to be seen.
func flatten(img *image.NRGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			if c.A == 255 {
				continue
			}
			a := int(c.A)
			mix := func(v uint8) uint8 { return uint8((int(v)*a + 255*(255-a)) / 255) }
			img.SetNRGBA(x, y, color.NRGBA{mix(c.R), mix(c.G), mix(c.B), 255})
		}
	}
}

func (p *pictures) overlaySixel(frame string, pics []placement) string {
	lines := strings.Split(frame, "\n")
	// the rows of the last frames' pictures are drawn again, so a picture
	// that moved leaves nothing behind
	var cur rowSet
	var sig strings.Builder
	for _, pic := range pics {
		fmt.Fprintf(&sig, "%s@%d,%d,%d,%d;", pic.id, pic.x, pic.y, pic.cols, pic.rows)
		for r := pic.y; r < pic.y+pic.rows; r++ {
			cur.rows = append(cur.rows, r)
		}
	}
	cur.sig = sig.String()
	if len(p.hist) == 0 || p.hist[len(p.hist)-1].sig != cur.sig {
		p.hist = append(p.hist, cur)
		if len(p.hist) > 3 {
			p.hist = p.hist[1:]
		}
	}
	touched := map[int]bool{}
	var all []string
	for _, h := range p.hist {
		all = append(all, h.sig)
		for _, r := range h.rows {
			touched[r] = true
		}
	}
	history := strings.Join(all, "|")
	drawn := map[int]bool{}
	for _, pic := range pics {
		data := p.sixelOf(pic.path, pic.cols, pic.rows)
		last := pic.y + pic.rows - 1
		if data == "" || pic.y < 0 || last >= len(lines) {
			continue
		}
		mark := p.mark("pic"+pic.id, lines[pic.y:last+1], history)
		lines[last] += fmt.Sprintf("\x1b7\x1b[%d;%dH%s\x1b[%dC\x1b8", pic.y+1, pic.x+1, data, mark)
		drawn[last] = true
	}
	for r := range touched {
		if r >= 0 && r < len(lines) && !drawn[r] {
			lines[r] += fmt.Sprintf("\x1b7\x1b[%dC\x1b8", p.markOf(fmt.Sprint("row", r), hash32(history, fmt.Sprint(r))))
		}
	}
	return strings.Join(lines, "\n")
}

// toPNG returns the picture as PNG bytes (it is one already, mostly).
func toPNG(data []byte) ([]byte, image.Config, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, cfg, err
	}
	if format == "png" {
		return data, cfg, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, cfg, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, cfg, err
	}
	return buf.Bytes(), cfg, nil
}
