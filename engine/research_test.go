package engine

import (
	"encoding/json"
	"strings"
	"testing"
)

// researchThread is the shape measured live 2026-10-13: question, the app
// call, the app's tool message holding the research, the start reply.
func researchThread(t *testing.T, state string) string {
	sdk, _ := json.Marshal(map[string]any{"attribution_id": "connector_openai_deep_research", "widget_state": state})
	msg := func(id, role, name, ct string, parts []any, sdk json.RawMessage, ts float64) map[string]any {
		m := map[string]any{"id": id, "create_time": ts, "author": map[string]any{"role": role, "name": name},
			"content": map[string]any{"content_type": ct, "parts": parts}, "metadata": map[string]any{}}
		if sdk != nil {
			m["metadata"] = map[string]any{"chatgpt_sdk": sdk}
		}
		return m
	}
	doc := map[string]any{"title": "T", "current_node": "r", "mapping": map[string]any{
		"q": map[string]any{"parent": "", "message": msg("q", "user", "", "text", []any{"question"}, nil, 100)},
		"c": map[string]any{"parent": "q", "message": msg("c", "assistant", "", "code", nil, nil, 101)},
		"t": map[string]any{"parent": "c", "message": msg("t", "tool", "api_tool.call_tool", "code", nil, sdk, 102)},
		"r": map[string]any{"parent": "t", "message": msg("r", "assistant", "", "text", []any{"Deep Research has started"}, nil, 103)},
	}}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestResearchDone(t *testing.T) {
	state := `{"status":"completed","research_started_at":"2026-10-13T17:36:46.559388Z","research_stopped_at":"2026-10-13T17:42:38.289878Z",
	"plan":{"title":"Capital"},"report_message":{"content":{"content_type":"text","parts":["Amsterdam is the capital【19†L16-L24】. Since 1814【32†L1-L2】, again【19†L16-L24】."]},
	"metadata":{"citations":[
	 {"start_ix":24,"end_ix":36,"metadata":{"title":"Art 32","url":"https://www.example.nl/a32"}},
	 {"start_ix":48,"end_ix":58,"metadata":{"title":"Wiki","url":"https://en.wikipedia.org/x"}},
	 {"start_ix":65,"end_ix":77,"metadata":{"title":"Art 32","url":"https://www.example.nl/a32"}}]}}}`
	th, err := parseThread("id", researchThread(t, state))
	if err != nil {
		t.Fatal(err)
	}
	r := th.Research
	if r == nil || r.State != "done" || r.Title != "Capital" || r.Stopped.IsZero() {
		t.Fatalf("research %+v", r)
	}
	want := "Amsterdam is the capital [1](https://www.example.nl/a32). Since 1814 [2](https://en.wikipedia.org/x), again [1](https://www.example.nl/a32)."
	if r.Report != want {
		t.Fatalf("report\n got %q\nwant %q", r.Report, want)
	}
	if len(r.Sources) != 2 || r.Sources[0].Domain != "example.nl" {
		t.Fatalf("sources %+v", r.Sources)
	}
	// show lists the report after the start reply
	if n := len(th.Messages); n != 3 || th.Messages[1].Text != "Deep Research has started" || th.Messages[2].Text != want {
		t.Fatalf("messages %+v", th.Messages)
	}
}

func TestResearchRunningAndFailed(t *testing.T) {
	for state, want := range map[string]string{
		``: "running",
		`{"status":"in_progress","plan":{"title":"x"}}`: "running",
		`{"status":"failed"}`:                           "failed",
		`{"status":"completed"}`:                        "failed", // done without a report
	} {
		th, err := parseThread("id", researchThread(t, state))
		if err != nil {
			t.Fatal(err)
		}
		if th.Research == nil || th.Research.State != want {
			t.Fatalf("%s: got %+v, want %s", state, th.Research, want)
		}
		if len(th.Messages) != 2 || strings.Contains(th.Messages[1].Text, "【") {
			t.Fatalf("%s: messages %+v", state, th.Messages)
		}
	}
}
