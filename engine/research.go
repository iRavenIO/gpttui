package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Deep research (measured live 2026-10-13, Free account, see
// docs/composer-tools.md) is an app: the answer stream ends with a short
// "research has started" reply, and the research lives in the metadata of
// the app's tool message (author api_tool.call_tool), as a JSON string at
// metadata.chatgpt_sdk.widget_state. Its "status" says how far it is
// ("completed" when done) and "report_message" holds the report, a plain
// assistant message with citations. The report never becomes a message of
// the conversation itself.

const researchApp = "connector_openai_deep_research"

// Research is the state of a deep research in a conversation.
type Research struct {
	State   string    `json:"state"`  // "running" | "done" | "failed"
	Status  string    `json:"status"` // ChatGPT's own word for it
	Title   string    `json:"title,omitempty"`
	Started time.Time `json:"started,omitempty"`
	Stopped time.Time `json:"stopped,omitempty"`
	Report  string    `json:"report,omitempty"` // markdown; citations are [n](url) links
	Sources []Source  `json:"sources,omitempty"`
	Created time.Time `json:"-"` // when the app was called
}

// ErrNoResearchInTemp is why a temporary chat cannot take the research tool.
var ErrNoResearchInTemp = errors.New("deep research is not offered in a temporary chat")

// ErrNoResearch is why the menu has no deep research in a normal chat.
var ErrNoResearch = errors.New("deep research is not available on this account now (the monthly deep researches may be used up)")

// ErrResearchTimeout is returned when the report did not arrive in time.
var ErrResearchTimeout = errors.New("deep research is still running: the report has not arrived yet")

// researchPoll is how often the conversation is read while waiting.
var researchPoll = 30 * time.Second

// researchState turns ChatGPT's status into running, done or failed.
func researchState(status string, report bool) string {
	s := strings.ToLower(status)
	switch {
	case s == "completed" || s == "complete" || s == "done" || s == "finished":
		if report {
			return "done"
		}
		return "failed"
	case strings.Contains(s, "fail") || strings.Contains(s, "error") || strings.Contains(s, "cancel") || strings.Contains(s, "abort") || strings.Contains(s, "expire"):
		return "failed"
	}
	return "running"
}

// parseResearch reads the research from a tool message's
// metadata.chatgpt_sdk; ok is
// false when the message is not the deep research app's.
func parseResearch(sdk json.RawMessage, created time.Time) (*Research, bool) {
	var md struct {
		SDK struct {
			App   string `json:"attribution_id"`
			State string `json:"widget_state"`
		}
	}
	if len(sdk) == 0 || json.Unmarshal(sdk, &md.SDK) != nil || md.SDK.App != researchApp {
		return nil, false
	}
	var ws struct {
		Status  string `json:"status"`
		Started string `json:"research_started_at"`
		Stopped string `json:"research_stopped_at"`
		Plan    struct {
			Title string `json:"title"`
		} `json:"plan"`
		Report *struct {
			Content struct {
				Parts []json.RawMessage `json:"parts"`
			} `json:"content"`
			Metadata struct {
				Citations []struct {
					Start    int `json:"start_ix"`
					End      int `json:"end_ix"`
					Metadata struct {
						Title string `json:"title"`
						URL   string `json:"url"`
						Text  string `json:"text"`
					} `json:"metadata"`
				} `json:"citations"`
			} `json:"metadata"`
		} `json:"report_message"`
	}
	r := &Research{Created: created}
	if md.SDK.State == "" || json.Unmarshal([]byte(md.SDK.State), &ws) != nil {
		// called, but the app has said nothing yet
		r.State = "running"
		return r, true
	}
	r.Status, r.Title = ws.Status, ws.Plan.Title
	r.Started = parseTime(json.RawMessage(`"` + ws.Started + `"`))
	r.Stopped = parseTime(json.RawMessage(`"` + ws.Stopped + `"`))
	if ws.Report != nil {
		var parts []string
		for _, p := range ws.Report.Content.Parts {
			if s := partText(p); s != "" {
				parts = append(parts, s)
			}
		}
		text := []rune(strings.Join(parts, "\n"))
		// The citations mark spans like 【19†L16-L24】 by rune index; they
		// become numbered links, the same page keeping its number.
		var b strings.Builder
		num := map[string]int{}
		at := 0
		for _, c := range ws.Report.Metadata.Citations {
			if c.Start < at || c.End > len(text) || c.Start > c.End {
				continue
			}
			b.WriteString(string(text[at:c.Start]))
			at = c.End
			u := c.Metadata.URL
			if u == "" {
				continue
			}
			n, ok := num[u]
			if !ok {
				r.Sources = append(r.Sources, Source{URL: u, Title: c.Metadata.Title, Domain: domainOf(u), Snippet: c.Metadata.Text})
				n = len(r.Sources)
				num[u] = n
			}
			fmt.Fprintf(&b, " [%d](%s)", n, u)
		}
		b.WriteString(string(text[at:]))
		r.Report = strings.TrimSpace(b.String())
	}
	r.State = researchState(r.Status, r.Report != "")
	return r, true
}

// domainOf is the host of a URL without "www.".
func domainOf(u string) string {
	s := u
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimPrefix(s, "www.")
}

// WaitReport waits up to limit for the deep research that a message sent
// at sent (or later) started in the conversation, and returns it when it is
// done. It reads the conversation by the page's own request, never reloads
// the page, and calls progress at every poll while the research runs.
func (e *Engine) WaitReport(id string, sent time.Time, limit time.Duration, progress func(time.Duration, *Research)) (*Research, error) {
	start := time.Now()
	misses := 0
	for {
		t, err := e.Thread(id)
		if err != nil && (errors.Is(err, ErrRateLimited) || errors.Is(err, ErrNotSignedIn)) {
			return nil, err
		}
		var r *Research
		if err == nil && t.Research != nil && !t.Research.Created.Before(sent.Add(-time.Minute)) {
			r = t.Research
		}
		switch {
		case r != nil && r.State == "done":
			return r, nil
		case r != nil && r.State == "failed":
			return r, fmt.Errorf("deep research failed (ChatGPT says %q); conversation %s", r.Status, id)
		case r == nil && err == nil:
			// the reply ended without calling the app: it says why
			if misses++; misses >= 2 {
				last := ""
				if n := len(t.Messages); n > 0 && t.Messages[n-1].Role == "assistant" {
					last = ": " + strings.TrimSpace(t.Messages[n-1].Text)
				}
				return nil, fmt.Errorf("ChatGPT did not start a deep research%s", last)
			}
		}
		el := time.Since(start)
		if el+researchPoll > limit {
			return r, fmt.Errorf("%w (waited %d minutes; read it later with: gpttui show %s --json)", ErrResearchTimeout, int(el.Minutes()), id)
		}
		if progress != nil {
			progress(el, r)
		}
		select {
		case <-e.c.dead:
			return nil, errEngineStopped
		case <-time.After(researchPoll):
		}
	}
}

// RawConversation is the conversation's JSON as ChatGPT sends it, for
// studying shapes that parseThread does not know.
func (e *Engine) RawConversation(id string) (string, error) {
	if err := CheckID("conversation", id); err != nil {
		return "", err
	}
	return e.call("conversation", 30*time.Second, id)
}
