# Composer tools (measured live 2026-10-12, Free account)

The composer has a button `aria-label="Add files and more"`. A script click
(`el.click()` or dispatched pointer events) does NOT open its menu; a real
mouse press and release at the button's centre (CDP `Input.dispatchMouseEvent`)
does. The menu is plain `BUTTON`s (no role, no data-testid), each with a
title line and a description line:

| Item | Description line |
|---|---|
| Add photos & files | Upload from computer |
| Add from library | Browse and search your files |
| Create image | Visualize anything |
| Web search | Find real-time news and info |
| Deep research | Get a detailed report |
| Sketch | Draw and attach an image |
| Thinking | Selected (a state line instead of a description) |
| AllTrails, Template Creator, Presentations, PDF, Documents | connectors and skills |
| Work in a project | Start a chat in a project |

Also in the composer: a chip button with the text `Think` (`aria-pressed`
false when seen), next to `Dictate` and `Start Voice`. No Study or Canvas
entry exists for this account. Not measured: what a picked tool looks like in
the composer (chip, how to remove it), and whether Thinking toggles.

## Deep research (not measured yet)

Offered only in a normal chat; `ask --temp --tool research` is refused at
once. The answer stream ends with a short "research has started" reply, so
`ask --tool research` then polls the conversation (every 30 s, up to `--wait`,
default 45 min) for the next assistant message with text and returns it as
`answer` with `"research":"done"`. A timeout error names the conversation;
`show ID --raw` prints ChatGPT's own JSON to learn how the report is stored
(it may be hidden or of another content type, which `show` skips).
