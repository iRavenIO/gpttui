package engine

import (
	"strings"
	"testing"
)

const gizmoBody = `{"gizmo":{"id":"g-p-6acd1ff760a48191a83fc7ea78d48490","short_url":"g-p-6acd-gpttui-probe","instructions":"Answer in one short sentence.","display":{"name":"gpttui-probe","description":"","emoji":null,"theme":null},"created_at":"2026-10-12T17:59:19.398106+00:00","updated_at":"2026-10-12T17:59:19.594408+00:00","last_interacted_at":"2026-10-12T17:59:20.224937+00:00","memory_scope":"project_v2","is_archived":false,"current_user_permission":{"can_delete":true}},"tools":[],"files":[{"file_id":"file_000000004d6c81f48b98ae431803c5ea","name":"probe-notes.txt","type":"text/plain","size":39}]}`

func TestParseProjectDetail(t *testing.T) {
	d, err := parseProjectDetail(gizmoBody)
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "g-p-6acd1ff760a48191a83fc7ea78d48490" || d.Name != "gpttui-probe" || d.Instructions != "Answer in one short sentence." || !d.ProjectOnlyMemory || !d.CanDelete {
		t.Fatalf("project %+v", d.Project)
	}
	if d.Created.IsZero() || len(d.Sources) != 1 || d.Sources[0].Name != "probe-notes.txt" || d.Sources[0].Size != 39 || d.Sources[0].ID != "file_000000004d6c81f48b98ae431803c5ea" {
		t.Fatalf("sources %+v created %v", d.Sources, d.Created)
	}
	if _, err := parseProjectDetail(`{"x":1}`); err == nil {
		t.Fatal("a body without a project is an error")
	}
}

func TestParseProjectListTakesEveryWrapping(t *testing.T) {
	one := `{"gizmo":{"id":"g-p-a1","display":{"name":"A"}}}`
	two := `{"resource":{"gizmo":{"id":"g-p-b2","display":{"name":"B"}}}}`
	three := `{"id":"g-p-c3","display":{"name":"C"}}`
	other := `{"gizmo":{"id":"g-abc","display":{"name":"A GPT, not a project"}}}`
	got, cursor, err := parseProjectList(`{"items":[` + strings.Join([]string{one, two, three, other}, ",") + `],"cursor":"next-1"}`)
	if err != nil || cursor != "next-1" || len(got) != 3 || got[0].Name != "A" || got[1].Name != "B" || got[2].Name != "C" {
		t.Fatalf("%+v %q %v", got, cursor, err)
	}
	got, cursor, _ = parseProjectList(`{"items":[],"cursor":null}`)
	if len(got) != 0 || cursor != "" {
		t.Fatalf("empty list: %+v %q", got, cursor)
	}
}

func TestProjectIDsAreChecked(t *testing.T) {
	for _, bad := range []string{"", "abc", "g-abc", "g-p-../x", "g-p-a b", "g-p-a/b", "g-p-a?x=1"} {
		if CheckProjectID(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if CheckProjectID("g-p-6acd1ff760a48191a83fc7ea78d48490") != nil {
		t.Error("a real id was refused")
	}
}

func TestChatPath(t *testing.T) {
	path, there := chatPath("", "abc")
	if path != "/c/abc" || !there("/c/abc") || there("/g/g-p-1/c/abc") {
		t.Errorf("plain chat: %q", path)
	}
	path, there = chatPath("g-p-1", "abc")
	if path != "/g/g-p-1/c/abc" {
		t.Errorf("project chat path %q", path)
	}
	for p, want := range map[string]bool{
		"/g/g-p-1/c/abc":           true,
		"/g/g-p-1-susu-arch/c/abc": true,
		"/c/abc":                   false, // the app has not moved on yet
		"/g/g-p-1/project":         false,
		"/g/g-p-2/c/abc":           false,
	} {
		if there(p) != want {
			t.Errorf("there(%q) = %v, want %v", p, !want, want)
		}
	}
}
