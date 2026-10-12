package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
)

func init() { time.Local = time.UTC }

const pid = "g-p-0123456789abcdef"

func isUsage(err error) bool {
	var ce *cliError
	return errors.As(err, &ce)
}

func TestParseProjectsOK(t *testing.T) {
	yes := true
	no := false
	text := "be brief"
	dash := "-x"
	tests := []struct {
		name string
		args []string
		want projectsCmd
	}{
		{"default is list", nil, projectsCmd{Action: "list", Limit: 100}},
		{"list json limit", []string{"list", "--json", "--limit", "5"}, projectsCmd{Action: "list", JSON: true, Limit: 5}},
		{"list all", []string{"--all"}, projectsCmd{Action: "list", All: true, Limit: 100}},
		{"show", []string{"show", pid, "--json"}, projectsCmd{Action: "show", ID: pid, JSON: true}},
		{"show json first", []string{"show", "--json", pid}, projectsCmd{Action: "show", ID: pid, JSON: true}},
		{"new words", []string{"new", "My", "plan", "--instructions", text, "--memory", "project"},
			projectsCmd{Action: "new", Name: "My plan", Instructions: &text, ProjectOnly: &yes}},
		{"new shared", []string{"new", "A", "--memory=shared"}, projectsCmd{Action: "new", Name: "A", ProjectOnly: &no}},
		{"edit name", []string{"edit", pid, "--name", "B"}, projectsCmd{Action: "edit", ID: pid, Name: "B"}},
		{"edit instructions dash", []string{"edit", pid, "--instructions", "-x"}, projectsCmd{Action: "edit", ID: pid, Instructions: &dash}},
		{"edit file", []string{"edit", pid, "--instructions-file", "/tmp/i.txt"}, projectsCmd{Action: "edit", ID: pid, InstrFile: "/tmp/i.txt"}},
		{"edit memory", []string{"edit", pid, "--memory", "project"}, projectsCmd{Action: "edit", ID: pid, ProjectOnly: &yes}},
		{"delete", []string{"delete", pid, "--yes"}, projectsCmd{Action: "delete", ID: pid}},
		{"chats", []string{"chats", pid, "--limit", "3"}, projectsCmd{Action: "chats", ID: pid, Limit: 3}},
		{"source add", []string{"source", "add", pid, "a.txt", "b.txt"}, projectsCmd{Action: "source-add", ID: pid, Paths: []string{"a.txt", "b.txt"}}},
		{"source text", []string{"source", "text", pid, "Notes", "hello"}, projectsCmd{Action: "source-text", ID: pid, Title: "Notes", Text: "hello"}},
		{"source text file", []string{"source", "text", pid, "Notes", "--file", "n.md"}, projectsCmd{Action: "source-text", ID: pid, Title: "Notes", TextFile: "n.md"}},
		{"source rm", []string{"source", "rm", pid, "file_abc123"}, projectsCmd{Action: "source-rm", ID: pid, FileID: "file_abc123"}},
		{"chat", []string{"chat", pid, "hi", "there", "--model", "gpt-5"}, projectsCmd{Action: "chat", ID: pid, Text: "hi there", Model: "gpt-5"}},
		{"chat dash text", []string{"chat", pid, "--", "-5 is cold"}, projectsCmd{Action: "chat", ID: pid, Text: "-5 is cold"}},
		{"help", []string{"help"}, projectsCmd{Help: true}},
	}
	for _, tc := range tests {
		got, err := parseProjects(tc.args)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v want %+v", tc.name, got, tc.want)
		}
	}
}

func TestParseProjectsMistakes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		part string
	}{
		{"unknown command", []string{"frobnicate"}, "unknown projects command"},
		{"unknown flag", []string{"list", "--bogus"}, "unknown option --bogus"},
		{"single dash flag", []string{"list", "-j"}, "unknown option -j"},
		{"switch with value", []string{"list", "--json=1"}, "takes no value"},
		{"flag without value", []string{"new", "A", "--instructions"}, "needs a value"},
		{"list argument", []string{"list", "x"}, "takes no arguments"},
		{"bad limit", []string{"list", "--limit", "0"}, "--limit"},
		{"limit text", []string{"list", "--limit", "x"}, "--limit"},
		{"all and limit", []string{"list", "--all", "--limit", "3"}, "not be used together"},
		{"show no id", []string{"show"}, "which project"},
		{"show bad id", []string{"show", "abc"}, "not a ChatGPT project id"},
		{"show path id", []string{"show", "g-p-../x"}, "not a ChatGPT project id"},
		{"show two ids", []string{"show", pid, pid}, "too many"},
		{"new no name", []string{"new"}, "needs a name"},
		{"new blank name", []string{"new", " "}, "needs a name"},
		{"new bad memory", []string{"new", "A", "--memory", "x"}, "shared or project"},
		{"edit nothing", []string{"edit", pid}, "nothing to change"},
		{"edit empty name", []string{"edit", pid, "--name", " "}, "--name cannot be empty"},
		{"edit both instr", []string{"edit", pid, "--instructions", "a", "--instructions-file", "b"}, "not both"},
		{"edit extra", []string{"edit", pid, "x", "--name", "a"}, "too many"},
		{"delete no yes", []string{"delete", pid}, "add --yes"},
		{"delete no id", []string{"delete", "--yes"}, "which project"},
		{"delete bad id", []string{"delete", "g-x", "--yes"}, "not a ChatGPT project id"},
		{"delete yes value", []string{"delete", pid, "--yes=no"}, "takes no value"},
		{"chats extra", []string{"chats", pid, "x"}, "too many"},
		{"source none", []string{"source"}, "needs add"},
		{"source unknown", []string{"source", "zap", pid}, "unknown source command"},
		{"source add no files", []string{"source", "add", pid}, "which files"},
		{"source add bad id", []string{"source", "add", "nope", "a"}, "not a ChatGPT project id"},
		{"source text no text", []string{"source", "text", pid, "T"}, "title and the text"},
		{"source text both", []string{"source", "text", pid, "T", "x", "--file", "f"}, "not both"},
		{"source text no title", []string{"source", "text", pid}, "needs a title"},
		{"source rm no file", []string{"source", "rm", pid}, "which source file"},
		{"source rm bad file", []string{"source", "rm", pid, "../x"}, "not a ChatGPT file id"},
		{"chat no text", []string{"chat", pid}, "nothing to ask"},
		{"chat bad id", []string{"chat", "x", "hi"}, "not a ChatGPT project id"},
	}
	for _, tc := range tests {
		_, err := parseProjects(tc.args)
		if err == nil {
			t.Errorf("%s: no error", tc.name)
			continue
		}
		if !isUsage(err) {
			t.Errorf("%s: not a usage error: %v", tc.name, err)
		}
		if !strings.Contains(err.Error(), tc.part) {
			t.Errorf("%s: %q lacks %q", tc.name, err, tc.part)
		}
	}
}

func TestReadText(t *testing.T) {
	in := "typed"
	got, err := readText(&in, "", nil)
	if err != nil || got != &in {
		t.Fatalf("inline: %v %v", got, err)
	}
	got, err = readText(nil, "x", func(p string) ([]byte, error) { return []byte("from " + p), nil })
	if err != nil || *got != "from x" {
		t.Fatalf("file: %v %v", got, err)
	}
	if got, err = readText(nil, "", nil); err != nil || got != nil {
		t.Fatalf("none: %v %v", got, err)
	}
	if _, err = readText(nil, "x", func(string) ([]byte, error) { return nil, errors.New("no") }); err == nil {
		t.Fatal("read error swallowed")
	}
}

func TestCollect(t *testing.T) {
	pages := map[string][]int{"": {1, 2}, "a": {3, 4}, "b": {5}}
	next := map[string]string{"": "a", "a": "b", "b": ""}
	calls := 0
	fetch := func(c string) ([]int, string, error) { calls++; return pages[c], next[c], nil }

	got, _ := collect(fetch, 100, false)
	if !reflect.DeepEqual(got, []int{1, 2, 3, 4, 5}) || calls != 3 {
		t.Fatalf("all pages: %v %d", got, calls)
	}
	calls = 0
	got, _ = collect(fetch, 3, false)
	if !reflect.DeepEqual(got, []int{1, 2, 3}) || calls != 2 {
		t.Fatalf("limit: %v %d", got, calls)
	}
	got, _ = collect(fetch, 1, true)
	if len(got) != 5 {
		t.Fatalf("--all: %v", got)
	}
	if _, err := collect(func(string) ([]int, string, error) { return nil, "", errors.New("boom") }, 1, false); err == nil {
		t.Fatal("error lost")
	}
}

func TestCollectStopsOnRunaways(t *testing.T) {
	calls := 0
	same := func(string) ([]int, string, error) { calls++; return []int{1}, "x", nil }
	collect(same, 1000, true)
	if calls != 2 { // second answer repeats the cursor
		t.Fatalf("repeated cursor: %d calls", calls)
	}
	calls = 0
	endless := func(string) ([]int, string, error) { calls++; return []int{calls}, string(rune('a' + calls)), nil }
	got, _ := collect(endless, 1, true)
	if calls != maxPages || len(got) != maxPages {
		t.Fatalf("--all went on: %d calls, %d items", calls, len(got))
	}
	calls = 0
	got, _ = collect(endless, 7, false)
	if len(got) != 7 || calls != 7 {
		t.Fatalf("limit: %d %d", len(got), calls)
	}
}

func TestFormatProjects(t *testing.T) {
	when := time.Date(2026, 10, 12, 9, 5, 0, 0, time.UTC)
	if got, want := formatProjectLine(engine.Project{ID: pid, Name: "Plan B", Updated: when}), pid+"\t2026-10-12 09:05\tPlan B"; got != want {
		t.Errorf("project line %q want %q", got, want)
	}
	if got := formatProjectLine(engine.Project{ID: "x", Name: "n"}); got != "x\t-\tn" {
		t.Errorf("zero date: %q", got)
	}
	if got, want := formatConversationLine(engine.Conversation{ID: "c1", Title: "Hi", Updated: when}), "c1\t2026-10-12 09:05\tHi"; got != want {
		t.Errorf("chat line %q want %q", got, want)
	}
	d := engine.ProjectDetail{
		Project: engine.Project{ID: pid, Name: "Plan", Instructions: "be brief", ProjectOnlyMemory: true, Updated: when},
		Sources: []engine.ProjectFile{{ID: "file_1", Name: "notes.txt", Size: 12}},
	}
	want := "id: " + pid + "\nname: Plan\nmemory: project\nupdated: 2026-10-12 09:05\n\ninstructions:\nbe brief\n\nsources:\nfile_1\t12\tnotes.txt\n"
	if got := formatProjectDetail(d); got != want {
		t.Errorf("detail:\n%q\nwant\n%q", got, want)
	}
}
