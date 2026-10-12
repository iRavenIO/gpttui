package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
)

// ---------- shared by "projects" and "library" ----------

// cliError is a mistake in how a command was typed. It exits with 2, any
// other error with 1.
type cliError struct{ msg, synopsis string }

func (e *cliError) Error() string {
	if e.synopsis == "" {
		return e.msg
	}
	return e.msg + "\nusage: " + e.synopsis
}

func usageErr(synopsis, format string, a ...any) error {
	return &cliError{msg: fmt.Sprintf(format, a...), synopsis: synopsis}
}

// exitFor ends the program the way the error asks: 2 for a usage mistake,
// 1 for the rest.
func exitFor(err error) {
	var ce *cliError
	if errors.As(err, &ce) {
		fmt.Fprintln(os.Stderr, "gpttui:", err)
		os.Exit(2)
	}
	fail(err)
}

// flagSpec maps an option name (without the dashes) to whether it takes a
// value; the ones that do not are switches.
type flagSpec map[string]bool

// parsedArgs is a command line split into options and plain arguments.
type parsedArgs struct {
	val map[string]string
	set map[string]bool
	pos []string
}

func (p parsedArgs) has(name string) bool   { return p.set[name] }
func (p parsedArgs) str(name string) string { return p.val[name] }

// parseArgs lets options stand anywhere ("show ID --json"). "--" ends the
// options, so a text can start with a dash. An option that is not in spec
// is a mistake, never ignored.
func parseArgs(synopsis string, args []string, spec flagSpec) (parsedArgs, error) {
	p := parsedArgs{val: map[string]string{}, set: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.pos = append(p.pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			p.pos = append(p.pos, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		takes, known := spec[name]
		if !strings.HasPrefix(a, "--") || !known {
			return p, usageErr(synopsis, "unknown option %s", a)
		}
		if !takes {
			if hasValue {
				return p, usageErr(synopsis, "--%s takes no value", name)
			}
			p.set[name] = true
			continue
		}
		if !hasValue {
			if i+1 >= len(args) {
				return p, usageErr(synopsis, "--%s needs a value", name)
			}
			i++
			value = args[i]
		}
		p.set[name] = true
		p.val[name] = value
	}
	return p, nil
}

// listLimit reads --limit / --all: the default cap is 100 items, --all
// removes it (paging still stops at maxPages).
func listLimit(synopsis string, p parsedArgs) (limit int, all bool, err error) {
	limit = 100
	if p.has("limit") {
		n, convErr := strconv.Atoi(p.str("limit"))
		if convErr != nil || n < 1 {
			return 0, false, usageErr(synopsis, "--limit takes a number above 0")
		}
		limit = n
	}
	if p.has("all") && p.has("limit") {
		return 0, false, usageErr(synopsis, "--all and --limit cannot be used together")
	}
	return limit, p.has("all"), nil
}

// maxPages is the most pages one listing asks for, even with --all.
const maxPages = 50

// collect follows the cursor through fetch until the end, the limit (unless
// all) or maxPages. A cursor that comes back unchanged also ends it, so a
// misbehaving answer cannot loop.
func collect[T any](fetch func(cursor string) ([]T, string, error), limit int, all bool) ([]T, error) {
	var out []T
	cursor := ""
	for page := 0; page < maxPages; page++ {
		items, next, err := fetch(cursor)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
		if next == "" || next == cursor || len(items) == 0 || (!all && len(out) >= limit) {
			break
		}
		cursor = next
	}
	if !all && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func formatDate(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

// readText gives the text of an option that can be typed in or read from a
// file (inline when no file was given).
func readText(inline *string, file string, read func(string) ([]byte, error)) (*string, error) {
	if file == "" {
		return inline, nil
	}
	b, err := read(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %v", file, err)
	}
	s := string(b)
	return &s, nil
}

var projectFileIDRE = regexp.MustCompile(`^file[-_][A-Za-z0-9]+$`)

// ---------- projects ----------

const projectsUsage = `gpttui projects: your ChatGPT projects

  gpttui projects [list] [--limit N | --all] [--json]
  gpttui projects show ID [--json]
  gpttui projects new NAME [--instructions TEXT] [--memory shared|project] [--json]
  gpttui projects edit ID [--name NAME] [--instructions TEXT | --instructions-file PATH] [--memory shared|project] [--json]
  gpttui projects delete ID --yes       deletes the project and all its chats, for good
  gpttui projects chats ID [--limit N | --all] [--json]
  gpttui projects source add ID PATH...
  gpttui projects source text ID TITLE (TEXT | --file PATH)
  gpttui projects source rm ID FILE_ID
  gpttui projects chat ID TEXT [--model SLUG] [--json]   same as: ask --project ID TEXT
`

// projectsCmd is a parsed "gpttui projects ..." line.
type projectsCmd struct {
	Action       string // list, show, new, edit, delete, chats, source-add, source-text, source-rm, chat
	ID           string
	Name         string
	Instructions *string
	InstrFile    string
	ProjectOnly  *bool // nil leaves the memory as it is
	Paths        []string
	Title        string
	Text         string
	TextFile     string
	FileID       string
	Model        string
	JSON         bool
	Limit        int
	All          bool
	Help         bool
}

func checkProjectID(synopsis, id string) error {
	if err := engine.CheckProjectID(id); err != nil {
		return usageErr(synopsis, "%v", err)
	}
	return nil
}

func memoryFlag(synopsis string, p parsedArgs) (*bool, error) {
	if !p.has("memory") {
		return nil, nil
	}
	var only bool
	switch p.str("memory") {
	case "shared":
	case "project":
		only = true
	default:
		return nil, usageErr(synopsis, "--memory is shared or project")
	}
	return &only, nil
}

// parseProjects turns the arguments after "projects" into a command; it
// touches no file and no network.
func parseProjects(args []string) (projectsCmd, error) {
	if len(args) == 0 {
		args = []string{"list"}
	}
	if strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" {
		args = append([]string{"list"}, args...) // options alone mean list
	}
	sub, rest := args[0], args[1:]
	if sub == "help" || sub == "-h" || sub == "--help" {
		return projectsCmd{Help: true}, nil
	}
	c := projectsCmd{Action: sub}
	var syn string
	var spec flagSpec
	switch sub {
	case "list":
		syn, spec = "gpttui projects [list] [--limit N | --all] [--json]", flagSpec{"json": false, "limit": true, "all": false}
	case "show":
		syn, spec = "gpttui projects show ID [--json]", flagSpec{"json": false}
	case "new":
		syn, spec = "gpttui projects new NAME [--instructions TEXT] [--memory shared|project] [--json]", flagSpec{"json": false, "instructions": true, "memory": true}
	case "edit":
		syn, spec = "gpttui projects edit ID [--name NAME] [--instructions TEXT | --instructions-file PATH] [--memory shared|project] [--json]",
			flagSpec{"json": false, "name": true, "instructions": true, "instructions-file": true, "memory": true}
	case "delete":
		syn, spec = "gpttui projects delete ID --yes (deletes the project and all its chats, for good)", flagSpec{"yes": false}
	case "chats":
		syn, spec = "gpttui projects chats ID [--limit N | --all] [--json]", flagSpec{"json": false, "limit": true, "all": false}
	case "source":
		return parseProjectSource(rest)
	case "chat":
		syn, spec = "gpttui projects chat ID TEXT [--model SLUG] [--json]", flagSpec{"json": false, "model": true}
	default:
		return c, usageErr("", "unknown projects command %q\n\n%s", sub, projectsUsage)
	}
	p, err := parseArgs(syn, rest, spec)
	if err != nil {
		return c, err
	}
	c.JSON = p.has("json")
	switch sub {
	case "list":
		if len(p.pos) != 0 {
			return c, usageErr(syn, "list takes no arguments")
		}
		c.Limit, c.All, err = listLimit(syn, p)
		return c, err
	case "new":
		c.Name = strings.TrimSpace(strings.Join(p.pos, " "))
		if c.Name == "" {
			return c, usageErr(syn, "a project needs a name")
		}
		if p.has("instructions") {
			s := p.str("instructions")
			c.Instructions = &s
		}
		c.ProjectOnly, err = memoryFlag(syn, p)
		return c, err
	}
	if len(p.pos) == 0 {
		return c, usageErr(syn, "which project? give its id (gpttui projects list shows them)")
	}
	c.ID = p.pos[0]
	if err := checkProjectID(syn, c.ID); err != nil {
		return c, err
	}
	extra := p.pos[1:]
	if sub != "chat" && len(extra) != 0 {
		return c, usageErr(syn, "too many arguments")
	}
	switch sub {
	case "delete":
		if !p.has("yes") {
			return c, usageErr(syn, "this deletes project %s with all its chats, for good: add --yes to confirm", c.ID)
		}
	case "chats":
		c.Limit, c.All, err = listLimit(syn, p)
		return c, err
	case "edit":
		if p.has("name") {
			c.Name = strings.TrimSpace(p.str("name"))
			if c.Name == "" {
				return c, usageErr(syn, "--name cannot be empty")
			}
		}
		if p.has("instructions") && p.has("instructions-file") {
			return c, usageErr(syn, "use --instructions or --instructions-file, not both")
		}
		if p.has("instructions") {
			s := p.str("instructions")
			c.Instructions = &s
		}
		c.InstrFile = p.str("instructions-file")
		if c.ProjectOnly, err = memoryFlag(syn, p); err != nil {
			return c, err
		}
		if c.Name == "" && c.Instructions == nil && c.InstrFile == "" && c.ProjectOnly == nil {
			return c, usageErr(syn, "nothing to change: give --name, --instructions, --instructions-file or --memory")
		}
	case "chat":
		c.Text = strings.TrimSpace(strings.Join(extra, " "))
		if c.Text == "" {
			return c, usageErr(syn, "nothing to ask")
		}
		c.Model = p.str("model")
	}
	return c, nil
}

func parseProjectSource(args []string) (projectsCmd, error) {
	const group = "gpttui projects source add|text|rm ..."
	if len(args) == 0 {
		return projectsCmd{}, usageErr(group, "source needs add, text or rm")
	}
	sub, rest := args[0], args[1:]
	c := projectsCmd{Action: "source-" + sub}
	var syn string
	var spec flagSpec
	switch sub {
	case "add":
		syn, spec = "gpttui projects source add ID PATH...", flagSpec{}
	case "text":
		syn, spec = "gpttui projects source text ID TITLE (TEXT | --file PATH)", flagSpec{"file": true}
	case "rm":
		syn, spec = "gpttui projects source rm ID FILE_ID", flagSpec{}
	default:
		return c, usageErr(group, "unknown source command %q", sub)
	}
	p, err := parseArgs(syn, rest, spec)
	if err != nil {
		return c, err
	}
	if len(p.pos) == 0 {
		return c, usageErr(syn, "which project? give its id")
	}
	c.ID = p.pos[0]
	if err := checkProjectID(syn, c.ID); err != nil {
		return c, err
	}
	extra := p.pos[1:]
	switch sub {
	case "add":
		if len(extra) == 0 {
			return c, usageErr(syn, "which files?")
		}
		c.Paths = extra
	case "text":
		c.TextFile = p.str("file")
		switch {
		case len(extra) == 0:
			return c, usageErr(syn, "a source needs a title")
		case p.has("file") && len(extra) != 1:
			return c, usageErr(syn, "give the text or --file, not both")
		case !p.has("file") && len(extra) != 2:
			return c, usageErr(syn, "give the title and the text (or --file PATH)")
		}
		c.Title = extra[0]
		if !p.has("file") {
			c.Text = extra[1]
		}
	case "rm":
		if len(extra) != 1 {
			return c, usageErr(syn, "which source file? FILE_ID is the id gpttui projects show lists")
		}
		c.FileID = extra[0]
		if !projectFileIDRE.MatchString(c.FileID) {
			return c, usageErr(syn, "%q is not a ChatGPT file id", c.FileID)
		}
	}
	return c, nil
}

func formatProjectLine(p engine.Project) string {
	return p.ID + "\t" + formatDate(p.Updated) + "\t" + p.Name
}

func formatConversationLine(c engine.Conversation) string {
	return c.ID + "\t" + formatDate(c.Updated) + "\t" + c.Title
}

// formatProjectDetail is the text form of "projects show": a few
// "key: value" lines, then the instructions, then one line per source
// (id, size, name, tab separated).
func formatProjectDetail(d engine.ProjectDetail) string {
	var b strings.Builder
	memory := "shared"
	if d.ProjectOnlyMemory {
		memory = "project"
	}
	fmt.Fprintf(&b, "id: %s\nname: %s\nmemory: %s\nupdated: %s\n", d.ID, d.Name, memory, formatDate(d.Updated))
	fmt.Fprintf(&b, "\ninstructions:\n%s\n\nsources:\n", d.Instructions)
	for _, s := range d.Sources {
		fmt.Fprintf(&b, "%s\t%d\t%s\n", s.ID, s.Size, s.Name)
	}
	return b.String()
}

// projects is "gpttui projects ...".
func projects(args []string) {
	c, err := parseProjects(args)
	if err != nil {
		exitFor(err)
	}
	if c.Help {
		fmt.Print(projectsUsage)
		return
	}
	if c.Action == "chat" {
		// The same path as ask --project, so there is one way to do it.
		a := []string{"--project", c.ID}
		if c.JSON {
			a = append(a, "--json")
		}
		if c.Model != "" {
			a = append(a, "--model", c.Model)
		}
		ask(append(a, "--", c.Text))
		return
	}
	var instr *string
	if c.Action == "edit" {
		if instr, err = readText(c.Instructions, c.InstrFile, os.ReadFile); err != nil {
			fail(err)
		}
	}
	srcText := c.Text
	if c.Action == "source-text" {
		s, err := readText(&c.Text, c.TextFile, os.ReadFile)
		if err != nil {
			fail(err)
		}
		srcText = *s
	}
	withEngine(func(e *engine.Engine) error { return runProjects(e, c, instr, srcText) })
}

func runProjects(e *engine.Engine, c projectsCmd, instr *string, srcText string) error {
	switch c.Action {
	case "list":
		ps, err := e.Projects()
		if err != nil {
			return err
		}
		if !c.All && len(ps) > c.Limit {
			ps = ps[:c.Limit]
		}
		if c.JSON {
			if ps == nil {
				ps = []engine.Project{}
			}
			return printJSON(ps)
		}
		for _, p := range ps {
			fmt.Println(formatProjectLine(p))
		}
	case "show":
		d, err := e.Project(c.ID)
		if err != nil {
			return err
		}
		if c.JSON {
			return printJSON(d)
		}
		fmt.Print(formatProjectDetail(d))
	case "new":
		in := ""
		if c.Instructions != nil {
			in = *c.Instructions
		}
		p, err := e.CreateProject(c.Name, in, c.ProjectOnly != nil && *c.ProjectOnly)
		if err != nil {
			return err
		}
		if c.JSON {
			return printJSON(p)
		}
		fmt.Println(p.ID)
	case "edit":
		u := engine.ProjectUpdate{Instructions: instr, ProjectOnlyMemory: c.ProjectOnly}
		if c.Name != "" {
			u.Name = &c.Name
		}
		p, err := e.UpdateProject(c.ID, u)
		if err != nil {
			return err
		}
		if c.JSON {
			return printJSON(p)
		}
		fmt.Println(p.ID)
	case "delete":
		if err := e.DeleteProject(c.ID); err != nil {
			return err
		}
		fmt.Printf("deleted project %s and all its chats\n", c.ID)
	case "chats":
		cs, err := collect(func(cur string) ([]engine.Conversation, string, error) { return e.ProjectChats(c.ID, cur) }, c.Limit, c.All)
		if err != nil {
			return err
		}
		if c.JSON {
			if cs == nil {
				cs = []engine.Conversation{}
			}
			return printJSON(cs)
		}
		for _, x := range cs {
			fmt.Println(formatConversationLine(x))
		}
	case "source-add":
		for _, path := range c.Paths {
			if err := e.AddProjectFile(c.ID, path); err != nil {
				return err
			}
			fmt.Println("added", path)
		}
	case "source-text":
		if err := e.AddProjectText(c.ID, c.Title, srcText); err != nil {
			return err
		}
		fmt.Println("added", c.Title)
	case "source-rm":
		if err := e.RemoveProjectSource(c.ID, c.FileID); err != nil {
			return err
		}
		fmt.Println("removed", c.FileID)
	}
	return nil
}
