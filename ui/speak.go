package ui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Read aloud: "chatgpt" plays ChatGPT's own voice (Backend.Speak) with the
// first player found; "susu" hands the words to susu. r again stops it.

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
	state speechState
	gen   int // each start; late results of an older one are dropped
	proc  process
	file  string
	msgID string
}

// speechMsg is what a step of reading aloud reports.
type speechMsg struct {
	gen   int
	proc  process
	file  string
	ended bool
	err   error
}

// readAloud starts reading the selected answer, or stops what is playing.
func (m *window) readAloud() tea.Cmd {
	if m.speech.state != speechIdle {
		m.stopSpeaking()
		return m.say("Stopped reading aloud", false)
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
		m.speech.state = speechPreparing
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
	p, gen := msg.proc, msg.gen
	return func() tea.Msg {
		err := p.Wait()
		return speechMsg{gen: gen, ended: true, err: err}
	}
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
