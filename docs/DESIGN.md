# gpttui design

ChatGPT in the terminal. A hidden Chrome for Testing, signed in to chatgpt.com
as the user, does the work; gpttui is the face. Same technique as amtui.
One engine only: the browser. There is no OpenAI API engine.

Module `gitlab.com/koushamad/gpttui`, Go 1.27.1, MIT. Must build for
linux/{amd64,arm64} and darwin/{amd64,arm64}.

## Facts measured on 2026-10-11 (spike)

- Plain `--headless=new` gets a Cloudflare "Just a moment..." page. With
  `--user-agent` set to the normal Chrome string (the real one with
  `HeadlessChrome` replaced by `Chrome`) plus
  `--disable-blink-features=AutomationControlled` and `--window-size=1400,1000`
  the page loads and stays signed in. A narrow window gives the mobile layout;
  keep 1400x1000.
- Signed in or not: `GET /api/auth/session` (same origin, cookies) returns
  JSON with `accessToken` when signed in. Every backend call needs header
  `Authorization: Bearer <accessToken>`. The token never leaves the page:
  backend calls are made by `fetch` INSIDE the page.
- `GET /backend-api/conversations?offset=0&limit=28&order=updated` returns
  `{items:[{id,title,create_time,update_time,is_archived,pinned_time,...}],total,...}`.
  `total` is not reliable (often offset+len+1): it is not read. A full page
  means there may be more; the sidebar shows the loaded count ("28+").
- `GET /backend-api/conversation/<id>` returns `{title, default_model_slug, mapping:{nodeId:{message,parent,children}}, current_node, ...}`.
  The visible thread is the path from `current_node` up through `parent`;
  show messages whose author.role is user or assistant, content_type `text`
  (parts joined), skip `metadata.is_visually_hidden_from_conversation`.
- `GET /backend-api/models` returns `{models:[{slug,title,description,...}], ...}`.
- Read aloud: `GET /backend-api/synthesize?message_id=<mid>&conversation_id=<cid>&voice=<voice>&format=aac`
  returns `audio/aac` (about 5 MB for a short answer). Played with afplay,
  mpv or ffplay (see Read aloud). pw-play and paplay cannot: libsndfile has
  no AAC.
- Sending: the composer is a contenteditable DIV (`#prompt-textarea` or the
  first `[contenteditable=true]` in the main form). Focus it, CDP
  `Input.insertText`, then click `button[aria-label="Send"]` (fallback
  `form button[type=submit]`). Enter by key event does NOT send.
- Temporary chat: navigate to `https://chatgpt.com/?temporary-chat=true`.
  Open a conversation: navigate to `https://chatgpt.com/c/<id>`. New chat:
  `https://chatgpt.com/`. A chosen model adds `model=<slug>` to the new or
  temporary chat's query.
- The answer: the page POSTs `/backend-api/f/conversation` and reads a
  server-sent-event stream. We wrap `window.fetch` (installed with
  `Page.addScriptToEvaluateOnNewDocument`), `tee()` the body for requests
  whose path matches `answerPath` (`/backend-api/(f/)?conversation$`, one
  Go constant put into the hook), and push decoded text chunks to Go
  through `Runtime.addBinding("__gptEmit")` (`Runtime.bindingCalled`
  events). The pump follows the first such stream that is a POST. The
  reader runs in try/finally, so `end` is always sent, with the error's
  name when the stream was aborted (Stop) or broke.
  A real stream is in `testdata/stream-v1.txt`.
- Stream format (`event: delta_encoding` / `data: "v1"`): SSE lines.
  `data:` payloads are either `[DONE]`, a typed object
  (`{"type":"message_stream_complete"...}`, `resume_conversation_token`,
  `conversation_detail_metadata`, ...; ignore unknown types), or a delta:
  - `{"p":"","o":"add","v":{"message":{...},"conversation_id":...}}` starts a message,
  - `{"v":{"message":{...}}}` (no p/o) also starts a message (o=add, p=""),
  - `{"o":"patch","v":[{p,o,v},...]}` and `{"v":[{p,o,v},...]}` apply a batch,
  - `{"p":"/message/content/parts/0","o":"append","v":"text"}` single op,
  - `{"v":"text"}` (string only) repeats the LAST p and o (append).
  Ops: add, append, replace, patch. We only need: current message id, author
  role, content_type, `status`, `end_turn`, `recipient`, `channel`,
  `metadata.is_visually_hidden_from_conversation` and
  `/message/content/parts/0` text. The answer is the message with
  author.role=assistant, content_type=text, recipient `all` (or none), not
  hidden, and channel none or `final`. Tool calls (another recipient),
  reasoning (another channel), hidden, system and `model_editable_context`
  messages are skipped.
  Conversation id comes from the `conversation_id` fields.

## Layout

```
gpttui/
  main.go          CLI dispatch and usage (like amtui main.go)
  engine/          Chrome for Testing setup + launch, CDP client, bridge JS, login
  stream/          SSE + delta v1 decoder (pure, no I/O)
  ui/              Bubble Tea window
  docs/DESIGN.md   this file
  testdata/stream-v1.txt
```

Data dir: `~/.local/share/gpttui` (Linux) and
`~/Library/Application Support/gpttui` (macOS); profile in `<data>/chromium`,
engine in `<data>/engine`, log `<data>/engine.log`, settings
`~/.config/gpttui/config` (key = value lines), command history
`<data>/cmd_history`. Debug port 9445 on 127.0.0.1 only (amtui uses 9333).
The window writes its pid to `<data>/window.pid` while open (a stale pid
does not count); `gpttui login` and a second window refuse while it is
there. `engine.log` is 0600.

## Package engine (contract)

Ported from amtui (`engine.go`, `deps_linux.go`, `backend.go`), adapted:

```go
package engine

type Conversation struct { ID, Title string; Updated time.Time; Pinned, Archived bool }
type Message struct { ID, Role, Text string; Created time.Time }  // Role: "user" | "assistant"
type Thread struct { ID, Title, Model string; Messages []Message } // Model: default_model_slug
type Model struct { Slug, Title, Description string }

// Event is what Send streams back.
type Event struct {
    Kind string // "start" | "delta" | "done" | "error"
    ConversationID, MessageID string
    Text  string // full answer text so far (not just the new piece)
    Err   error
}

func Setup(update bool, progress func(string)) error // get Chrome for Testing once; reuse amtui's if present and same platform
func Start() (*Engine, error)         // the window: start hidden Chrome if needed, attach to its main page; prints nothing
func StartTab(ctx context.Context) (*Engine, error) // a command: a page of its own (Target.createTarget), closed by Close
func (e *Engine) SignedIn() (bool, string /*email*/, error)
func (e *Engine) Conversations(offset, limit int) ([]Conversation, error) // a full page: maybe more
func (e *Engine) Thread(id string) (Thread, error)    // fetch only; the page stays
func (e *Engine) Open(id string) (Thread, error)      // navigate to /c/<id> (so Send continues it) and fetch
func (e *Engine) New(temporary bool) error            // navigate to a new (or temporary) chat, with the chosen model
func (e *Engine) SetModel(slug string)                // model for the chats New opens
func (e *Engine) Send(text string) (<-chan Event, error)
func (e *Engine) Stop() error                         // click the stop button and end the pump (grace 3 s)
func (e *Engine) Models() ([]Model, error)
func (e *Engine) Speak(conversationID, messageID, voice string) ([]byte, error) // aac bytes
func (e *Engine) Close()                              // close the connection (and its own page), leave Chrome running
func Shutdown()                                       // Browser.close
func Login(opened func()) (bool, error)               // visible --app window until /api/auth/session has accessToken; refuses while a window is open
func LockWindow() (release func(), err error)         // the window's pid mark
```

Rules: `Send` uses `stream.Decoder` to turn chunks into Events; `Text` is
the whole answer so far. One page mutex is held by every navigation, the
submit and the whole life of a Send: a second request gets `ErrBusy`
instead of cutting the answer off. The pump ends on: the decoder's done;
`end` (with text: done, also after a stop or abort; without text: an
error; a non-200 status: a refusal sentence); Stop plus 3 s without an
`end` (done with the text so far); the CDP connection closing (error at
once); 90 s of silence. Navigation waits for the new loader's `load`
lifecycle event and returns `Page.navigate`'s errorText at once. Errors are plain sentences for the user. The
bridge JS lives in one Go const like amtui's `bridgeJS` (`window.__gpt`), and
every call is `Runtime.evaluate` with awaitPromise/returnByValue. Large
binary results (audio) come back base64. The access token is never returned
to Go, never logged. If `SignedIn` is false the CLI says
`Not signed in to ChatGPT. Run: gpttui login`. If the page shows the
Cloudflare title "Just a moment..." for more than 20 s, report it and say
`gpttui login` opens a window to pass it.

## Package stream (contract)

```go
package stream
type Decoder struct{ ... }
func New() *Decoder
// Feed takes raw bytes as they arrive (may split lines anywhere) and returns
// updates produced by complete lines.
func (d *Decoder) Feed(chunk []byte) []Update
type Update struct {
    ConversationID, MessageID string
    Text  string // assistant answer text so far
    Done  bool   // [DONE] or message_stream_complete seen
}
```

Tests: replay `testdata/stream-v1.txt` in random chunk sizes; the final text
must be the poem plus the Go code block exactly as in the fixture; unknown
event types and ops are ignored without error.

Rendering belongs to ui (glamour); stream stays pure.

## Package ui (contract)

Bubble Tea + lipgloss, look of amtui/caltui (rounded panels, Omarchy theme
colours via tuikit/ui theme), works fully by keyboard, mouse is extra.
Markdown rendered with `github.com/charmbracelet/glamour` (code blocks
highlighted), wrapping at the pane width.

Panels: left sidebar (conversations, newest first, pinned on top, `/`
filters), right chat pane (thread, answer streams live), bottom composer
(multi-line; Enter sends, Alt+Enter newline). Status line shows the model
(the chosen one, else the conversation's default, else "auto"),
temporary flag and signed-in email.

Keys (normal mode; `i` or Tab goes to the composer, Esc back):
`j/k` move, `gg/G`, `h/l` or Tab switch panes, `Enter` open conversation,
`n` new chat, `t` new temporary chat, `y` copy the selected answer,
`Y` copy its last code block, `1y`..`9y` copy code block N of it,
`r` read the selected answer aloud (again stops it), `s` stop generating,
`/` search conversations, `:` command line (tuikit/cmdline: `:new`,
`:temp`, `:open TITLE`, `:model SLUG`, `:voice NAME`, `:copy [N]`,
`:read`, `:quit`), `?` full help, `q` quit. Mouse: click a conversation to
open, click a message to select it. Copy goes through tuikit/clip.

Read aloud: setting `read_aloud = chatgpt|susu` (default chatgpt). chatgpt
plays `Engine.Speak` audio with the first player found: macOS afplay, mpv,
ffplay; Linux mpv, ffplay (`-nodisp -autoexit -loglevel quiet`). The aac
goes to a temp file, deleted after; a player that fails says so in the
status line. susu runs `susu say TEXT`.

One page-busy state covers opening a conversation, a new chat and an
answer being written; sending, opening and new chat are refused with a
status message while it is set. A message Send refuses leaves the thread
and its text goes back into the composer. Keys typed fast arrive as one
message with several runes ("1y"); normal mode takes them one by one.
Sidebar rows measure the drawn (shaped, visual order) title, so the dates
line up for Persian titles too.

## CLI

```
gpttui                 the window
gpttui login           sign in once (window closes itself when you are in)
gpttui setup [--update]
gpttui ask [--temp] [--chat ID] TEXT   send, print the answer as it streams (plain text)
gpttui list [--json]   conversations
gpttui show ID [--json]
gpttui models [--json]
gpttui stop            shut the hidden browser down
gpttui version
```

The window keeps the engine running while open and shuts it down on quit
(like amtui without --keep); a closed terminal (SIGHUP) quits it the same
way. `ask/list/show/models` start it if needed, work in a page of their
own (closed afterwards, so the window's page is never touched) and leave
the browser running only if it was already running. SIGINT, SIGTERM and
SIGHUP stop a running answer, close the page, shut a browser they started
down and exit 130. Progress lines go to stderr.

## Out of scope for phase 1

Push-to-talk, live voice mode, file uploads, images, projects, packaging,
susu skill. Design must not block them (Engine is the only place that
touches the page).
