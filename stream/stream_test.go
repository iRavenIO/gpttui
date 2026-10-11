package stream

import (
	"math/rand"
	"os"
	"strings"
	"testing"
)

const (
	fixtureConv = "6acbc159-3010-83eb-ab41-a107d4a139b9"
	fixtureText = "Tiny soot sprites dance where moonbeams glow,  \n" +
		"Through dusty halls, like stars in snow.\n\n" +
		"```go\npackage main\n\nimport \"fmt\"\n\n" +
		"func main() {\n    fmt.Println(\"Hello, World!\")\n}\n```"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../testdata/stream-v1.txt")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func last(t *testing.T, ups []Update) Update {
	t.Helper()
	if len(ups) == 0 {
		t.Fatal("no updates")
	}
	return ups[len(ups)-1]
}

func checkFixture(t *testing.T, ups []Update) {
	t.Helper()
	u := last(t, ups)
	if u.Text != fixtureText {
		t.Errorf("text mismatch:\n got %q\nwant %q", u.Text, fixtureText)
	}
	if u.ConversationID != fixtureConv {
		t.Errorf("conversation id = %q", u.ConversationID)
	}
	if !u.Done {
		t.Error("Done not set on final update")
	}
	if u.MessageID != "4f4c7a5c-67b9-4c28-ab66-1125f750df2b" {
		t.Errorf("message id = %q", u.MessageID)
	}
}

func TestFixtureWhole(t *testing.T) {
	checkFixture(t, New().Feed(readFixture(t)))
}

func TestFixtureByLine(t *testing.T) {
	d := New()
	var ups []Update
	for _, l := range strings.SplitAfter(string(readFixture(t)), "\n") {
		ups = append(ups, d.Feed([]byte(l))...)
	}
	checkFixture(t, ups)
}

func TestFixtureRandomChunks(t *testing.T) {
	data := readFixture(t)
	rng := rand.New(rand.NewSource(42))
	for _, max := range []int{1, 2, 3, 5, 7, 16, 64, 255, 1000, 5000} {
		for round := 0; round < 20; round++ {
			d := New()
			var ups []Update
			for i := 0; i < len(data); {
				n := 1
				if max > 1 {
					n = 1 + rng.Intn(max)
				}
				if i+n > len(data) {
					n = len(data) - i
				}
				ups = append(ups, d.Feed(data[i:i+n])...)
				i += n
			}
			checkFixture(t, ups)
		}
	}
}

func TestFixtureTextGrows(t *testing.T) {
	ups := New().Feed(readFixture(t))
	prev := ""
	for _, u := range ups {
		if !strings.HasPrefix(u.Text, prev) {
			t.Fatalf("text went backwards: %q after %q", u.Text, prev)
		}
		prev = u.Text
	}
	if ups[0].Text != "Tiny soot sprites dance" {
		t.Errorf("first text = %q", ups[0].Text)
	}
}

const asstStart = `data: {"v":{"message":{"id":"m1","author":{"role":"assistant"},"content":{"content_type":"text","parts":["Hel"]},"status":"in_progress"},"conversation_id":"c1"}}` + "\n"

func TestStringOnlyReusesLastPathAndOp(t *testing.T) {
	in := asstStart +
		`data: {"p":"/message/content/parts/0","o":"append","v":"lo"}` + "\n" +
		`data: {"v":" wor"}` + "\n" +
		`data: {"v":"ld"}` + "\n"
	u := last(t, New().Feed([]byte(in)))
	if u.Text != "Hello world" || u.ConversationID != "c1" || u.MessageID != "m1" {
		t.Errorf("got %+v", u)
	}
}

func TestReplaceOnParts(t *testing.T) {
	in := asstStart +
		`data: {"o":"patch","v":[{"p":"/message/content/parts/0","o":"replace","v":"Fixed"}]}` + "\n"
	if u := last(t, New().Feed([]byte(in))); u.Text != "Fixed" {
		t.Errorf("got %q", u.Text)
	}
}

func TestUnknownTypeIgnored(t *testing.T) {
	in := asstStart +
		`data: {"type":"brand_new_thing","conversation_id":"c2","x":1}` + "\n" +
		`data: {"p":"/message/unknown","o":"weird","v":[1,2]}` + "\n"
	ups := New().Feed([]byte(in))
	if len(ups) != 1 || ups[0].Text != "Hel" || ups[0].Done {
		t.Errorf("got %+v", ups)
	}
}

func TestMalformedLineSkipped(t *testing.T) {
	in := asstStart +
		`data: {"v": {broken` + "\n" +
		"data: \n" +
		"event: delta\n" +
		`data: {"v":[{"p":"/message/content/parts/0","o":"append","v":"p"}]}` + "\r\n"
	if u := last(t, New().Feed([]byte(in))); u.Text != "Help" {
		t.Errorf("got %q", u.Text)
	}
}

func TestSecondAssistantMessageReplaces(t *testing.T) {
	in := asstStart +
		`data: {"v":{"message":{"id":"m2","author":{"role":"assistant"},"content":{"content_type":"text","parts":["Second"]}}}}` + "\n" +
		`data: {"p":"/message/content/parts/0","o":"append","v":"!"}` + "\n" +
		"data: [DONE]\n"
	u := last(t, New().Feed([]byte(in)))
	if u.Text != "Second!" || u.MessageID != "m2" || !u.Done {
		t.Errorf("got %+v", u)
	}
}

func TestNonAnswerMessagesSilent(t *testing.T) {
	in := `data: {"v":{"message":{"id":"s","author":{"role":"system"},"content":{"content_type":"text","parts":["secret"]}}}}` + "\n" +
		`data: {"v":{"message":{"id":"e","author":{"role":"assistant"},"content":{"content_type":"model_editable_context","parts":["ctx"]}}}}` + "\n" +
		`data: {"v":{"message":{"id":"u","author":{"role":"user"},"content":{"content_type":"text","parts":["hi"]}}}}` + "\n"
	if ups := New().Feed([]byte(in)); len(ups) != 0 {
		t.Errorf("got %+v", ups)
	}
}

func TestMultiByteSplit(t *testing.T) {
	in := `data: {"v":{"message":{"id":"m","author":{"role":"assistant"},"content":{"content_type":"text","parts":["سلام"]}}}}` + "\n" +
		`data: {"p":"/message/content/parts/0","o":"append","v":" دنیا"}` + "\n"
	b := []byte(in)
	for cut := 1; cut < len(b); cut++ {
		d := New()
		ups := append(d.Feed(b[:cut]), d.Feed(b[cut:])...)
		if u := last(t, ups); u.Text != "سلام دنیا" {
			t.Fatalf("cut %d: got %q", cut, u.Text)
		}
	}
}

// A tool round and a hidden message come before the real answer; only the
// answer may show.
func TestToolRoundAndHiddenSkipped(t *testing.T) {
	in := `data: {"v":{"message":{"id":"h","author":{"role":"assistant"},"content":{"content_type":"text","parts":["hidden note"]},"metadata":{"is_visually_hidden_from_conversation":true},"recipient":"all"}}}` + "\n" +
		`data: {"v":{"message":{"id":"t1","author":{"role":"assistant"},"content":{"content_type":"text","parts":["search(\"go\")"]},"recipient":"web.run","channel":"commentary"}}}` + "\n" +
		`data: {"p":"/message/content/parts/0","o":"append","v":" more"}` + "\n" +
		`data: {"v":{"message":{"id":"t2","author":{"role":"tool","name":"web.run"},"content":{"content_type":"text","parts":["results"]},"recipient":"all"}}}` + "\n" +
		`data: {"v":{"message":{"id":"r","author":{"role":"assistant"},"content":{"content_type":"text","parts":["thinking"]},"recipient":"all","channel":"analysis"}}}` + "\n" +
		`data: {"v":{"message":{"id":"a","author":{"role":"assistant"},"content":{"content_type":"text","parts":["The"]},"recipient":"all","channel":"final"}}}` + "\n" +
		`data: {"p":"/message/content/parts/0","o":"append","v":" answer"}` + "\n" +
		"data: [DONE]\n"
	ups := New().Feed([]byte(in))
	for _, u := range ups {
		if u.MessageID != "a" || !strings.HasPrefix(u.Text, "The") {
			t.Fatalf("leaked a non-answer: %+v", u)
		}
	}
	if u := last(t, ups); u.Text != "The answer" || !u.Done {
		t.Errorf("got %+v", u)
	}
}

// Recipient, channel and hidden may also change by patch after the start.
func TestPatchedRecipientAndHidden(t *testing.T) {
	in := `data: {"v":{"message":{"id":"x","author":{"role":"assistant"},"content":{"content_type":"text","parts":[""]},"recipient":"all"}}}` + "\n" +
		`data: {"o":"patch","v":[{"p":"/message/recipient","o":"replace","v":"python"},{"p":"/message/content/parts/0","o":"append","v":"print(1)"}]}` + "\n" +
		`data: {"v":{"message":{"id":"y","author":{"role":"assistant"},"content":{"content_type":"text","parts":[""]},"channel":null}}}` + "\n" +
		`data: {"o":"patch","v":[{"p":"/message/metadata/is_visually_hidden_from_conversation","o":"replace","v":true},{"p":"/message/content/parts/0","o":"append","v":"secret"}]}` + "\n" +
		`data: {"v":{"message":{"id":"z","author":{"role":"assistant"},"content":{"content_type":"text","parts":["ok"]}}}}` + "\n" +
		"data: [DONE]\n"
	ups := New().Feed([]byte(in))
	for _, u := range ups {
		if u.MessageID != "z" {
			t.Fatalf("leaked a non-answer: %+v", u)
		}
	}
	if u := last(t, ups); u.Text != "ok" || !u.Done {
		t.Errorf("got %+v", u)
	}
}

// A new chat's title comes in the answer stream (measured live
// 2026-10-11), before message_stream_complete.
func TestTitleGeneration(t *testing.T) {
	in := `data: {"p":"","o":"add","v":{"message":{"id":"m1","author":{"role":"assistant"},"content":{"content_type":"text","parts":["Hi"]},"recipient":"all"},"conversation_id":"c1"}}
data: {"type":"title_generation","title":"Greeting","conversation_id":"c1"}
data: {"type":"title_generation","title":"  ","conversation_id":"c1"}
data: {"type":"message_stream_complete","conversation_id":"c1"}
`
	ups := New().Feed([]byte(in))
	var titles []string
	for _, u := range ups {
		if u.Title != "" {
			titles = append(titles, u.Title)
			if u.ConversationID != "c1" || u.Text != "Hi" || u.Done {
				t.Fatalf("title update %+v", u)
			}
		}
	}
	if len(titles) != 1 || titles[0] != "Greeting" || !last(t, ups).Done {
		t.Fatalf("titles %v", titles)
	}
}
