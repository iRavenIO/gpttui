package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gitlab.com/koushamad/gpttui/control"
	"gitlab.com/koushamad/gpttui/engine"
	"gitlab.com/koushamad/gpttui/ui"
	"gitlab.com/koushamad/gpttui/web"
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
	// The log is open before the engine starts, so its one page load is
	// recorded too.
	openLog("")
	defer closeLog()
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
		Log:         logf,
		ReadAloud:   cfg["read_aloud"],
		ControlPath: control.Path(engine.DataDir()),
		Voice:       cfg["voice"],
		HistoryPath: filepath.Join(engine.DataDir(), "cmd_history"),
		CachePath:   cachePath(),
		PinPath:     filepath.Join(engine.DataDir(), "pins.json"),
		PasteAsFile: pasteAsFile(cfg),
		PasteDir:    filepath.Join(engine.DataDir(), "paste"),
		Images:      cfg["images"],
		Previews:    cfg["previews"],
		ImageDir:    filepath.Join(engine.DataDir(), "images"),
		Quit:        hup.Done(),
	})
}

// pasteAsFile is the setting paste_as_file: 2000 unless set, 0 never.
func pasteAsFile(cfg map[string]string) int {
	if v, ok := cfg["paste_as_file"]; ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return 2000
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
// same fields on both sides, and the errors the window acts on are
// translated by uiErr.
type backend struct{ e *engine.Engine }

func uiErr(err error) error {
	if err != nil {
		logErr(err)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, engine.ErrBusy):
		return ui.ErrBusy
	case errors.Is(err, engine.ErrRateLimited):
		return ui.ErrRateLimited
	case errors.Is(err, engine.ErrPageChanged):
		return ui.ErrPageChanged
	}
	return err
}

func (b backend) Conversations(offset, limit int) ([]ui.Conversation, error) {
	cs, err := listPage(b.e, offset, limit)
	out := make([]ui.Conversation, len(cs))
	for i, c := range cs {
		out[i] = ui.Conversation(c)
	}
	return out, uiErr(err)
}

// Title fetches that one conversation (not the list) for its title.
func (b backend) Title(id string) (string, error) {
	t, err := b.e.Thread(id)
	return t.Title, uiErr(err)
}

func (b backend) Open(id string) (ui.Thread, error) {
	t, err := b.e.Open(id)
	ms := make([]ui.Message, len(t.Messages))
	for i, m := range t.Messages {
		ms[i] = ui.Message{ID: m.ID, Role: m.Role, Text: m.Text, Created: m.Created, Images: uiImages(m.Images)}
		for _, a := range m.Attachments {
			ms[i].Attachments = append(ms[i].Attachments, ui.Attachment(a))
		}
	}
	return ui.Thread{ID: t.ID, Title: t.Title, Model: t.Model, Messages: ms, Sources: uiSources(t.Sources)}, uiErr(err)
}

func (b backend) New(temporary bool) error { return uiErr(b.e.New(temporary)) }

func (b backend) Send(text string, files []string) (<-chan ui.Event, error) {
	in, err := b.e.Send(text, files)
	if err != nil {
		return nil, uiErr(err)
	}
	out := make(chan ui.Event, cap(in))
	go func() {
		defer close(out)
		for ev := range in {
			out <- ui.Event{Kind: ev.Kind, ConversationID: ev.ConversationID, MessageID: ev.MessageID, Text: ev.Text, Title: ev.Title, Images: uiImages(ev.Images), Err: ev.Err}
		}
	}()
	return out, nil
}

func uiImages(ims []engine.Image) []ui.Image {
	var out []ui.Image
	for _, im := range ims {
		out = append(out, ui.Image{FileID: im.FileID, W: im.W, H: im.H})
	}
	return out
}

// Image fetches a picture ChatGPT showed (ui.Imager).
func (b backend) Image(fileID string) ([]byte, error) {
	if addr, ok := strings.CutPrefix(fileID, ui.WebImagePrefix); ok {
		// a picture from the web, fetched here and not through the page
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return web.Image(ctx, addr)
	}
	data, err := b.e.Image(fileID)
	return data, uiErr(err)
}

// Preview reads the page a link points to (ui.Previewer).
func (b backend) Preview(addr string) (ui.WebPreview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := web.Fetch(ctx, addr)
	return ui.WebPreview{Site: p.Site, Title: p.Title, Desc: p.Desc, Image: p.Image, IsImage: p.IsImage}, err
}

func (b backend) Stop() error { return uiErr(b.e.Stop()) }

func (b backend) Models() ([]ui.Model, error) {
	ms, err := b.e.Models()
	out := make([]ui.Model, len(ms))
	for i, m := range ms {
		out[i] = ui.Model(m)
	}
	return out, uiErr(err)
}

func (b backend) Speak(conversationID, messageID, voice string) ([]byte, error) {
	audio, err := b.e.Speak(conversationID, messageID, voice)
	return audio, uiErr(err)
}

// SignedIn gives the window the engine's own sentence when signed out.
func (b backend) SignedIn() (bool, string, error) {
	ok, mail, err := b.e.SignedIn()
	if err == nil && !ok {
		err = engine.ErrNotSignedIn
	}
	return ok, mail, uiErr(err)
}

func (b backend) SetModel(slug string) error {
	b.e.SetModel(slug)
	return nil
}

func (b backend) Share(conversationID string) (string, string, error) {
	link, id, err := b.e.Share(conversationID)
	return link, id, uiErr(err)
}

func (b backend) Unshare(shareID string) error { return uiErr(b.e.Unshare(shareID)) }

func (b backend) DictateStart() error { return uiErr(b.e.DictateStart()) }

func (b backend) DictateStop() (string, error) {
	text, err := b.e.DictateStop()
	return text, uiErr(err)
}

func (b backend) VoiceStart() (<-chan ui.VoiceEvent, error) {
	in, err := b.e.VoiceStart()
	if err != nil {
		if errors.Is(err, engine.ErrVoiceCancelled) {
			return nil, ui.ErrVoiceCancelled
		}
		return nil, uiErr(err)
	}
	out := make(chan ui.VoiceEvent, cap(in))
	go func() {
		defer close(out)
		for ev := range in {
			// nil stays nil: it means "the transcript did not change".
			var turns []ui.VoiceTurn
			if ev.Turns != nil {
				turns = make([]ui.VoiceTurn, len(ev.Turns))
				for i, t := range ev.Turns {
					turns[i] = ui.VoiceTurn(t)
				}
			}
			out <- ui.VoiceEvent{State: ev.State, Turns: turns, ConversationID: ev.ConversationID, Err: uiErr(ev.Err)}
		}
	}()
	return out, nil
}

func (b backend) VoiceMute(muted bool) error { return uiErr(b.e.VoiceMute(muted)) }

func (b backend) VoiceEnd() error { return uiErr(b.e.VoiceEnd()) }

// SetTool chooses the page's tool for the next message (ui.Tooler).
func (b backend) SetTool(name string) error { return uiErr(b.e.SetTool(name)) }

// Rename sets a conversation's title (ui.Manager).
func (b backend) Rename(id, title string) error { return uiErr(b.e.Rename(id, title)) }

// Delete deletes a conversation from the account (ui.Manager).
func (b backend) Delete(id string) error { return uiErr(b.e.Delete(id)) }

func uiSources(in map[string]engine.Source) map[string]ui.Source {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]ui.Source, len(in))
	for k, v := range in {
		out[k] = ui.Source(v)
	}
	return out
}

// Sources reads the pages a conversation's answers cite (ui.Sourcer).
func (b backend) Sources(id string) (map[string]ui.Source, error) {
	in, err := b.e.Sources(id)
	return uiSources(in), uiErr(err)
}
