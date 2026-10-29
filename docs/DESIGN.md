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
- Addresses: a temporary chat is `https://chatgpt.com/?temporary-chat=true`,
  a conversation `https://chatgpt.com/c/<id>`, a new chat
  `https://chatgpt.com/`. gpttui reaches them by the app's own navigation,
  never by loading them (see "The page is never reloaded").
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
  listcache/       the conversation list saved on disk, shared by window and CLI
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
func (e *Engine) Open(id string) (Thread, error)      // show /c/<id> by the app's navigation (so Send continues it) and fetch
func (e *Engine) New(temporary bool) error            // the app's New chat (and temporary chat switch), with the chosen model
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
once); 90 s of silence. The one page load (`loadPage`) waits for the new
loader's `load` lifecycle event and returns `Page.navigate`'s errorText at
once. Errors are plain sentences for the user. The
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
`:read`, `:quit`), `?` full help, `:q` quit (not `q` alone). Mouse: click a conversation to
open, click a message to select it. Copy goes through tuikit/clip.

Read aloud: setting `read_aloud = chatgpt|susu` (default chatgpt). chatgpt
plays `Engine.Speak` audio with the first player found: macOS afplay, mpv,
ffplay; Linux mpv, ffplay (`-nodisp -autoexit -loglevel quiet`). The aac
goes to a temp file, deleted after; a player that fails says so in the
status line. susu runs `susu say TEXT`. `r` while reading pauses and resumes,
`R` stops: pausing freezes the player (SIGSTOP) and resuming continues it
(SIGCONT), one way for every player. A pause asked while the voice is still
being fetched starts the player frozen. susu's reading cannot be paused here.
Seeking (`<` `>` 5 s, `:seek +N|-N|M:SS`): the window keeps the place (where
the player last started or paused, plus the time it has run since) and
starts the player again there (mpv `--start=S`, ffplay `-ss S`; afplay
cannot, so it says so). Moved while paused, no player runs until resume,
which starts at the new place; past the end stops. The length is counted
from the ADTS frames (1024 samples each); not ADTS means no length shown.

Control (package `control`): the window listens on `<data>/run/control.sock`
(folder 0700, socket 0600), one JSON line in, one out: `{"cmd":"status|pause|play"}`
-> `{"state":"idle|preparing|playing|paused","by":"you|tool","player":"chatgpt|susu","changed":bool,"window":true}`.
`play` resumes only a pause made by `pause` (by = tool); a pause made in the
window stays. `gpttui player status|pause|play [--json]` is the client; no
window means idle. Meant for susu (later): pause before it speaks, play after.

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
gpttui list [--json]   conversations (the saved list when read < 60 s ago)
gpttui show ID [--json]
gpttui models [--json]
gpttui player status|pause|play [--json]   reading aloud in the open window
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

## Phase 2: answer actions, share, dictation, voice mode

Kousha's two wishes (2026-10-11): (1) act on an answer: copy it, share it,
have it read aloud; (2) talk to ChatGPT in its voice mode. Share means
ChatGPT's own public share link (his choice).

### Facts measured on 2026-10-11 (second spike)

- The hidden Chrome sees the real microphones and speakers (PulseAudio /
  CoreAudio). With `--use-fake-ui-for-media-stream` the mic permission is
  granted without a prompt; it goes on hidden (headless) launches only, the
  visible sign-in window asks as a browser does.
  `--autoplay-policy=no-user-gesture-required` goes on every launch.
- A recorded voice can replace the mic for tests:
  `--use-fake-device-for-media-stream --use-file-for-fake-audio-capture=<wav>%noloop`
  plus `--mute-audio` so nothing is heard. `testdata/mic-two-plus-two.wav`
  (8 s silence, "Hello. What is two plus two? ...", silence) worked: voice
  mode heard it and answered. The engine takes these flags from env
  `GPTTUI_FAKE_MIC=<wav>` (tests only; it implies --mute-audio).
- Composer buttons: `Dictate` (speech to text into the composer) on every
  chat; `Start Voice` (live voice mode) ONLY on normal chats, not on
  temporary chats.
- During voice mode the page shows buttons `Turn off microphone` (toggles;
  then `Turn on microphone`), `End Voice`, `Voice settings`.
  The live transcript is in the page as turns: "You said:" + text,
  "ChatGPT said:" + text (main element innerText; each turn is an article).
  Voice mode uses `/realtime/...` and WebRTC; we do not touch those: the
  page does the audio, we read the transcript from the DOM.
- A voice conversation is a normal conversation afterwards (it gets a title
  and is in the history).
- Share link: `POST /backend-api/share/v2/create` with
  `{"conversation_id","current_node_id","is_anonymous":true}` returns
  `{share_id, share_url, title, is_public, ...}`. Delete with
  `DELETE /backend-api/share/<share_id>` (200). `current_node_id` is the
  conversation's `current_node` (from the conversation fetch).
- Per message the page has `Copy`, `Read aloud`, `Share` buttons; we do not
  click them: copy is ours, read aloud uses /backend-api/synthesize,
  share uses the call above.

### Facts measured on 2026-10-11 (building phase 2)

- The page enables its composer buttons a moment after `load` (they are
  `disabled` at first): click only an enabled button, waiting for it.
- The composer is a ProseMirror `[contenteditable=true]` in the form (no
  `#prompt-textarea` id once the page is up). ChatGPT keeps a draft per
  chat: text left there is still there after a reload. Cleared with focus,
  `execCommand('selectAll')`, `execCommand('delete')`.
- `Start Voice` shows only while the composer is EMPTY (with text it is
  `Send`), so VoiceStart and DictateStart clear the composer first.
- Dictation: after `Dictate` the buttons are `Cancel dictation`,
  `Stop dictation`, `Transcribe and send`. `Stop dictation` writes the
  words into the composer within about a second and brings `Dictate` back.
  The test recording came back as "Hello. What is two plus two? Please
  answer in one short sentence."
- Voice mode buttons: while connecting `Voice settings` and
  `Turn on microphone` (no `End Voice` yet); then `Turn off microphone`,
  `End Voice`, `Voice settings`. Muted: `Turn on microphone` instead of
  `Turn off microphone`. Ended: `Start Voice` again. Nothing on the page
  tells listening from speaking.
- Transcript markup: no `article` and no `data-message-author-role` any
  more. Each turn has a screen-reader heading `h4.sr-only` "You said:" or
  "ChatGPT said:" (ChatGPT's also has `data-conversation-role="assistant"`);
  the heading's parent holds the turn's text (label first). The user's
  words appear as they are heard. ChatGPT's spoken answer is sometimes in
  the page and sometimes not (after a reload it never is), so its text is
  taken from the saved conversation when the page has none.
- Voice turns are saved as `content_type: multimodal_text` with parts
  `{"content_type":"audio_transcription","text":...,"direction":"in"|"out"}`
  (the assistant's text may start with a space); `parseThread` reads them.
- A new chat in voice mode lives at `/c/local-chatgpt%3A<uuid>` and gets its
  real `/c/<id>` only when the session is saved, often after `End Voice`.
  VoiceStart keeps watching the address and waits up to 15 s after the end.
- Unshare is confirmed by `GET /backend-api/share/<share_id>` answering 404.
  `GET /backend-api/shared_conversations?order=created` lists the account's
  links (`items[].id`, `conversation_id`).
- Delete: `PATCH /backend-api/conversation/<id>` `{"is_visible":false}`;
  the conversation then answers 404. Listing conversations many times in a
  row gets HTTP 429 for a minute or two.

### Review fixes (2026-10-11)

- After End Voice the page itself changes its address from
  `/c/local-chatgpt:<uuid>` to `/c/<id>`; a read during that answers
  "Inspected target navigated or closed". The engine turns such CDP texts
  into `ErrPageChanged` (plain words), and the window tries the open after
  voice mode once more after 1.5 s.
- A 429 to the list once left the sidebar empty with nothing said. The
  window keeps the list on any list error and says why once (see
  "Conversation list" for the gate and backoff). Other 429s (a thread,
  share) are one plain sentence, no retry loop.

### Engine (additions)

```go
func (e *Engine) Share(conversationID string) (url, shareID string, err error)
func (e *Engine) Unshare(shareID string) error
// Dictation: the page records with the mic and transcribes; the text ends up
// in the page's composer, which we read, clear, and return.
func (e *Engine) DictateStart() error
func (e *Engine) DictateStop() (string, error)
// Voice mode on the current chat (refused on a temporary chat or a busy page).
func (e *Engine) VoiceStart() (<-chan VoiceEvent, error)
func (e *Engine) VoiceMute(muted bool) error
func (e *Engine) VoiceEnd() error
type VoiceEvent struct {
    State string      // "connecting" | "listening" | "muted" | "ended" | "error"
    Turns []VoiceTurn // the whole transcript so far
    ConversationID string
    Err error
}
type VoiceTurn struct{ Role, Text string } // "user" | "assistant"
```

The transcript is watched by a MutationObserver installed in the page
(`voiceJS`) that emits through the `__gptEmit` binding (kind `voice`),
debounced 150 ms, only when the snapshot changed, and at least every 3 s
(Go puts the watcher in again after 10 s of silence). A snapshot has the
path, the voice buttons present and every said-block. `onEvent` routes kind
`voice` to the voice session only, never to an answer's pump. Go merges the
page's turns with the saved conversation's (ChatGPT's spoken answers),
counting only turns after the session started. Events carry Turns only
when the transcript changed (nil on a state-only event); the last event is
"ended" (or "error") with the whole transcript and the ConversationID,
then the channel closes. The page has no sign of ChatGPT speaking, so
there is no "speaking" state: an open microphone is "listening".

Microphone safety (a hidden browser must never keep a live microphone):
- The session is published right after VoiceStart takes the page lock, so
  VoiceEnd can cancel a start: before Start Voice is clicked VoiceStart
  returns `ErrVoiceCancelled`; after, the session ends it. VoiceEnd only
  signals and waits until the session is over (nothing running: nil).
- One way to end the page's voice session, `endVoicePage`, never by a
  reload: click End Voice until the composer is back (Start Voice, or
  Dictate when the composer holds text) with no End Voice or microphone
  button (held 500 ms); if that takes over 5 s, click Turn off microphone,
  press Escape and click End Voice for 5 s more; with the connection lost,
  a new one to the same page is used. Only when all that fails (or the
  page cannot be reached) is the browser closed, so no microphone is left
  on. Every way out of a session runs it (end, connect timeout, lost page,
  a failed or timed out Start Voice click, any error).
- "Ended" by the page itself: Start Voice back, or End Voice missing from
  two snapshots at least 500 ms apart and from a direct read.
- The page lock is released before the last event, so the window can open
  the conversation as soon as it sees the end.
- The page guards itself (`micWatchJS`): every connected gpttui sets
  `window.__gptBeat` every 5 s; when the beats stop for 20 s (gpttui was
  killed, the terminal died) the page clicks End Voice and Cancel dictation
  by itself. Measured live 2026-10-11: after SIGKILL of the window during
  voice mode the page ended voice mode 18 s later.
- Dictation is idle, starting or on; DictateStop refuses while starting.
  When Stop dictation cannot be clicked (or the words never land), it
  clicks Cancel dictation, waits for Dictate, empties the composer; if
  Dictate does not come back it presses Escape and clicks Cancel dictation
  once more; if that fails too the browser is closed (never a reload).
- Quitting closes the browser; one still up 5 s after Browser.close is
  killed (the process group gpttui started, and every process whose
  command line names the gpttui profile).

The `__gpt.request` bridge refuses paths that do not start with
`/backend-api/` (or hold `..` or `%2e`) and methods other than GET, POST,
PATCH and DELETE. Conversation and share ids must match `^[A-Za-z0-9-]+$`
(`CheckID`; the CLI checks before the browser starts).

DictateStart/DictateStop and the whole voice session hold the page lock
(a Send meanwhile gets ErrBusy). `CLI`: `gpttui share ID [--json]` prints
the link and `share id: ...` (JSON: `url`, `share_id`); `gpttui unshare
SHARE_ID`.

Launch flags: hidden launches add `--use-fake-ui-for-media-stream`, every
launch `--autoplay-policy=no-user-gesture-required`; `GPTTUI_FAKE_MIC=<wav>`
(tests only) adds the fake device flags and `--mute-audio`. Flags apply at
launch only, so the live test (`GPTTUI_LIVE_VOICE=1 go test -run
TestLiveVoice ./engine/`) starts its own browser, a fresh one for
dictation and for voice so the recording plays from its start; it deletes
the conversation it made (`GPTTUI_LIVE_KEEP=1` keeps it).

### Window (additions)

- Action row under the selected answer: `Copy  Share  Read aloud  Code 1 2`
  (clickable with the mouse; keys shown). Keys: `y` copy, `S` share,
  `r` read aloud, `Ny` code.
- `S` shares the open conversation: first a yes/no line "Make a public link
  anyone can open? y/n" (it publishes); on yes the link is copied and shown.
  `:unshare` removes the last link made in this window.
- `d` dictation: starts recording (status "● listening  d stops"); `d` again
  stops; the text is put into the composer (focused) to edit and send.
- `v` voice mode (normal chats; on a temporary chat or the start screen it
  starts a normal new chat first, saying so): a voice view in the chat pane
  with the soot-sprite style state picture (connecting / listening / muted
  / ending), the live transcript as chat bubbles, keys `m` mute/unmute, `v`
  or Esc end. An end asked before VoiceStart answered is asked again once
  the channel is there. When it ends the conversation is opened again (one
  more try after 1.5 s if the page was changing its address or busy) so
  the transcript stays, and the chat goes to the top of the list without a
  list request; a chat with no title yet shows "New chat" and gets its
  title from one fetch of that conversation 5 s later.
- `S` needs one deliberate `y`: a single key, not pasted, not part of keys
  that came together (the fast-key splitter stops at the question and
  never splits pasted text).
- Settings unchanged; read aloud stays `chatgpt|susu`.

## The page is never reloaded (2026-10-11)

The owner's rule: gpttui never refreshes or reloads the chatgpt.com page.
A page load makes the web app fetch its data again, ends a voice session,
and is not how a person uses the site.

- `loadPage` in the engine is the one place that loads a document, and it
  runs once per page, when it is opened: the hidden browser starts on
  about:blank, and the window (`Start`, "the window's page") and every
  command (`StartTab`, "a page for one command") open a chatgpt.com tab of
  their own, so no one ever uses (or closes) another's page. Every load is logged in gpttui.log as
  `page load: <reason>`; a top-frame document the engine did not ask for
  is logged as `page load: by the page itself`. A test fails when
  `Page.navigate` appears outside `loadPage`, or `Page.reload`,
  `location.reload/assign/replace` or an assignment to `location.href`
  appears anywhere.
- Open: `route("/c/<id>")` clicks the app's own sidebar link
  `a[href="/c/<id>"]` when one is shown, else `history.pushState` plus a
  `popstate` event (the app's router takes it), then waits for the path
  and the composer.
- New chat: the app's `New chat` button (a hidden one in the collapsed
  sidebar is skipped; without any, the route to `/`). With a chosen
  model: the route to `/?model=<slug>`. Then the temporary chat switch.
- Voice mode and dictation end by the page's own buttons; the last resort
  is closing the browser, never a reload (see Microphone safety).

Facts measured live on 2026-10-11 (own tab, Network domain, a marker
`window.__gptKeep` set after the one load):
- Clicking `New chat`, the sidebar link, pushState plus popstate, and
  `Temporary chat` all change the route in the same document
  (`Page.navigatedWithinDocument`, no `frameNavigated`, the marker stays).
  A conversation opened by pushState shows its turns, and a Send there
  continues that conversation.
- Opening a conversation makes the app fetch
  `GET /backend-api/conversations/<id>?num_turns=...` by itself (that one
  conversation, not the list).
- `New chat` buttons: two in the sidebar (one 0x0 when collapsed), two in
  `main`; use the first shown and enabled one. From a temporary chat it
  gives a normal new chat.
- The temporary chat switch is a button outside the sidebar labelled
  `Temporary chat`; when on, it is `Turn off temporary chat` and the
  address gets `?temporary-chat=true`.
- The router takes query parameters on popstate (`/?temporary-chat=true`
  turned the switch on). `/?model=<slug>` is taken without a reload, but
  the app drops the parameter from the address at once, and there is no
  model menu in the header any more; whether the model is applied was
  not checked by a send (ASSUMPTION).
- The live check of the engine (`Open`, `New(true)`, `New(false)`,
  `Open` again, `New` with a model, `New(true)`) logged exactly one
  `page load: a page for one command` and kept the marker throughout.

## Conversation list (2026-10-11)

ChatGPT limits `GET /backend-api/conversations` hard (HTTP 429 for a
minute or more; the numbers are not published). gpttui asks it as seldom
as it can.

Facts measured live on 2026-10-11:
- A new chat's title comes in the answer stream: `data:
  {"type":"title_generation","title":"...","conversation_id":"..."}`,
  before `message_stream_complete`. `stream.Update.Title` carries it and
  the engine puts it on the `done` Event (`Event.Title`).
- The page's user websocket (`wss://ws.chatgpt.com/.../ws/user/...`, a few
  connects at load) carried no title for our chat; it sent
  `voice-conversation-commit` messages and frames we did not decode.
- The web app in the hidden browser does not ask for the list by itself:
  a new tab's page load and 2 minutes idle made no list request (it does
  ask `/backend-api/wham/usage` about once a minute and
  `/backend-api/wham/tasks/list` once). Requests were told apart by the
  initiator stack (the page's scripts have URLs; our bridge's evaluated
  code has none). Requests from a worker would not show there.

Behaviour:
- No list request after an answer, after voice mode, or for a title. The
  window changes the list itself: the chat goes to the top (pinned ones
  stay above) with its time set to now; a new chat is put in on top. Its
  title is the stream's `title_generation`; when the stream had none, the
  chat shows "New chat" and that one conversation is fetched once 5 s
  later (`Backend.Title`, `GET /backend-api/conversation/<id>`).
- One gate in the window (`requestList`) is the only way to the list: at
  most one request per 60 s (`listcache.Gap`). Wishes made meanwhile
  (start, `:reload`, paging) are kept and served in the next slot, the
  first page before the next page. `:reload` says when the list will
  refresh.
- On an error the list stays, one plain sentence is said (for a 429:
  "ChatGPT is limiting requests: the list will refresh in a minute"),
  and the same page is wished again after 60 s, 120 s, then every 240 s,
  quietly.
- Disk cache `<data>/conversations.json` (0600, written in one step): ids,
  titles, times, pinned, whether there is more, and when the list was last
  read from ChatGPT. Saved after every change. The window shows it at once
  at start; the gate counts from the time it was read, so the start makes
  one request at once, or when the minute since that read is over.
- `gpttui list` prints the cache when it was read less than 60 s ago
  (the browser is not started); otherwise it makes one request (100
  items) and saves it. On a 429 it prints the cache with a note on stderr
  that it may be out of date.
- Every list request is logged in gpttui.log: `list request offset N:
  200`, `... 429` or `... failed: <why>`. Commands log to the same file
  (`start <version>: gpttui <command>`).

## Copying a block (2026-10-29)

ChatGPT's page offers a copy button on every block of an answer; gpttui had
one only on code, so a table or a list could be had only by dragging over
it. `blocksOf` (ui/blocks.go) takes the displayed markdown apart into the
blocks a person would want whole — heading, paragraph, list (a loose list
is one block, as on the web page), quote, table, fenced code — numbered
from 1 over the whole answer. A horizontal rule is not numbered: it is a
line, not something to paste.

- What is copied is always the **markdown of the block**, never the drawn
  row, so a table pastes as a table, a list as a list, and a Persian line
  the right way round. `payload("tsv")` gives a table as cells instead.
- The numbering covers every block, so the number on a code box's top edge,
  the pills in the row under the answer, `Ny`, `]` `[` and `:copy N` all
  mean the same thing.
- The rows only need to know **which** block they came from, to frame and
  label it. Code rows are exact, from the markers the renderer already
  leaves around them; the other rows are matched by their longest word
  against the blocks, going forward only (`matchBlock`), and a row no block
  claims stays with the one before. A guess one row out mis-frames a block
  slightly; it cannot copy the wrong thing.
- A walked block that is not a code box has no edge to hang `⧉ Copy` on, so
  it goes in that row's own free space — the left of a right-to-left line,
  the right of a left-to-right one — and is left out when the row is full
  (`blockLabelAt`). Overwriting the answer to offer a button is a worse
  trade than no button.
- The action row is one line. When the block pills do not all fit with
  their labels, the labels are dropped rather than the blocks, so every
  block stays clickable.

Not done: a chart still copies as the markdown it is drawn from rather than
its data, and `renderMath` replaces LaTeX in place, so maths copies as the
Unicode form and the original is not kept alongside.

## Persian and Arabic (2026-10-29)

No terminal gpttui runs in lays out the Arabic script: foot, alacritty,
kitty, ghostty and tmux neither join the letters of a word nor put a
right-to-left line in reading order. tuikit/ui does both (`Layout`), and
one call answers two questions together: what to print, and which column
each letter of the text ended up in. The second half is not a nicety —
measuring, cutting, right-aligning, placing a link, resolving a click and
cutting a drag selection all need it, and a width measured on the text
instead of on the drawing is wrong by however many letters joined into one
cell (lam-alef) or took none (a joiner).

- The letter forms come from Unicode's own decomposition data; the
  stretches of a line are resolved by the Unicode bidirectional algorithm
  (`x/text/unicode/bidi`), which is what decides where digits, brackets and
  punctuation between two scripts belong.
- Direction is settled **per paragraph**, not per line (`paragraphDirs`):
  the lines of one paragraph hang from the same margin, and a wrapped line
  holding only a number or an address does not flip.
- A rendered answer is terminal text with colour codes in it, so it is
  taken apart first (`takeApart`): colour, bold and underline travel with
  the letter they belong to (`drawStyled`). Drawing the stripped text, as
  it used to, left Persian answers with no headings, no links, no indent
  and no colour.
- The blanks a line *starts* with are the renderer's mark of a list item or
  a quote. Laying the line out carries them to the right margin, so the
  nesting still shows; the blanks it *ends* with are padding and go, or the
  text would not reach the margin.
- Combining marks (harakat) have no width: they ride in the cell of their
  letter (`Cell.Comb`) rather than being dropped at the canvas.
- `GPTTUI_RTL` and `:rtl` choose `shape` (ours, the default) or `off` (hand
  the text to the terminal, if it ever lays Arabic out itself).

The font is the user's own business and not something gpttui can fix:
a monospace terminal font with no Arabic in it falls back per glyph, and
how good Persian looks is decided by what it falls back to.

## Scrolling the chat (2026-10-29)

`j` `k` and the arrow keys step through the chat by message, and a message
taller than the screen is scrolled a line at a time before the step moves
on, so no text is passed over. What that means for the view (`revealed`,
ui/draw.go) is one rule: **a step scrolls as little as it can, and never
against the way the reader is going.** Nothing at all while any part of the
selected message is on the screen; otherwise just enough to bring the edge
the reader arrives at onto the edge of the screen: the message's last row
to the top going up, its first row to the bottom going down. So every press
moves one line, or the two that cross the blank line between messages,
wherever the messages begin and end.

Aligning the message to the screen instead, as it first did, jumped: a
whole question at once at every message boundary, and going up onto a long
answer it showed that answer's *beginning*, throwing the reader forward
over the 60 lines they had not read yet.

Jumping to a code block with `]` and `[` is not a step and keeps its free
movement (`revealAny`): it has to be able to scroll either way, and to
show as much of the block as the screen holds.

Once the reader has scrolled away from the selected message with the wheel,
`ctrl-d`/`ctrl-u` or `pgup`/`pgdown`, the selection is off the screen; the
next `j` or `k` then carries on from the message at the top or bottom of
what is on the screen (`offScreen`, `topMsg`, `botMsg`) instead of pulling
the view back to where the selection was left.

**The rows are kept between frames** (`answerRows`). Laying an answer out is
what a frame costs (the markdown rows, which block each row belongs to, the
direction of every paragraph), and it depends on nothing but the answer's
text and the width, so a scroll or a selection cannot change it. Laying the
whole thread out again for every repeat of a held key cost 16 ms a frame on
a 30-exchange chat and 50 ms on a hundred; the keyboard repeats faster than
that, so the window fell behind and carried on scrolling after the key was
let go. Keeping the rows makes a keypress 0.8 ms there and 1.8 ms on a
hundred exchanges, and flat in the length of the chat. One slot per answer
and width, so a streamed answer replaces its own rows as it grows instead of
filling the memo with every chunk.

## Out of scope

File uploads, images, projects, packaging, susu skill.

## Phase 3: rich answers, charts, attachments (2026-10-12)

What the owner asked for: answers formatted like ChatGPT (markdown and
charts), each code block on its own with its own Copy, attaching files,
and pasting as a file.

### Facts measured on 2026-10-12 (live, temporary chat)

- The composer has four hidden `input[type=file]`: three take images
  (`accept="image/*"`, one with `capture`) and one takes any file
  (`accept=""`, `multiple`). CDP `DOM.setFileInputFiles` on the any-file
  input attaches like the user's own picker: the page then POSTs
  `/backend-api/files` and `/backend-api/files/process_upload_stream` by
  itself and shows the file name in the form. The send that follows
  carries `metadata.attachments:[{id,mime_type,name,size}]` on the user
  message. No request is made by gpttui: the page does the upload.
- A Python chart is a message with `author.role = "tool"`, content_type
  `execution_output`, text `<<ImageDisplayed>>`, and
  `metadata.aggregate_result.messages[]` items
  `{message_type:"image", image_url:"sediment://file_...", width, height}`.
  Images made by the model, and images the user uploaded, are
  `multimodal_text` parts `{content_type:"image_asset_pointer",
  asset_pointer:"sediment://file_..." | "file-service://file-...", width, height}`.
- `GET /backend-api/files/download/<file id>` (no other query) returns
  `{status:"success", download_url:"https://chatgpt.com/backend-api/estuary/content?...", file_size_bytes}`;
  with `?conversation_id=` it gave 404. The download_url is same origin
  and is fetched in the page like any other call.
- Answer text carries ChatGPT's own markup that the web app turns into
  widgets: `<FileCite ref_id="turn0file0" />` and similar tags, and the
  private-use citation marks (U+E200 cite U+E202 ref U+E201). Math comes
  as LaTeX: `\( ... \)`, `\[ ... \]`, `$$ ... $$`.
- `testdata/stream-chart.txt` is a real stream with an attached file and
  a chart (token redacted).

### Contract (package ui, the engine adapter follows it)

```go
type Attachment struct{ Name, Mime string; Size int64 } // a file on a user message
type Image struct{ FileID string; W, H int }             // a picture ChatGPT showed
// Message gains Attachments []Attachment and Images []Image.
// Event gains Images []Image: every image of this answer so far.
Send(text string, files []string) (<-chan Event, error)  // files: local paths
type Imager interface{ Image(fileID string) ([]byte, error) } // optional
```

Engine: `Send(text, files)` attaches the files to the any-file input
first, waits until the page shows every file and no upload is running
(at most 2 minutes, then a plain sentence), then types and sends as
before. Text may be empty when there are files. A file that is missing,
a directory, or over 512 MB is refused before anything is touched.
`Image(id)` returns the bytes (base64 in the bridge). Thread parsing
gives images of tool messages to the next visible assistant message (a
chart with no answer after it becomes an assistant message with only
images), `image_asset_pointer` parts to their own message, and user
`metadata.attachments` to the user message. The stream decoder reports
the same images in `Update.Images`. `gpttui ask --file PATH` (repeatable)
attaches from the command line.

### Rendering (ui)

- Code blocks are drawn in their own rounded box: language on the left
  of the top edge, `⧉ Copy` on the right. Clicking Copy copies that block
  and shows `✓ Copied` for 2 s. By keyboard, `]` and `[` walk the code
  blocks of the chat (selecting their message), `y` or Enter copies the
  walked-to block, Esc leaves it; `1y`..`9y` and `Y` stay.
- Markdown tables are drawn by `ui/table.go`, not glamour: a rounded box,
  bold header row, `│` between columns, a rule under the header,
  columns as wide as their content and shrunk (cells wrapped, at most 8
  lines) to the pane width; `:--`/`--:` alignment and inline bold, italic
  and code in cells are kept. A table still streaming (header and
  delimiter only, a short last row) is drawn as far as it goes; a header
  alone stays text; tables in code fences are left alone.
- ChatGPT's widget markup (`<FileCite .../>` and the like, the private-use
  citation marks) is removed before rendering and before copy and read
  aloud. LaTeX becomes readable Unicode (x², ≤, √, α, a/b, …); display
  math stands on its own line.
- Images (charts) are drawn inside the answer at the pane width (at most
  20 rows), with the kitty graphics protocol (kitty, Ghostty, WezTerm) or
  Sixel (foot, WezTerm, iTerm2), found by asking the terminal, as msgtui
  does. Elsewhere a framed line `Chart · 790×489 · o opens it` stands in.
  `o` on a message opens its image in the system viewer (xdg-open, open; `:image [N]` opens picture N)
  from `<data>/images/<file id>.png`. Images are fetched only for the
  thread on screen and kept on disk. Setting `images = on|off`
  (default on).

### Attachments (ui)

- Files waiting to be sent are chips on the composer's top edge:
  `name · size ✕`. `:attach PATH...` (paths complete, `~` works),
  `a` in normal mode opens `:attach `, `:detach [N]` (all without N),
  Backspace in an empty composer takes the last chip off, clicking ✕
  takes that one off. Enter sends text and chips together; a refused
  send keeps both.
- A paste longer than `paste_as_file` characters (default 2000, 0 = never)
  or more than 40 lines becomes a chip `Pasted text.txt` (numbered when
  there are several), saved 0600 in `<data>/paste/`, deleted once sent or
  taken off. A paste that is only file paths or `file://` URIs (a file
  dropped on the terminal) attaches those files.
- ctrl+v in the composer attaches an image from the clipboard
  (`wl-paste`, `xclip`, macOS `osascript`) as `Pasted image.png`; when
  the clipboard has no image it pastes its text by the rule above.
- A user message shows its attachments as chips in its bubble.

### Rendering, as built

- `markCode` puts a marker paragraph before and after each fenced block
  (an unclosed block gets its closing fence); `answerLines` turns the
  rendered lines between the markers into a box (top edge, body, bottom
  edge). Glamour indents code by 2; the box takes that off.
- `prepare` = `cleanMarkup` then `renderMath`, both skipping fenced and
  inline code. Copy uses `cleanMarkup` only (the LaTeX stays as written);
  rendering and read aloud use `prepare`.
- Pictures: `ui/pictures.go` finds the protocol (env, then a kitty query
  plus DA1), `ui/images.go` fetches and lays out. Kitty bytes are sent
  once, outside the frames; each frame deletes the placements on its first
  line and places the pictures on their last rows, with markers so
  Bubble Tea redraws those lines when a picture moves. A picture shows
  only when all its rows are in view.
