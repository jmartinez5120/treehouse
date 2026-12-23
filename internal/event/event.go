// Package event defines the single record type every source turns into
// (design/HANDOFF.md section 4). Records travel as NDJSON over a Unix socket.
package event

import (
	"encoding/json"
	"github.com/jmartinez5120/treehouse/internal/env"
	"github.com/jmartinez5120/treehouse/internal/git"
	"os"
	"path/filepath"
	"time"
)

// Kinds of events.
const (
	Read  = "read"
	Think = "think"
	Edit  = "edit"
	Write = "write"
	Bash  = "bash"
	Hook  = "hook"
	Wait  = "wait"
	Error = "error"
	Git   = "git"
	GH    = "gh"
	CI    = "ci"
	// Session lifecycle (start / stop / end); carried in State.
	Session = "session"
	Prompt  = "prompt"
	// Job is a background job an agent started and is waiting on: a Bash
	// command or subagent run in the background. State is "start" when it
	// starts, then its final status (completed, failed, killed); Task is its id.
	Job = "job"
)

// States.
const (
	StateHeld    = "held"
	StateRunning = "running"
	StateIdle    = "idle"
	StateStart   = "start"
	StateEnded   = "ended"
)

// Event is the one record type.
type Event struct {
	TS       time.Time `json:"ts"`
	Worktree string    `json:"worktree,omitempty"` // branch name, filled in by the TUI if empty
	Provider string    `json:"provider,omitempty"`
	Session  string    `json:"session,omitempty"`
	Kind     string    `json:"kind"`
	Tool     string    `json:"tool,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Policy   string    `json:"policy,omitempty"`
	State    string    `json:"state,omitempty"`

	// Extra fields (not in the spec example, all optional).
	Cwd        string         `json:"cwd,omitempty"`
	Transcript string         `json:"transcript,omitempty"`
	Model      string         `json:"model,omitempty"`
	Added      int            `json:"added,omitempty"`
	Removed    int            `json:"removed,omitempty"`
	File       string         `json:"file,omitempty"`
	Reason     string         `json:"reason,omitempty"` // agent's stated reason (Bash description)
	Input      map[string]any `json:"input,omitempty"`  // raw tool input (optional)
	Await      bool           `json:"await,omitempty"`  // sender waits for a Decision line
	Pid        int            `json:"pid,omitempty"`
	Hook       string         `json:"hook,omitempty"` // PreToolUse, PostToolUse, ...
	Failed     bool           `json:"failed,omitempty"`
	Task       string         `json:"task,omitempty"` // a Job's task id
	// Creates is what a Bash command makes in git, read from the whole
	// command: Detail keeps only its first line.
	Creates []git.Created `json:"creates,omitempty"`
}

// Decision is the TUI's answer to an Await event.
type Decision struct {
	// allow | deny | ask | pass (pass: no opinion, normal permission flow)
	Decision     string         `json:"decision"`
	Reason       string         `json:"reason,omitempty"`
	UpdatedInput map[string]any `json:"updated_input,omitempty"`
}

// Dir is Treehouse's runtime directory (~/.th), overridable by TH_HOME.
func Dir() string {
	if d := env.Get("HOME"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".th")
}

// SocketPath is where the TUI listens.
func SocketPath() string {
	if p := env.Get("SOCK"); p != "" {
		return p
	}
	return filepath.Join(Dir(), "th.sock")
}

// Marshal encodes an event as one NDJSON line (with trailing newline).
func (e Event) Marshal() []byte {
	b, _ := json.Marshal(e)
	return append(b, '\n')
}
