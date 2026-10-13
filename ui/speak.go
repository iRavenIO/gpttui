package ui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/gpttui/control"
)

// Read aloud: "chatgpt" plays ChatGPT's own voice (Backend.Speak) with the
// first player found; "susu" hands the words to susu. r again pauses it and
// resumes it, R stops it, < and > go 5 s back and on. Pausing ends the
// player and keeps the place; resuming starts it again there (mpv --start,
// ffplay -ss), the same way seeking does. A frozen player (SIGSTOP) must not
// be left behind: PipeWire waits for its stream every cycle, and all sound
// on that output stops while it is frozen. Only afplay, which cannot start
// inside a file and plays through CoreAudio (no shared graph), is frozen
// (SIGSTOP) and let go on (SIGCONT). What susu reads is in susu's queue and
// cannot be paused or moved here.

// playersFor lists the players to try, in order; the file's name goes
// last. Only players that decode AAC: pw-play and paplay use libsndfile,
// which cannot.
func playersFor(goos string) [][]string {
	mpv := []string{"mpv", "--no-video", "--really-quiet"}
	ffplay := []string{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet"}
	if goos == "darwin" {
		return [][]string{{"afplay"}, mpv, ffplay}
	}
	return [][]string{mpv, ffplay}
}

// process is a started program.
type process interface {
	Wait() error
	Kill() error
	Pause() error
	Resume() error
}

// system is how the window starts programs and writes temporary files, so
// tests never start a real player or susu.
type system interface {
	LookPath(name string) (string, error)
	Start(name string, args ...string) (process, error)
	TempFile(data []byte) (string, error)
	Remove(path string)
}

type realSystem struct{}

type execProcess struct{ cmd *exec.Cmd }

func (p execProcess) Wait() error { return p.cmd.Wait() }
func (p execProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}
func (p execProcess) Pause() error  { return p.signal(syscall.SIGSTOP) }
func (p execProcess) Resume() error { return p.signal(syscall.SIGCONT) }
func (p execProcess) signal(sig syscall.Signal) error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Signal(sig)
}

func (realSystem) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (realSystem) Start(name string, args ...string) (process, error) {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return execProcess{cmd}, nil
}

func (realSystem) TempFile(data []byte) (string, error) {
	f, err := os.CreateTemp("", "gpttui-*.aac")
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (realSystem) Remove(path string) { os.Remove(path) }

type speechState int

const (
	speechIdle speechState = iota
	speechPreparing
	speechPlaying
)

type speech struct {
	state  speechState
	gen    int // each start; late results of an older one are dropped
	proc   process
	file   string
	msgID  string
	susu   bool   // susu reads it: no pause here
	paused bool   // while preparing too: the player then starts paused
	by     string // who paused it: control.ByYou or control.ByTool

	player []string      // the player's command, to start it again at a place
	at     time.Duration // the place when the player last started or paused
	since  time.Time     // when the player last went on; zero while paused
	length time.Duration // the audio's length; 0 when unknown
	tick   int           // the tick that redraws the place; older ones stop
}

// seekStep is how far < and > move.
const seekStep = 5 * time.Second

// playerArgs is the command that plays file from place at.
func playerArgs(player []string, file string, at time.Duration) []string {
	args := append([]string{}, player...)
	if at > 0 {
		sec := strconv.FormatFloat(at.Seconds(), 'f', 3, 64)
		switch player[0] {
		case "mpv":
			args = append(args, "--start="+sec)
		case "ffplay":
			args = append(args, "-ss", sec)
		}
	}
	return append(args, file)
}

func canSeek(player []string) bool {
	return len(player) > 0 && (player[0] == "mpv" || player[0] == "ffplay")
}

// adtsLength is how long ADTS AAC audio plays: 1024 samples a frame. 0 when
// data is not ADTS.
func adtsLength(data []byte) time.Duration {
	rates := []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}
	samples, rate := 0, 0
	for i := 0; i+7 <= len(data); {
		if data[i] != 0xFF || data[i+1]&0xF0 != 0xF0 {
			return 0
		}
		ri := int(data[i+2]>>2) & 0x0F
		n := int(data[i+3]&0x03)<<11 | int(data[i+4])<<3 | int(data[i+5])>>5
		if ri >= len(rates) || n < 7 {
			return 0
		}
		if rate != 0 && rate != rates[ri] {
			return 0
		}
		rate = rates[ri]
		samples += (int(data[i+6]&0x03) + 1) * 1024
		i += n
	}
	if rate == 0 {
		return 0
	}
	return time.Duration(samples) * time.Second / time.Duration(rate)
}

// position is the place being read now.
func (m *window) position() time.Duration {
	p := m.speech.at
	if !m.speech.since.IsZero() {
		p += m.now().Sub(m.speech.since)
	}
	if m.speech.length > 0 && p > m.speech.length {
		p = m.speech.length
	}
	return max(p, 0)
}

// speechMsg is what a step of reading aloud reports.
type speechMsg struct {
	gen    int
	proc   process
	file   string
	length time.Duration
	ended  bool
	err    error
}

// speechTickMsg redraws the place being read.
type speechTickMsg struct{ gen, tick int }

// speechTick starts the one tick that redraws the place while it plays.
func (m *window) speechTick() tea.Cmd {
	m.speech.tick++
	gen, tick := m.speech.gen, m.speech.tick
	return tea.Tick(time.Second/2, func(time.Time) tea.Msg { return speechTickMsg{gen, tick} })
}

func (m *window) speechTicked(msg speechTickMsg) tea.Cmd {
	if msg.gen != m.speech.gen || msg.tick != m.speech.tick || m.speech.state != speechPlaying || m.speech.paused {
		return nil
	}
	return m.speechTick()
}

// readAloud starts reading the selected answer, or pauses or resumes what
// is being read.
func (m *window) readAloud() tea.Cmd {
	if m.speech.state != speechIdle {
		if m.speech.paused {
			return m.resumeSpeaking()
		}
		return m.pauseSpeaking()
	}
	msg, ok := m.selected()
	if !ok || strings.TrimSpace(msg.Text) == "" {
		return m.say("Nothing to read: choose a message first", true)
	}
	if m.streaming() && m.msgSel == len(m.thread.Messages)-1 {
		return m.say("Wait until the answer is complete", true)
	}
	m.speech.gen++
	gen := m.speech.gen
	m.speech.msgID = msg.ID
	if m.opts.ReadAloud == "susu" {
		text := plainText(renderWidgets(msg.Text, nil, true))
		if text == "" {
			return m.say("Nothing to read in this message", true)
		}
		sys := m.sys
		m.speech.state, m.speech.susu = speechPreparing, true
		return func() tea.Msg {
			p, err := sys.Start("susu", "say", text)
			return speechMsg{gen: gen, proc: p, err: err}
		}
	}
	if msg.ID == "" || m.thread.ID == "" {
		return m.say("This message cannot be read aloud yet; open the conversation again", true)
	}
	player, err := m.findPlayer()
	if err != nil {
		return m.fail(err)
	}
	m.speech.state, m.speech.player = speechPreparing, player
	b, sys, cid, mid, voice := m.b, m.sys, m.thread.ID, msg.ID, m.voice
	return func() tea.Msg {
		audio, err := b.Speak(cid, mid, voice)
		if err != nil {
			return speechMsg{gen: gen, err: err}
		}
		file, err := sys.TempFile(audio)
		if err != nil {
			return speechMsg{gen: gen, err: err}
		}
		args := playerArgs(player, file, 0)
		p, err := sys.Start(args[0], args[1:]...)
		if err != nil {
			sys.Remove(file)
			return speechMsg{gen: gen, err: err}
		}
		return speechMsg{gen: gen, proc: p, file: file, length: adtsLength(audio)}
	}
}

type noPlayerError struct{}

func (noPlayerError) Error() string {
	if runtime.GOOS == "darwin" {
		return "no audio player found: afplay is missing; install mpv or ffmpeg (ffplay)"
	}
	return "no audio player found: install mpv or ffmpeg (ffplay)"
}

func (m *window) findPlayer() ([]string, error) {
	for _, p := range playersFor(runtime.GOOS) {
		if _, err := m.sys.LookPath(p[0]); err == nil {
			return p, nil
		}
	}
	return nil, noPlayerError{}
}

func (m *window) speechUpdate(msg speechMsg) tea.Cmd {
	if msg.gen != m.speech.gen {
		// an older start: stop and clean it up
		if msg.proc != nil && !msg.ended {
			msg.proc.Kill()
		}
		if msg.file != "" {
			m.sys.Remove(msg.file)
		}
		return nil
	}
	if msg.ended {
		if m.speech.file != "" {
			m.sys.Remove(m.speech.file)
		}
		m.speech = speech{gen: m.speech.gen}
		if msg.err != nil {
			return m.fail(fmt.Errorf("the player stopped: %w", msg.err))
		}
		return nil
	}
	if msg.err != nil {
		m.speech = speech{gen: m.speech.gen}
		return m.fail(msg.err)
	}
	m.speech.state, m.speech.proc, m.speech.file, m.speech.length = speechPlaying, msg.proc, msg.file, msg.length
	m.speech.at = 0
	if !m.speech.paused {
		m.speech.since = m.now()
		return tea.Batch(m.waitPlayer(), m.speechTick())
	}
	if canSeek(m.speech.player) {
		msg.proc.Kill() // paused while preparing: resume starts it at 0
		m.speech.proc = nil
		return nil
	}
	msg.proc.Pause()
	return m.waitPlayer()
}

// waitPlayer reports when the player ends.
func (m *window) waitPlayer() tea.Cmd {
	p, gen := m.speech.proc, m.speech.gen
	return func() tea.Msg {
		err := p.Wait()
		return speechMsg{gen: gen, ended: true, err: err}
	}
}

// seek moves the place being read by d (absolute: to d).
func (m *window) seek(d time.Duration, absolute bool) tea.Cmd {
	switch {
	case m.speech.state == speechIdle:
		return m.say("Nothing is being read aloud", true)
	case m.speech.susu:
		return m.say("susu reads this one: it cannot be moved in gpttui", true)
	case m.speech.state == speechPreparing:
		return m.say("Wait until the voice plays", true)
	case !canSeek(m.speech.player):
		return m.say("Moving needs mpv or ffplay; "+m.speech.player[0]+" cannot start inside the audio", true)
	}
	to := m.position() + d
	if absolute {
		to = d
	}
	to = max(to, 0)
	if m.speech.length > 0 && to >= m.speech.length {
		m.stopSpeaking()
		return m.say("Reached the end", false)
	}
	// the old player ends; its end is dropped by the new gen. While paused
	// no new one starts: resume starts it at the new place.
	if m.speech.proc != nil {
		m.speech.proc.Kill()
	}
	m.speech.gen++
	m.speech.proc, m.speech.at, m.speech.since = nil, to, time.Time{}
	if m.speech.paused {
		return m.say("At "+clock(to)+" (paused)", false)
	}
	return tea.Batch(m.playFrom(to), m.say("At "+clock(to), false))
}

// playFrom starts the player at place to.
func (m *window) playFrom(to time.Duration) tea.Cmd {
	args := playerArgs(m.speech.player, m.speech.file, to)
	p, err := m.sys.Start(args[0], args[1:]...)
	if err != nil {
		m.stopSpeaking()
		return m.fail(err)
	}
	m.speech.proc, m.speech.at, m.speech.since = p, to, m.now()
	return tea.Batch(m.waitPlayer(), m.speechTick())
}

// clock is d as m:ss.
func clock(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// parsePlace reads :seek's argument: +10, -5 (seconds, relative), 80 or
// 1:20 (absolute).
func parsePlace(s string) (d time.Duration, absolute bool, ok bool) {
	sign := 0
	switch {
	case strings.HasPrefix(s, "+"):
		sign, s = 1, s[1:]
	case strings.HasPrefix(s, "-"):
		sign, s = -1, s[1:]
	}
	min, sec, hasMin := strings.Cut(s, ":")
	if !hasMin {
		min, sec = "0", s
	}
	mn, err1 := strconv.Atoi(min)
	sc, err2 := strconv.ParseFloat(sec, 64)
	if err1 != nil || err2 != nil || mn < 0 || sc < 0 || (hasMin && sc >= 60) {
		return 0, false, false
	}
	d = time.Duration(mn)*time.Minute + time.Duration(sc*float64(time.Second))
	if sign == 0 {
		return d, true, true
	}
	return time.Duration(sign) * d, false, true
}

// readStop is R: stop reading aloud.
func (m *window) readStop() tea.Cmd {
	if m.speech.state == speechIdle {
		return m.say("Nothing is being read aloud", true)
	}
	m.stopSpeaking()
	return m.say("Stopped reading aloud", false)
}

func (m *window) pauseSpeaking() tea.Cmd {
	switch {
	case m.speech.state == speechIdle:
		return m.say("Nothing is being read aloud", true)
	case m.speech.susu:
		return m.say("susu reads this one: pause it in susu, or R stops it", true)
	case m.speech.paused:
		return nil
	}
	m.pause(control.ByYou)
	return m.say("Paused: r resumes, R stops", false)
}

func (m *window) resumeSpeaking() tea.Cmd {
	if !m.speech.paused {
		return nil
	}
	return tea.Batch(m.resume(), m.say("Reading aloud again", false))
}

// pause ends the player and keeps the place (afplay: freezes it); while
// the voice is still on its way, the player starts paused.
func (m *window) pause(by string) {
	m.speech.at, m.speech.since = m.position(), time.Time{}
	if m.speech.proc != nil {
		if canSeek(m.speech.player) {
			// its end is dropped by the new gen; resume starts it again
			m.speech.proc.Kill()
			m.speech.gen++
			m.speech.proc = nil
		} else {
			m.speech.proc.Pause()
		}
	}
	m.speech.paused, m.speech.by = true, by
}

func (m *window) resume() tea.Cmd {
	m.speech.paused, m.speech.by = false, ""
	if m.speech.proc == nil {
		if m.speech.state == speechPlaying && m.speech.file != "" {
			return m.playFrom(m.speech.at) // moved while paused
		}
		return nil
	}
	m.speech.proc.Resume()
	m.speech.since = m.now()
	return m.speechTick()
}

// controlMsg is a request from another program (control.Listen); the
// answer goes back on reply.
type controlMsg struct {
	cmd   string
	reply chan control.Reply
}

// control answers a request: status, pause what plays, play again what a
// request paused. A pause made in the window is never undone by a request.
func (m *window) control(cmd string) control.Reply {
	changed := false
	switch cmd {
	case control.Pause:
		if m.speech.state != speechIdle && !m.speech.paused && !m.speech.susu {
			m.pause(control.ByTool)
			changed = true
		}
	case control.Play:
		if m.speech.paused && m.speech.by == control.ByTool {
			m.controlCmd = m.resume() // the window runs it (Update)
			changed = true
		}
	}
	r := control.Reply{State: control.Idle, Changed: changed}
	switch {
	case m.speech.state == speechIdle:
		return r
	case m.speech.paused:
		r.State, r.By = control.Paused, m.speech.by
	case m.speech.state == speechPreparing:
		r.State = control.Preparing
	default:
		r.State = control.Playing
	}
	r.Player = "chatgpt"
	if m.speech.susu {
		r.Player = "susu"
	} else if m.speech.state == speechPlaying {
		r.Position, r.Length = m.position().Seconds(), m.speech.length.Seconds()
	}
	if cmd == control.Pause && !changed && r.State != control.Paused {
		r.Error = "susu reads this one; it cannot be paused in gpttui"
	}
	return r
}

// stopSpeaking kills what is playing and removes its file.
func (m *window) stopSpeaking() {
	if m.speech.proc != nil {
		m.speech.proc.Kill()
	}
	if m.speech.file != "" {
		m.sys.Remove(m.speech.file)
	}
	m.speech = speech{gen: m.speech.gen + 1}
}
