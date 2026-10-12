package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gitlab.com/koushamad/gpttui/engine"
)

// gpttui projects ... : the projects of the account (a first set of
// subcommands; see usage).
func projects(args []string) {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		fs, asJSON := jsonFlag("projects list", rest)
		_ = fs
		withEngine(func(e *engine.Engine) error {
			ps, err := e.Projects()
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(ps)
			}
			for _, p := range ps {
				fmt.Printf("%s  %s  %s\n", p.ID, p.Updated.Local().Format("2006-01-02 15:04"), p.Name)
			}
			return nil
		})
	case "show":
		fs, asJSON := jsonFlag("projects show", rest)
		if fs.NArg() != 1 {
			fail(errors.New("which project? gpttui projects show ID"))
		}
		withEngine(func(e *engine.Engine) error {
			d, err := e.Project(fs.Arg(0))
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(d)
			}
			fmt.Printf("%s\n%s\n\nInstructions:\n%s\n\nSources:\n", d.Name, d.ID, d.Instructions)
			for _, s := range d.Sources {
				fmt.Printf("  %s  %s\n", s.ID, s.Name)
			}
			return nil
		})
	case "new":
		if len(rest) == 0 {
			fail(errors.New("a project needs a name: gpttui projects new NAME"))
		}
		withEngine(func(e *engine.Engine) error {
			p, err := e.CreateProject(strings.Join(rest, " "), "", false)
			if err != nil {
				return err
			}
			fmt.Println(p.ID)
			return nil
		})
	case "delete":
		yes := false
		var id string
		for _, a := range rest {
			if a == "--yes" {
				yes = true
			} else {
				id = a
			}
		}
		if id == "" || !yes {
			fail(errors.New("gpttui projects delete ID --yes (deletes the project with all its chats, for good)"))
		}
		withEngine(func(e *engine.Engine) error { return e.DeleteProject(id) })
	case "edit":
		// gpttui projects edit ID [--name N] [--instructions T] [--memory shared|project]
		if len(rest) == 0 {
			fail(errors.New("gpttui projects edit ID [--name NAME] [--instructions TEXT] [--memory shared|project]"))
		}
		id := rest[0]
		var u engine.ProjectUpdate
		for i := 1; i+1 < len(rest); i += 2 {
			v := rest[i+1]
			switch rest[i] {
			case "--name":
				u.Name = &v
			case "--instructions":
				u.Instructions = &v
			case "--memory":
				only := v == "project"
				u.ProjectOnlyMemory = &only
			default:
				fail(fmt.Errorf("unknown option %s", rest[i]))
			}
		}
		withEngine(func(e *engine.Engine) error {
			p, err := e.UpdateProject(id, u)
			if err != nil {
				return err
			}
			fmt.Println(p.Name)
			return nil
		})
	case "text":
		if len(rest) != 3 {
			fail(errors.New("gpttui projects text ID TITLE TEXT"))
		}
		withEngine(func(e *engine.Engine) error { return e.AddProjectText(rest[0], rest[1], rest[2]) })
	case "rmsource":
		if len(rest) != 2 {
			fail(errors.New("gpttui projects rmsource ID FILE_ID"))
		}
		withEngine(func(e *engine.Engine) error { return e.RemoveProjectSource(rest[0], rest[1]) })
	case "chats":
		if len(rest) != 1 {
			fail(errors.New("gpttui projects chats ID"))
		}
		withEngine(func(e *engine.Engine) error {
			cs, _, err := e.ProjectChats(rest[0], "")
			if err != nil {
				return err
			}
			for _, c := range cs {
				fmt.Printf("%s  %s\n", c.ID, c.Title)
			}
			return nil
		})
	default:
		fmt.Fprintln(os.Stderr, "gpttui: unknown projects command", sub)
		os.Exit(2)
	}
}
