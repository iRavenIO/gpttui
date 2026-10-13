package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
	"gitlab.com/koushamad/gpttui/ui"
)

const usage = `gpttui: ChatGPT in the terminal

  gpttui                   the window
  gpttui login             sign in once (a window opens and closes itself once you are in)
  gpttui setup [--update]  get the browser engine now (done by itself on the first run)
  gpttui ask [--temp] [--chat ID] [--project ID] [--model SLUG] [--tool NAME] [--wait 45m] [--json] [--file PATH]... TEXT
                           send TEXT (and the files) and print the answer as it arrives
  gpttui list [--json]     conversations, newest first (saved list if read < 1 min ago)
  gpttui show ID [--json|--raw]  one conversation (--raw: ChatGPT's own JSON)
  gpttui projects ...      projects: list, show, new, edit, delete, chats, source, chat (gpttui projects help)
  gpttui library ...       the Library: list, folders, usage, mkdir, rename, move, favorite, trash,
                           restore, forever, rmdir, upload, download (gpttui library help)
  gpttui models [--json]   the models this account can use
  gpttui share ID [--json] make a public link to a conversation (anyone with it can read it)
  gpttui unshare SHARE_ID  remove a link made by share
  gpttui player status|pause|play [--json]
                           reading aloud in the open window: ask, pause, play again
  gpttui stop              shut the hidden browser down
  gpttui version
`

// version is set at build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	args := os.Args[min(2, len(os.Args)):]
	switch cmd {
	case "":
		if err := runWindow(); err != nil {
			fail(err)
		}
	case "login":
		if err := engine.Setup(false, printProgress); err != nil {
			fail(err)
		}
		if err := login(); err != nil {
			fail(err)
		}
		fmt.Println("Signed in. Run: gpttui")
	case "setup":
		if err := engine.Setup(len(args) > 0 && args[0] == "--update", printProgress); err != nil {
			fail(err)
		}
		fmt.Println("browser engine ready")
	case "ask":
		ask(args)
	case "list":
		list(args)
	case "show":
		show(args)
	case "projects":
		projects(args)
	case "library":
		library(args)
	case "models":
		models(args)
	case "share":
		share(args)
	case "unshare":
		unshare(args)
	case "player":
		player(args)
	case "stop":
		// The window owns the engine while it is open; q in the window stops it.
		if engine.WindowOpen() {
			fail(errors.New("a gpttui window is using ChatGPT: quit it with q, which also stops the browser"))
		}
		engine.Shutdown()
	case "-v", "--version", "version":
		fmt.Println("gpttui", version)
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
}

// login runs the sign-in window and says what is going on.
func login() error {
	ok, err := engine.Login(func() {
		fmt.Println("gpttui: ChatGPT is open in a window. Sign in there; it closes by itself once you are in.")
	})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("not signed in: the window was closed. Run gpttui login to try again")
	}
	return nil
}

// withEngine runs one command in a ChatGPT page of its own, so a gpttui
// window's page is never touched, and closes that page afterwards. It
// shuts the browser down again unless it was running before. Ctrl+C, a
// kill or a closed terminal stop a running answer and clean up the same
// way, then exit with 130.
func withEngine(fn func(e *engine.Engine) error) {
	if err := inEngine(fn); err != nil {
		fail(err)
	}
}

// inEngine is withEngine that returns the error instead of exiting.
func inEngine(fn func(e *engine.Engine) error) error {
	if len(os.Args) > 1 {
		openLog(os.Args[1])
	}
	if err := engine.Setup(false, printProgress); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	wasUp := engine.Running()
	cleanup := func(e *engine.Engine) {
		if e != nil {
			e.Close()
		}
		if !wasUp {
			engine.Shutdown()
		}
	}

	var mu sync.Mutex
	var cur *engine.Engine
	done := make(chan error, 1)
	go func() {
		e, err := engine.StartTab(ctx)
		if err != nil {
			done <- err
			return
		}
		mu.Lock()
		cur = e
		mu.Unlock()
		err = signedIn(e)
		if err == nil {
			err = fn(e)
		}
		done <- err
	}()

	select {
	case err := <-done:
		cleanup(cur)
		return err
	case <-ctx.Done():
		mu.Lock()
		e := cur
		mu.Unlock()
		if e != nil {
			e.Stop()
		}
		// StartTab gives up on the cancelled ctx; wait a moment for it so
		// its page is closed too.
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		mu.Lock()
		e = cur
		mu.Unlock()
		cleanup(e)
		os.Exit(130)
	}
	return nil
}

func signedIn(e *engine.Engine) error {
	ok, _, err := e.SignedIn()
	if err != nil {
		return err
	}
	if !ok {
		return engine.ErrNotSignedIn
	}
	return nil
}

// fileList is a flag that can be given more than once.
type fileList []string

func (f *fileList) String() string     { return strings.Join(*f, ",") }
func (f *fileList) Set(v string) error { *f = append(*f, v); return nil }

func ask(args []string) {
	fs := flag.NewFlagSet("ask", flag.ExitOnError)
	temp := fs.Bool("temp", false, "use a temporary chat (not kept in the history)")
	chat := fs.String("chat", "", "continue this conversation")
	asJSON := fs.Bool("json", false, "print one JSON object at the end: conversation_id, title, answer")
	model := fs.String("model", "", "use this model (gpttui models lists the slugs)")
	project := fs.String("project", "", "start the chat in this project (gpttui projects list shows the ids)")
	tool := fs.String("tool", "", "tool for this message: "+strings.Join(engine.ToolNames(), ", "))
	var files fileList
	fs.Var(&files, "file", "attach this file (repeatable)")
	wait := fs.Duration("wait", 45*time.Minute, "with --tool research: how long to wait for the report")
	fs.Parse(args)
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" && len(files) == 0 {
		fail(errors.New("nothing to ask: gpttui ask [--file PATH] TEXT"))
	}
	if err := engine.CheckFiles(files); err != nil {
		fail(err)
	}
	research := strings.EqualFold(strings.TrimSpace(*tool), "research")
	if research && *temp {
		fail(engine.ErrNoResearchInTemp)
	}
	withEngine(func(e *engine.Engine) error {
		if *project != "" && (*chat != "" || *temp) {
			return errors.New("--project starts a new chat in the project: it cannot be used with --chat or --temp")
		}
		if *chat != "" {
			if _, err := e.Open(*chat); err != nil {
				return err
			}
		} else if *project != "" {
			if err := e.NewInProject(*project); err != nil {
				return err
			}
		} else if err := e.New(*temp); err != nil {
			return err
		}
		if *model != "" {
			e.SetModel(*model)
		}
		if *tool != "" {
			if err := e.SetTool(*tool); err != nil {
				return err
			}
		}
		sent := time.Now()
		events, err := e.Send(text, files)
		if err != nil {
			return err
		}
		// Text is the whole answer so far: print only what is new.
		out := struct {
			ConversationID string          `json:"conversation_id"`
			Title          string          `json:"title"`
			Answer         string          `json:"answer"`
			Research       string          `json:"research,omitempty"` // --tool research: "done"
			Sources        []engine.Source `json:"sources,omitempty"`  // the pages the report cites
		}{ConversationID: *chat}
		for ev := range events {
			if ev.Kind == "error" {
				return ev.Err
			}
			if ev.ConversationID != "" {
				out.ConversationID = ev.ConversationID
			}
			if ev.Title != "" {
				out.Title = ev.Title
			}
			out.Answer = ev.Text
			if ev.Kind == "done" {
				break
			}
		}
		if research {
			// The stream ends with "research has started"; the report comes
			// later, in the research app's state (engine/research.go).
			if out.ConversationID == "" {
				return errors.New("ChatGPT did not say which conversation the deep research is in")
			}
			r, err := e.WaitReport(out.ConversationID, sent, *wait, func(d time.Duration, r *engine.Research) {
				fmt.Fprintf(os.Stderr, "gpttui: deep research is running (%d min)\n", int(d.Minutes()))
			})
			if err != nil {
				return err
			}
			out.Answer, out.Research, out.Sources = r.Report, r.State, r.Sources
			if *asJSON {
				return printJSON(out)
			}
			fmt.Println(out.Answer)
			return nil
		}
		// The answer carries ChatGPT's widget tags; the window turns them
		// into markdown, so the command line does too (sources give the
		// citation links; a chat that is not kept has none).
		var src map[string]ui.Source
		if strings.Contains(out.Answer, "<Cite") && out.ConversationID != "" {
			if in, err := e.Sources(out.ConversationID); err == nil {
				src = uiSources(in)
			}
		}
		out.Answer = ui.Readable(out.Answer, src)
		if *asJSON {
			return printJSON(out)
		}
		fmt.Println(out.Answer)
		return nil
	})
}

// jsonFlag takes --json before or after the ID ("show ID --json"): the
// flag package stops at the first argument that is no flag.
func jsonFlag(name string, args []string) (*flag.FlagSet, *bool) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	j := fs.Bool("json", false, "print JSON")
	var flags, rest []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			rest = append(rest, a)
		}
	}
	fs.Parse(append(flags, rest...))
	return fs, j
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func list(args []string) {
	_, asJSON := jsonFlag("list", args)
	convs, err := cliList(cachePath(), time.Now(), func(use func(lister) error) error {
		return inEngine(func(e *engine.Engine) error { return use(e) })
	})
	if err != nil {
		fail(err)
	}
	if *asJSON {
		if err := printJSON(convs); err != nil {
			fail(err)
		}
		return
	}
	for _, c := range convs {
		fmt.Printf("%s  %s  %s\n", c.ID, c.Updated.Local().Format("2006-01-02 15:04"), c.Title)
	}
}

func show(args []string) {
	raw := false
	var rest []string
	for _, a := range args {
		if a == "--raw" {
			raw = true
		} else {
			rest = append(rest, a)
		}
	}
	fs, asJSON := jsonFlag("show", rest)
	if fs.NArg() != 1 {
		fail(errors.New("which conversation? gpttui show ID (gpttui list shows the IDs)"))
	}
	needID("conversation", fs.Arg(0))
	withEngine(func(e *engine.Engine) error {
		if raw { // ChatGPT's own JSON, to study shapes not known yet
			body, err := e.RawConversation(fs.Arg(0))
			if err != nil {
				return err
			}
			fmt.Println(body)
			return nil
		}
		t, err := e.Thread(fs.Arg(0))
		if err != nil {
			return err
		}
		src := uiSources(t.Sources)
		for i := range t.Messages {
			if t.Messages[i].Role == "assistant" {
				t.Messages[i].Text = ui.Readable(t.Messages[i].Text, src)
			}
		}
		if *asJSON {
			return printJSON(t)
		}
		fmt.Println(t.Title)
		for _, m := range t.Messages {
			who := "You"
			if m.Role == "assistant" {
				who = "ChatGPT"
			}
			fmt.Printf("\n%s (%s)\n%s\n", who, m.Created.Local().Format(time.DateTime), m.Text)
		}
		return nil
	})
}

func models(args []string) {
	_, asJSON := jsonFlag("models", args)
	withEngine(func(e *engine.Engine) error {
		ms, err := e.Models()
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(ms)
		}
		for _, m := range ms {
			fmt.Printf("%-24s %s\n", m.Slug, m.Title)
		}
		return nil
	})
}

func share(args []string) {
	fs, asJSON := jsonFlag("share", args)
	if fs.NArg() != 1 {
		fail(errors.New("which conversation? gpttui share ID (gpttui list shows the IDs)"))
	}
	needID("conversation", fs.Arg(0))
	withEngine(func(e *engine.Engine) error {
		link, id, err := e.Share(fs.Arg(0))
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]string{"url": link, "share_id": id})
		}
		fmt.Println(link)
		fmt.Println("share id:", id)
		return nil
	})
}

func unshare(args []string) {
	if len(args) != 1 {
		fail(errors.New("which link? gpttui unshare SHARE_ID (gpttui share prints it)"))
	}
	needID("share", args[0])
	withEngine(func(e *engine.Engine) error {
		if err := e.Unshare(args[0]); err != nil {
			return err
		}
		fmt.Println("link removed")
		return nil
	})
}

// needID stops at an id that cannot be one, before the browser starts.
func needID(what, id string) {
	if err := engine.CheckID(what, id); err != nil {
		fail(err)
	}
}

// printProgress goes to stderr, so it never mixes with an answer on stdout.
func printProgress(s string) { fmt.Fprintln(os.Stderr, "gpttui: "+s) }

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gpttui:", err)
	os.Exit(1)
}
