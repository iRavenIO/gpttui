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

## Deep research (measured live 2026-10-13, Free account)

Offered only in a normal chat; `ask --temp --tool research` is refused at
once. The pick leaves `[$deep-research](app://connector_openai_deep_research)`
in front of the question. The model calls the Deep Research App
(`api_tool.call_tool`, path `/Deep Research App/start`), and the stream ends
with a short "Deep Research has started ..." reply.

The research is not a message of the conversation. It lives in the app's
tool message, as a JSON string at `metadata.chatgpt_sdk.widget_state`
(`attribution_id` `connector_openai_deep_research`): `status` ("completed"
when done), `plan` (title, steps), `research_started_at`,
`research_stopped_at` and `report_message`, an assistant message whose
`content.parts` hold the report and whose `metadata.citations` mark spans
like `【19†L16-L24】` by rune index (`start_ix`, `end_ix`) with the page's
title and url. No other status values were seen yet: anything with fail,
error, cancel, abort or expire counts as failed, the rest as running.

gpttui reads it into `Thread.Research` (state running, done or failed,
report with citations as `[n](url)` links, sources) and shows the report as
an assistant message after the start reply. `ask --tool research` polls the
conversation every 30 s (never reloading the page) until the research is
done, up to `--wait` (default 45 min). `show ID --raw` prints ChatGPT's own
JSON.
