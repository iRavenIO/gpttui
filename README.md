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
gpttui ask [--temp] [--chat ID] TEXT
                         send TEXT and print the answer as it arrives
gpttui list [--json]     conversations, newest first
gpttui show ID [--json]  one conversation
gpttui models [--json]   the models this account can use
gpttui stop              shut the hidden browser down
gpttui version
```

## The window

- Left: your conversations, pinned first. `/` searches them.
- Right: the open conversation. Answers are rendered markdown with
  highlighted code; every code block has a number.
- Bottom: the message box. Enter sends, Alt+Enter starts a new line.

Keys: `j` `k` move, `gg` `G`, `h` `l` or Tab between panels, Enter opens,
`i` writes, Esc goes back, `n` new chat, `t` temporary chat (not kept in the
history), `y` copies the answer, `Y` its last code block, `2y` code block 2,
`r` reads the answer aloud (again stops it), `s` stops the answer, `:` the
command line (`:new`, `:temp`, `:open`, `:model`, `:voice`, `:copy`,
`:read`, `:quit`), `?` every key, `q` quits.

## Settings

`~/.config/gpttui/config`, one `key = value` per line:

```
read_aloud = chatgpt   # chatgpt (ChatGPT's own voice) or susu
voice = cove           # ChatGPT's read aloud voice
```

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
