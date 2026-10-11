package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"gitlab.com/koushamad/gpttui/engine"
	"gitlab.com/koushamad/gpttui/ui"
)

// runWindow starts the engine, opens the window and shuts the engine down
// when the window closes. Bubble Tea handles SIGINT and SIGTERM itself; a
// closed terminal (SIGHUP) asks the window to quit, so the deferred
// clean-up runs in every case.
func runWindow() error {
	hup, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP)
	defer stop()
	release, err := engine.LockWindow()
	if err != nil {
		return err
	}
	defer release()
	if err := engine.Setup(false, printProgress); err != nil {
		return err
	}
	e, err := engine.Start()
	if err != nil {
		return err
	}
	ok, _, err := e.SignedIn()
	if err == nil && !ok {
		// The first sign-in: open the window instead of a chat that can only
		// say "not signed in".
		e.Close()
		engine.Shutdown()
		fmt.Println("gpttui: not signed in to ChatGPT yet")
		if err := login(); err != nil {
			return err
		}
		if e, err = engine.Start(); err != nil {
			return err
		}
	}
	defer engine.Shutdown()
	defer e.Close()
	cfg := loadConfig()
	return ui.Run(backend{e}, ui.Options{
		ReadAloud:   cfg["read_aloud"],
		Voice:       cfg["voice"],
		HistoryPath: filepath.Join(engine.DataDir(), "cmd_history"),
		Quit:        hup.Done(),
	})
}

// configPath is ~/.config/gpttui/config: "key = value" lines, # comments.
func configPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(d, "gpttui", "config")
}

func loadConfig() map[string]string {
	cfg := map[string]string{}
	f, err := os.Open(configPath())
	if err != nil {
		return cfg
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			cfg[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return cfg
}

// backend adapts the engine to the window's interface; the types carry the
// same fields on both sides.
type backend struct{ e *engine.Engine }

func (b backend) Conversations(offset, limit int) ([]ui.Conversation, error) {
	cs, err := b.e.Conversations(offset, limit)
	out := make([]ui.Conversation, len(cs))
	for i, c := range cs {
		out[i] = ui.Conversation(c)
	}
	return out, err
}

func (b backend) Open(id string) (ui.Thread, error) {
	t, err := b.e.Open(id)
	ms := make([]ui.Message, len(t.Messages))
	for i, m := range t.Messages {
		ms[i] = ui.Message(m)
	}
	return ui.Thread{ID: t.ID, Title: t.Title, Model: t.Model, Messages: ms}, err
}

func (b backend) New(temporary bool) error { return b.e.New(temporary) }

func (b backend) Send(text string) (<-chan ui.Event, error) {
	in, err := b.e.Send(text)
	if err != nil {
		return nil, err
	}
	out := make(chan ui.Event, cap(in))
	go func() {
		defer close(out)
		for ev := range in {
			out <- ui.Event(ev)
		}
	}()
	return out, nil
}

func (b backend) Stop() error { return b.e.Stop() }

func (b backend) Models() ([]ui.Model, error) {
	ms, err := b.e.Models()
	out := make([]ui.Model, len(ms))
	for i, m := range ms {
		out[i] = ui.Model(m)
	}
	return out, err
}

func (b backend) Speak(conversationID, messageID, voice string) ([]byte, error) {
	return b.e.Speak(conversationID, messageID, voice)
}

// SignedIn gives the window the engine's own sentence when signed out.
func (b backend) SignedIn() (bool, string, error) {
	ok, mail, err := b.e.SignedIn()
	if err == nil && !ok {
		err = engine.ErrNotSignedIn
	}
	return ok, mail, err
}

func (b backend) SetModel(slug string) error {
	b.e.SetModel(slug)
	return nil
}
