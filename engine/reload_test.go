package engine

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The page is never reloaded: Open and New use the app's own navigation.
func TestOpenAndNewNeverLoadThePage(t *testing.T) {
	fast(t)
	f := newFakePage(t)
	e := f.engine()
	path := func() string { f.mu.Lock(); defer f.mu.Unlock(); return f.path }
	id := "6acbd438-0000-83ed-b739-05758500b5fb"
	if _, err := e.Open(id); err != nil {
		t.Fatal(err)
	}
	if path() != "/c/"+id {
		t.Fatalf("open: path %s", path())
	}
	if err := e.New(true); err != nil {
		t.Fatal(err)
	}
	if path() != "/" || f.did("New chat") != 1 || f.did(labelTempOn) != 1 || len(f.present([]string{labelTempOff})) != 1 {
		t.Fatalf("temporary: path %s", path())
	}
	// from a temporary chat, New chat gives a normal one: no switch needed
	if err := e.New(false); err != nil {
		t.Fatal(err)
	}
	if f.did("New chat") != 2 || f.did(labelTempOn) != 1 || f.did(labelTempOff) != 0 {
		t.Fatal("normal: New chat once more, no switch")
	}
	e.SetModel("gpt-6")
	if err := e.New(false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	last := f.routes[len(f.routes)-1]
	f.mu.Unlock()
	if last != "/?model=gpt-6" || path() != "/" {
		t.Fatalf("model: route %s", last)
	}
	if f.navigations() != 0 {
		t.Fatalf("the page was loaded %d times", f.navigations())
	}
}

// A document load the engine did not ask for is logged, so a check can
// prove it does not happen.
func TestUnaskedPageLoadIsLogged(t *testing.T) {
	var got []string
	SetLog(func(format string, args ...any) { got = append(got, fmt.Sprintf(format, args...)) })
	defer SetLog(nil)
	e := &Engine{}
	ev := func(parent string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"frame": map[string]any{"id": "f", "parentId": parent}})
		return b
	}
	e.onEvent("Page.frameNavigated", ev("p")) // a frame inside the page
	if len(got) != 0 {
		t.Fatalf("an inner frame was logged: %v", got)
	}
	e.onEvent("Page.frameNavigated", ev(""))
	if len(got) != 1 || got[0] != "page load: by the page itself" {
		t.Fatalf("got %v", got)
	}
}

// Only loadPage may load a document, and nothing may reload the page:
// no Page.reload, no location.reload/assign/replace, no assignment to
// location.href, anywhere in gpttui's code.
func TestOnlyLoadPageLoadsTheDocument(t *testing.T) {
	bad := regexp.MustCompile(`Page\.reload|location\.(reload|assign|replace)\s*\(|location\.href\s*=[^=]|location\s*=[^=]`)
	var files []string
	for _, dir := range []string{".", "../ui", "../stream", ".."} {
		m, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		files = append(files, m...)
	}
	navigates := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if loc := bad.FindIndex(src); loc != nil {
			t.Errorf("%s: %q reloads the page", path, src[loc[0]:loc[1]])
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			ast.Inspect(d, func(n ast.Node) bool {
				lit, isLit := n.(*ast.BasicLit)
				if !isLit || !strings.Contains(lit.Value, "Page.navigate") {
					return true
				}
				navigates++
				if !ok || fn.Name.Name != "loadPage" {
					t.Errorf("%s: Page.navigate outside loadPage", fset.Position(lit.Pos()))
				}
				return true
			})
		}
	}
	if navigates != 1 {
		t.Fatalf("Page.navigate is used %d times; loadPage must be the one place", navigates)
	}
}
