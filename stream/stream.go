// Package stream decodes the ChatGPT conversation SSE stream (delta encoding
// v1) into growing answer text. It is pure: no I/O, only bytes in, updates out.
package stream

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Update is one observable change of the stream.
type Update struct {
	ConversationID, MessageID string
	Text                      string // assistant answer text so far
	Done                      bool   // [DONE] or message_stream_complete seen
	// Title is the new chat's title, set once when the stream names it
	// (event title_generation, sent before message_stream_complete).
	Title string
	// Images are every picture of this answer turn so far: charts made by
	// tools and images the model made.
	Images []Image
}

// Image is a picture held by ChatGPT's file store.
type Image struct {
	FileID string
	W, H   int
}

// Decoder turns raw stream bytes into Updates. Not safe for concurrent use.
type Decoder struct {
	buf    []byte
	convID string

	cur         message // message the delta ops currently apply to
	lastP       string  // string-only deltas repeat the last path and op
	lastO       string
	emittedID   string
	emittedText string
	done        bool

	images     []Image // pictures seen in this turn, once each
	emittedImg int     // how many of them an Update already carried
}

type message struct {
	id, role, ctype, status string
	recipient, channel      string
	hidden                  bool
	endTurn                 bool
	text                    string
}

// answer says whether m is the visible reply: tool calls go to another
// recipient, reasoning has its own channel, and some messages are hidden.
func (m message) answer() bool {
	return m.role == "assistant" && m.ctype == "text" && !m.hidden &&
		(m.recipient == "" || m.recipient == "all") &&
		(m.channel == "" || m.channel == "final")
}

// New returns an empty Decoder.
func New() *Decoder { return &Decoder{} }

type envelope struct {
	Type           string          `json:"type"`
	ConversationID string          `json:"conversation_id"`
	Title          string          `json:"title"`
	P              *string         `json:"p"`
	O              *string         `json:"o"`
	V              json.RawMessage `json:"v"`
}

type op struct {
	P *string         `json:"p"`
	O *string         `json:"o"`
	V json.RawMessage `json:"v"`
}

type wireMessage struct {
	ID     string `json:"id"`
	Author struct {
		Role string `json:"role"`
	} `json:"author"`
	Content struct {
		ContentType string            `json:"content_type"`
		Parts       []json.RawMessage `json:"parts"`
	} `json:"content"`
	Status    string  `json:"status"`
	EndTurn   bool    `json:"end_turn"`
	Recipient string  `json:"recipient"`
	Channel   *string `json:"channel"`
	Metadata  struct {
		Hidden bool `json:"is_visually_hidden_from_conversation"`
	} `json:"metadata"`
}

// Feed takes raw bytes as they arrive (may split lines, even inside a UTF-8
// rune) and returns the updates produced by the lines completed so far.
func (d *Decoder) Feed(chunk []byte) []Update {
	d.buf = append(d.buf, chunk...)
	var out []Update
	for {
		i := bytes.IndexByte(d.buf, '\n')
		if i < 0 {
			break
		}
		line := string(d.buf[:i])
		d.buf = d.buf[i+1:]
		out = d.line(line, out)
	}
	if len(d.buf) == 0 {
		d.buf = nil // let a large consumed buffer be collected
	}
	return out
}

func (d *Decoder) line(line string, out []Update) []Update {
	line = strings.TrimSpace(line) // also drops \r and trailing padding
	rest, ok := strings.CutPrefix(line, "data:")
	if !ok {
		return out // event:, comments and blank separators carry nothing
	}
	payload := strings.TrimSpace(rest)
	if payload == "[DONE]" {
		return d.finish(out)
	}
	var env envelope
	if json.Unmarshal([]byte(payload), &env) != nil {
		return out // malformed or non-object (e.g. "v1"): skip the line
	}
	if env.ConversationID != "" {
		d.convID = env.ConversationID
	}
	if env.Type != "" {
		switch env.Type {
		case "message_stream_complete":
			return d.finish(out)
		case "title_generation":
			if t := strings.TrimSpace(env.Title); t != "" {
				out = append(out, Update{ConversationID: d.convID, MessageID: d.emittedID, Text: d.emittedText, Title: t, Images: append([]Image(nil), d.images...)})
			}
		}
		return out
	}
	d.delta(env)
	return d.emit(out, false)
}

func (d *Decoder) finish(out []Update) []Update {
	if d.done {
		return out
	}
	d.done = true
	return d.emit(out, true)
}

// emit reports the answer when its text changed, or always when done.
func (d *Decoder) emit(out []Update, done bool) []Update {
	text := d.emittedText
	id := d.emittedID
	changed := false
	if d.cur.answer() && d.cur.text != "" &&
		(d.cur.id != d.emittedID || d.cur.text != d.emittedText) {
		id, text, changed = d.cur.id, d.cur.text, true
		d.emittedID, d.emittedText = id, text
	}
	if len(d.images) != d.emittedImg {
		changed = true
		d.emittedImg = len(d.images)
	}
	if !changed && !done {
		return out
	}
	return append(out, Update{ConversationID: d.convID, MessageID: id, Text: text, Done: done, Images: append([]Image(nil), d.images...)})
}

func (d *Decoder) delta(env envelope) {
	if len(env.V) == 0 {
		return
	}
	switch firstByte(env.V) {
	case '[':
		var ops []op
		if json.Unmarshal(env.V, &ops) == nil {
			d.applyOps(ops)
		}
	case '"':
		// String-only delta: repeat the last path and op.
		p, o := d.lastP, d.lastO
		if env.P != nil {
			p = *env.P
		}
		if env.O != nil {
			o = *env.O
		}
		d.apply(p, o, env.V)
	default:
		p, o := "", "add" // {"v":{"message":...}} without p/o starts a message
		if env.P != nil {
			p = *env.P
		}
		if env.O != nil {
			o = *env.O
		}
		d.apply(p, o, env.V)
	}
}

func (d *Decoder) applyOps(ops []op) {
	for _, x := range ops {
		p, o := d.lastP, d.lastO
		if x.P != nil {
			p = *x.P
		}
		if x.O != nil {
			o = *x.O
		}
		d.apply(p, o, x.V)
	}
}

func (d *Decoder) apply(p, o string, v json.RawMessage) {
	if o == "patch" {
		var ops []op
		if json.Unmarshal(v, &ops) == nil {
			d.applyOps(ops)
		}
		return
	}
	d.lastP, d.lastO = p, o

	switch p {
	case "", "/message":
		if o == "add" || o == "replace" {
			d.start(v)
		}
	case "/message/content/parts/0":
		var s string
		if json.Unmarshal(v, &s) != nil {
			return
		}
		if o == "append" {
			d.cur.text += s
		} else if o == "replace" || o == "add" {
			d.cur.text = s
		}
	case "/message/status":
		var s string
		if json.Unmarshal(v, &s) == nil {
			d.cur.status = s
		}
	case "/message/end_turn":
		var b bool
		if json.Unmarshal(v, &b) == nil {
			d.cur.endTurn = b
		}
	case "/message/content/content_type":
		var s string
		if json.Unmarshal(v, &s) == nil {
			d.cur.ctype = s
		}
	case "/message/author/role":
		var s string
		if json.Unmarshal(v, &s) == nil {
			d.cur.role = s
		}
	case "/message/recipient":
		var s string
		if json.Unmarshal(v, &s) == nil {
			d.cur.recipient = s
		}
	case "/message/channel":
		var s *string
		if json.Unmarshal(v, &s) == nil {
			d.cur.channel = ""
			if s != nil {
				d.cur.channel = *s
			}
		}
	case "/message/metadata/is_visually_hidden_from_conversation":
		var b bool
		if json.Unmarshal(v, &b) == nil {
			d.cur.hidden = b
		}
	default:
		// Tool results and image parts can arrive as metadata or parts ops.
		if strings.HasPrefix(p, "/message/metadata") || strings.HasPrefix(p, "/message/content/parts") {
			d.scan(v)
		}
	}
	// Every other path (citations, widgets) is irrelevant here.
}

// scan collects the pictures inside a JSON value of the current message:
// tool images (image_url "sediment://...") and image_asset_pointer parts.
func (d *Decoder) scan(v json.RawMessage) {
	if d.cur.role != "tool" && d.cur.role != "assistant" {
		return
	}
	var x any
	if json.Unmarshal(v, &x) != nil {
		return
	}
	d.walk(x)
}

func (d *Decoder) walk(x any) {
	switch t := x.(type) {
	case []any:
		for _, e := range t {
			d.walk(e)
		}
	case map[string]any:
		ref, _ := t["image_url"].(string)
		if ref == "" {
			ref, _ = t["asset_pointer"].(string)
		}
		if id := FileID(ref); id != "" {
			w, _ := t["width"].(float64)
			h, _ := t["height"].(float64)
			d.addImage(Image{FileID: id, W: int(w), H: int(h)})
		}
		for _, e := range t {
			switch e.(type) {
			case []any, map[string]any:
				d.walk(e)
			}
		}
	}
}

func (d *Decoder) addImage(im Image) {
	for i, o := range d.images {
		if o.FileID == im.FileID {
			if o.W == 0 && o.H == 0 {
				d.images[i] = im
			}
			return
		}
	}
	d.images = append(d.images, im)
}

// FileID returns the file id of a "sediment://<id>" or "file-service://<id>"
// reference, or "" for anything else.
func FileID(ref string) string {
	for _, p := range []string{"sediment://", "file-service://"} {
		if id, ok := strings.CutPrefix(ref, p); ok {
			return id
		}
	}
	return ""
}

// start handles an object holding "message" and optionally "conversation_id".
func (d *Decoder) start(v json.RawMessage) {
	if firstByte(v) != '{' {
		return
	}
	var w struct {
		Message        *wireMessage `json:"message"`
		ConversationID string       `json:"conversation_id"`
	}
	if json.Unmarshal(v, &w) != nil {
		return
	}
	if w.ConversationID != "" {
		d.convID = w.ConversationID
	}
	if w.Message == nil {
		return
	}
	m := message{
		id:      w.Message.ID,
		role:    w.Message.Author.Role,
		ctype:   w.Message.Content.ContentType,
		status:  w.Message.Status,
		endTurn: w.Message.EndTurn,

		recipient: w.Message.Recipient,
		hidden:    w.Message.Metadata.Hidden,
	}
	if w.Message.Channel != nil {
		m.channel = *w.Message.Channel
	}
	if len(w.Message.Content.Parts) > 0 {
		var s string
		if json.Unmarshal(w.Message.Content.Parts[0], &s) == nil {
			m.text = s
		}
	}
	d.cur = m
	d.scan(v) // metadata and parts hold the pictures
}

func firstByte(b json.RawMessage) byte {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return 0
	}
	return b[0]
}
