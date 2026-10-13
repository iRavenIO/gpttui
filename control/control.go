// Package control is how other programs (susu, a script) ask the open
// gpttui window about reading aloud: is it playing, pause it, play it
// again. One request and one answer per connection, as JSON lines, on a
// unix socket only the user can reach.
package control

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The commands.
const (
	Status = "status"
	Pause  = "pause"
	Play   = "play"
)

// The states of reading aloud.
const (
	Idle      = "idle"
	Preparing = "preparing" // getting the voice from ChatGPT
	Playing   = "playing"
	Paused    = "paused"
)

// Who paused it.
const (
	ByYou  = "you"  // a key or a click in the window
	ByTool = "tool" // a control request
)

// Request is what a client sends.
type Request struct {
	Cmd string `json:"cmd"`
}

// Reply is the window's answer. Changed says whether the request paused or
// played something; By is set while paused.
type Reply struct {
	State  string `json:"state"`
	By     string `json:"by,omitempty"`
	Player string `json:"player,omitempty"` // "chatgpt" or "susu"
	// Position and Length are seconds into the audio and its length (0
	// unknown), while ChatGPT's voice plays or is paused.
	Position float64 `json:"position,omitempty"`
	Length   float64 `json:"length,omitempty"`
	Changed  bool    `json:"changed"`
	Window   bool    `json:"window"`
	Error    string  `json:"error,omitempty"`
}

// ErrNoWindow is Ask's answer when no gpttui window is open.
var ErrNoWindow = errors.New("no gpttui window is open")

const timeout = 5 * time.Second

// Path is the socket's place under the data directory, in a folder only
// the user can enter.
func Path(dataDir string) string { return filepath.Join(dataDir, "run", "control.sock") }

// Listen serves requests on path with handle until close is called. Only
// one window runs at a time, so a socket left at path is stale and taken
// over.
func Listen(path string, handle func(cmd string) Reply) (close func(), err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c, handle)
		}
	}()
	return func() {
		l.Close()
		os.Remove(path)
	}, nil
}

func serve(c net.Conn, handle func(cmd string) Reply) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	var req Request
	var reply Reply
	line, err := bufio.NewReader(c).ReadBytes('\n')
	switch {
	case err != nil:
		return
	case json.Unmarshal(line, &req) != nil:
		reply = Reply{Error: "not a request"}
	case req.Cmd != Status && req.Cmd != Pause && req.Cmd != Play:
		reply = Reply{Error: "unknown command " + req.Cmd + "; use status, pause or play"}
	default:
		reply = handle(req.Cmd)
	}
	reply.Window = true
	b, _ := json.Marshal(reply)
	c.Write(append(b, '\n'))
}

// Ask sends cmd to the window listening on path.
func Ask(path, cmd string) (Reply, error) {
	c, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return Reply{}, ErrNoWindow
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	b, _ := json.Marshal(Request{Cmd: cmd})
	if _, err := c.Write(append(b, '\n')); err != nil {
		return Reply{}, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return Reply{}, errors.New("the window did not answer")
	}
	var r Reply
	if err := json.Unmarshal(line, &r); err != nil {
		return Reply{}, err
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}
