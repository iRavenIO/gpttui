package engine

import "testing"

func TestReportAfter(t *testing.T) {
	msgs := []Message{
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: "Deep Research has started"},
	}
	if _, ok := reportAfter(msgs, 2); ok {
		t.Fatal("no report yet")
	}
	msgs = append(msgs, Message{Role: "assistant", Text: "  "}, Message{Role: "assistant", Text: "the report"})
	if m, ok := reportAfter(msgs, 2); !ok || m.Text != "the report" {
		t.Fatalf("got %v %v", m, ok)
	}
}
