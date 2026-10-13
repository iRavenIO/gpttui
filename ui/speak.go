package ui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/gpttui/control"
)

// Read aloud: "chatgpt" plays ChatGPT's own voice (Backend.Speak) with the
// first player found; "susu" hands the words to susu. r again pauses it and
// resumes it, R stops it. Pausing freezes the player (SIGSTOP) and resuming
// lets it go on (SIGCONT): one way for every player. What susu reads is in
// susu's queue and cannot be paused here.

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
}

// speechMsg is what a step of reading aloud reports.
type speechMsg struct {
	gen   int
	proc  process
	file  string
	ended bool
	err   error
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
	m.speech.state = speechPreparing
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
		args := append(append([]string{}, player[1:]...), file)
		p, err := sys.Start(player[0], args...)
		if err != nil {
			sys.Remove(file)
			return speechMsg{gen: gen, err: err}
		}
		return speechMsg{gen: gen, proc: p, file: file}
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
	m.speech.state, m.speech.proc, m.speech.file = speechPlaying, msg.proc, msg.file
	if m.speech.paused {
		msg.proc.Pause()
	}
	p, gen := msg.proc, msg.gen
	return func() tea.Msg {
		err := p.Wait()
		return speechMsg{gen: gen, ended: true, err: err}
	}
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
	m.resume()
	return m.say("Reading aloud again", false)
}

// pause freezes the player; while the voice is still on its way, the
// player starts frozen.
func (m *window) pause(by string) {
	if m.speech.proc != nil {
		m.speech.proc.Pause()
	}
	m.speech.paused, m.speech.by = true, by
}

func (m *window) resume() {
	if m.speech.proc != nil {
		m.speech.proc.Resume()
	}
	m.speech.paused, m.speech.by = false, ""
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
			m.resume()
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
