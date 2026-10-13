package main

import (
	"errors"
	"fmt"

	"gitlab.com/koushamad/gpttui/control"
	"gitlab.com/koushamad/gpttui/engine"
)

const playerUsage = `gpttui player: reading aloud in the open window, for other programs

  gpttui player status [--json]  idle, preparing, playing or paused (and by whom)
  gpttui player pause [--json]   pause what is playing; says whether it did
  gpttui player play [--json]    play again what "player pause" paused; a pause
                                 made in the window is left for the window

With no window open the state is idle.
`

// player asks the open window about reading aloud; it never starts the
// browser.
func player(args []string) {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(playerUsage)
		return
	}
	cmd := args[0]
	if cmd != control.Status && cmd != control.Pause && cmd != control.Play {
		fail(fmt.Errorf("unknown player command %q; use status, pause or play", cmd))
	}
	fs, asJSON := jsonFlag("player "+cmd, args[1:])
	if fs.NArg() != 0 {
		fail(errors.New(cmd + " takes no arguments"))
	}
	r, err := control.Ask(control.Path(engine.DataDir()), cmd)
	if errors.Is(err, control.ErrNoWindow) {
		r, err = control.Reply{State: control.Idle}, nil
	}
	if err != nil {
		fail(err)
	}
	if *asJSON {
		if err := printJSON(r); err != nil {
			fail(err)
		}
		return
	}
	fmt.Println(playerLine(cmd, r))
}

func playerLine(cmd string, r control.Reply) string {
	state := r.State
	switch r.State {
	case control.Idle:
		state = "nothing is being read aloud"
	case control.Preparing:
		state = "getting the voice"
	case control.Paused:
		state = "paused by " + r.By
		if r.By == control.ByTool {
			state = "paused by a tool"
		}
	}
	if !r.Window {
		state += " (no gpttui window is open)"
	}
	switch {
	case cmd == control.Pause && r.Changed:
		return "paused"
	case cmd == control.Play && r.Changed:
		return "playing again"
	case cmd != control.Status:
		return "nothing changed: " + state
	}
	return state
}
