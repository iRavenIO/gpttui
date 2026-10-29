# gpttui

ChatGPT in the terminal. Your own ChatGPT account, your history and your
models, in a window that works by keyboard alone.

gpttui runs a hidden Chrome that is signed in to chatgpt.com as you, and
talks to it over the DevTools protocol, the way amtui plays Apple Music. The
answer is read from the page's own stream, so it appears as it is written.

## Usage

```
gpttui                   the window
gpttui login             sign in once (a window opens and closes itself once you are in)
gpttui setup [--update]  get the browser engine now (done by itself on the first run)
gpttui ask [--temp] [--chat ID] [--project ID] [--model SLUG] [--tool NAME] [--json] [--file PATH]... TEXT
                         send TEXT (and the files) and print the answer as it arrives
gpttui list [--json]     conversations, newest first
gpttui show ID [--json]  one conversation
gpttui models [--json]   the models this account can use
gpttui projects ...      projects (see "Projects and Library" below)
gpttui library ...       the Library (see "Projects and Library" below)
gpttui share ID [--json] make a public link to a conversation (anyone with it can read it)
gpttui unshare SHARE_ID  remove a link made by share
gpttui player status|pause|play [--json]
                         reading aloud in the open window: ask, pause, play again
gpttui stop              shut the hidden browser down
gpttui version
```

## Projects and Library

In the window, a tab bar shows Chats, Projects and Library. `gt` and `gT`
(or a click, or `:chats`, `:projects`, `:library`) switch between them.
Projects: `enter` opens a project (views `1` Overview, `2` Sources, `3`
Chats), `n` new, `e` rename, `i` edit the instructions in `$EDITOR`, `m`
memory (shared or project-only), `c` a new chat in the project, `a` and `t`
add a file or a pasted text as a source, `x` removes a source, `D` deletes
the project with all its chats (it asks first). Library: `[` and `]` change
the view (All, Favorites, Images, Documents, Spreadsheets, Presentations,
PDFs, Uploaded, Generated, Trash), `enter` opens a folder, `/` searches,
`*` favorite, `r` rename, `m` move, `F` new folder, `u` upload, `d` download
(to your Downloads folder, never over an existing file), `x` moves to the
Trash, and in the Trash `R` restores and `X` deletes for good. `?` lists
every key and `:project` / `:library` take subcommands with tab completion.
The calls the screens make are written down in docs/projects-library.md.

A project keeps chats, instructions and source files together. The Library
is the account's file store (uploads, generated images and documents, in
folders). Both have a command line made for scripts: every read command
takes `--json` (the field names of the Go structs, as `list` and `show`
use), and the text form is one item per line, tab separated, starting with
the id, then the date, then the name. Exit codes: 0 done, 1 an error, 2 a
mistake in the command line. Commands that delete for good need `--yes`.

```
gpttui projects [list] [--limit N | --all] [--json]
gpttui projects show ID [--json]
gpttui projects new NAME [--instructions TEXT] [--memory shared|project] [--json]
gpttui projects edit ID [--name NAME] [--instructions TEXT | --instructions-file PATH] [--memory shared|project] [--json]
gpttui projects delete ID --yes
gpttui projects chats ID [--limit N | --all] [--json]
gpttui projects source add ID PATH...
gpttui projects source text ID TITLE (TEXT | --file PATH)
gpttui projects source rm ID FILE_ID
gpttui projects chat ID TEXT [--model SLUG] [--json]

gpttui library [list] [--folder ID] [--view VIEW] [--search TEXT] [--limit N | --all] [--json]
gpttui library folders [--parent ID] [--json]
gpttui library usage [--json]
gpttui library mkdir NAME [--parent ID] [--json]
gpttui library rename ID NEWNAME
gpttui library move ID FOLDER_ID
gpttui library favorite ID [--json]
gpttui library unfavorite ID
gpttui library trash ID...
gpttui library restore ID
gpttui library forever ID --yes
gpttui library rmdir ID --yes
gpttui library upload PATH...
gpttui library download ID [--out DIR]
```

- `projects delete` deletes the project **with all its chats**, for good.
  Files the project saved to the Library stay.
- `ask --project ID TEXT` (or `projects chat ID TEXT`) starts a new chat in
  the project.
- `projects show` prints `key: value` lines, the instructions, then one
  line per source: id, size, name. `--memory project` keeps a project's
  memory to itself; `shared` shares it with outside chats.
- Lists read page after page by themselves, at most 100 items unless
  `--limit N` says otherwise; `--all` has no item cap but never goes past 50
  pages. `library list` lines are id, date, name, kind (`file` or
  `folder`), size in bytes. VIEW is one of all (the default), favorites,
  images, documents, spreadsheets, presentations, pdfs, uploaded,
  generated, trash. `--search` finds by name and content, and cannot be
  combined with the favorites or trash views.
- `library trash` is reversible: the Trash keeps files 30 days, `restore`
  takes one out. `forever` works on files in the Trash only. `rmdir` deletes
  a folder with every file and subfolder in it, for good.
- `library download` writes the file into `--out DIR` (the current folder
  by default), never overwrites (a second copy is `name (1).ext`), prints
  the path and refuses files over 100 MB.
- `library usage` prints `key<TAB>value` lines: plan, used_bytes,
  limit_bytes, uploaded_bytes, generated_bytes, then `type<TAB>NAME<TAB>bytes<TAB>count`.

## The window

- Left: your conversations, pinned first. `/` searches them.
- Right: the open conversation. Answers are rendered markdown. Each code
  block is a rounded box with its number and language on the top edge and a
  clickable `⧉ Copy` (it shows `✓ Copied` for a moment). Math is shown as
  Unicode (x², ≤, √, α, a/b) and ChatGPT's widget markup is left out.
  Charts and images are drawn inside the answer.
- Bottom: the message box. Enter sends, Alt+Enter starts a new line.

Keys: `j` `k` move, `gg` `G`, `h` `l` or Tab between panels, `b` hides or shows the list, dragging the mouse over the chat copies the text, Enter opens,
`i` writes, Esc goes back, `n` new chat, `t` temporary chat (not kept in the
history), `y` copies the answer, `Y` its last code block, `2y` code block 2,
`r` reads the answer aloud (again stops it), `s` stops the answer, `:` the
command line (`:new`, `:temp`, `:open`, `:model`, `:voice`, `:copy`,
`:read`, `:share`, `:unshare`, `:dictate`, `:talk`, `:rtl`, `:quit`), `?` every
key, `:q` (or ctrl-c) quits; `q` alone does not.

Copying a block: every block of an answer can be copied on its own — a code
block, a table, a list, a quote, a heading, a paragraph. The row under the
answer numbers them (`1y`, `2y`, … with what each one is), `]` and `[` walk
them (they select the block's message and scroll to it; `y` or Enter copies
the one you walked to, Esc leaves), and `:copy` takes a number, or a kind:
`:copy table`, `:copy code 2`, `:copy list`. What lands on the clipboard is
the markdown, so a table pastes as a table and a list as a list; a table can
also be copied as cells for a spreadsheet with `:copy table 1 tsv`. `y`
alone still copies the whole answer and `Y` its last code block. `o` opens the selected answer's chart in the system viewer
(`xdg-open`, `open` on macOS), `:image N` another one.

Under the selected answer a row shows what you can do with it: `y` Copy,
`S` Share, `r` Read aloud and `1y` `2y` for its code blocks. The mouse can
click them too.

While an answer is read aloud, `r` pauses it and `r` again goes on from the
same place (`:pause`, `:resume`); `R` stops it (`:silence`). `<` and `>` go
5 seconds back or on, `:seek +10`, `:seek -30` or `:seek 1:20` anywhere; the
top bar shows the place and the length (`0:12 / 0:47`). Moving needs mpv or
ffplay (afplay cannot start inside the audio). Other programs
can do the same through `gpttui player`: `status` says idle, preparing,
playing or paused (and whether you or a tool paused it), `pause` pauses what
plays (`--json` adds the place and length in seconds), `play` goes on only
after a `player pause`, never after a pause made
in the window. It talks to the window over a socket only you can reach
(`run/control.sock` in gpttui's data folder). What susu reads
(`read_aloud = susu`) is in susu's queue and cannot be paused by gpttui.

- `S` shares the conversation with ChatGPT's public link. It asks first
  ("Make a public link anyone can open? y/n"), then copies the link.
  `:unshare` removes the last link made in the window. Temporary chats
  cannot be shared.
- `p` (or `:pin`) pins the selected conversation, or the open one, as many
  as you like. ChatGPT limits its own pins, so these are kept by gpttui in
  `~/.local/share/gpttui/pins.json` and sort to the top with a ◆. `e` (or
  `:rename TITLE`) edits the title on the command line and saves it in your
  ChatGPT account. `D` (or `:delete`) deletes the conversation from your
  account and asks first.
- `+` (or `:tool NAME`) chooses one of ChatGPT's tools for the next message
  only: `search` (web search), `research` (deep research, asks first: it
  runs long and Free allows only a few a month), `image`, `sketch` or
  `think`; `:tool off` clears it. The status line shows it until the message
  is sent. The tool is picked in the page's own "+" menu when the message
  goes out (see `docs/composer-tools.md`). Study and canvas are not in this
  account's menu.
- Links in answers are underlined; click one, or press `O` (`:link N` when
  there are several), to open it in your browser. Under a finished answer
  its first three links get a preview card: the site, the page's title and
  description, and its own picture. Pictures written as `![alt](address)`
  are drawn too. They load by themselves for the messages on screen, one at
  a time; the fetching is done by gpttui itself (not the ChatGPT page) and
  only to public web addresses, never to this machine or its network. Set
  `previews = off` in `~/.config/gpttui/config` to turn the cards and web
  pictures off.
- ChatGPT's own markup is turned into what the web app shows, not dropped:
  a `<Cite>` becomes `↗ site` links (clickable, resolved from the
  conversation's search results once the answer is complete), an `<Entity>`
  its name, and the card layout (`<box>`, `<row>`, `<text>`, `<divider>`) a
  quoted card with its columns side by side. The small picture next to an
  entity (`<AsyncImage>`) is not shown: the web app finds it by image
  search. A `<Chart>` is drawn in text: a bar chart
  as a table with a bar in each row, a line chart as a plot with a marker per
  point, a pie as one striped bar with its shares; a `<CodeBlock>` (such as a
  mermaid diagram) is a code box with its source, so it can be copied, and a
  mermaid flowchart gets a tree drawing under it; `<grid>` is a table, and
  `<title>`, radio choices (`●` the chosen one, `○` the others), badges,
  checkboxes and buttons (`[ Label ]`) are drawn as text. ChatGPT's template
  cards (`{@body ...}`, `{#each}`) show their data as a list. Radio choices and buttons cannot be used yet. Copying an answer gives this
  readable markdown; reading it aloud skips the chips, cards and charts.
- The saved list drops a conversation you deleted in ChatGPT as soon as the
  first page of the list is read again.
- `a` (or `:attach PATH...`) attaches files to the next message; Tab
  completes paths and `~` works. Each file shows as a chip above the
  message box (`name · size ✕`): click the ✕, press Backspace in an empty
  message box, or use `:detach [N]` to take one (or all) off. Enter sends
  the text and the files together; a message may be only files. Files over
  512 MB are refused.
- Pasting into the message box: a text longer than `paste_as_file`
  characters (or over 40 lines) becomes a file chip `Pasted text.txt`;
  file paths or `file://` links (a file dropped on the terminal) attach
  those files. Ctrl+V attaches an image from the clipboard (`wl-paste` or
  `xclip` on Linux, built in on macOS) and otherwise pastes its text by
  the same rule. Files gpttui made are deleted once sent or taken off.
- `d` dictates (Ctrl+D in the message box): speak, press `d` again, and the
  words are put into the message box to edit and send.
- `v` starts voice mode: you talk with ChatGPT out loud and the
  conversation is written down as you go. `m` mutes your microphone, `v` or
  Esc ends it, and the conversation then opens with everything that was
  said. Voice mode works in normal chats; on a temporary chat a new normal
  chat is started first.

The microphone is on only while dictation or voice mode runs, and both end
for sure when they stop or fail: if ChatGPT's page does not end them, gpttui
loads the page again (and closes the browser as a last resort). Quitting
gpttui closes the hidden browser. On macOS the terminal app you run gpttui
in needs microphone permission: System Settings > Privacy & Security >
Microphone.

## Settings

`~/.config/gpttui/config`, one `key = value` per line:

```
read_aloud = chatgpt   # chatgpt (ChatGPT's own voice) or susu
voice = cove           # ChatGPT's read aloud voice
paste_as_file = 2000   # a longer paste becomes a file; 0 never
images = on            # on or off: draw charts and images in the answers
previews = on          # on or off: link cards and pictures from the web in the answers
```

## Charts and images

Pictures are drawn at the width of the chat, at most 20 rows high, with the
kitty graphics protocol (kitty, Ghostty, WezTerm) or Sixel (foot, WezTerm,
iTerm2, ...); gpttui asks the terminal which one it has when it starts. In a
terminal with neither, or inside tmux, one line stands in:
`Chart · 790×489 · o opens it`. Pictures are fetched only for the messages on
screen, one at a time, and kept in `<data dir>/images/<file id>.png`.
`GPTTUI_IMAGES=kitty|sixel|off` forces the choice. `images = off` in the
settings draws only that line and fetches nothing.

## Persian, Arabic and Hebrew

Terminals do not lay out the Arabic script: they neither join the letters of
a word nor put a right-to-left line in reading order. gpttui does both
itself, so a Persian answer reads properly and keeps everything an English
one has — headings bold, lists indented, links underlined and clickable,
every line flush to the right margin — and dragging over part of a line
copies those words, the right way round, ready to paste.

How *good* it looks is down to your font, which gpttui cannot help with: a
monospace font with no Arabic in it (JetBrains Mono, most coding fonts)
leaves the terminal to fall back glyph by glyph, and the result is whatever
it falls back to. If Persian looks cramped or badly weighted beside the
Latin text, name an Arabic font you like as a fallback in your terminal's
config — in foot, `font=JetBrainsMono Nerd Font:size=9, Noto Sans Arabic
UI:size=9`.

`:rtl off` (or `GPTTUI_RTL=off`) hands the text to the terminal untouched,
for a terminal that lays Arabic out itself; `:rtl shape` is the default and
puts it back.

## When something goes wrong

The window keeps a log in `~/.local/share/gpttui/gpttui.log` (macOS:
`~/Library/Application Support/gpttui/gpttui.log`): the keys pressed outside
the message box, every status line message and every failed call. It never
holds what you type into the message box, chat text or tokens.

## Requirements

The browser engine is Google's Chrome for Testing. It cannot be bundled, so
gpttui downloads it from Google on the first run into its own folder (or
reuses the copy amtui already has). Read aloud plays through `afplay` on
macOS, or `mpv` or `ffplay` on Linux.

## A word of care

gpttui uses the ChatGPT web app the way a browser does. OpenAI's terms do
not allow automated access to their apps, so use it for yourself, at a human
pace, and know that the account is yours to risk.

## License

MIT
