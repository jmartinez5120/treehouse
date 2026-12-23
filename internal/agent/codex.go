package agent

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/hook"
)

// codexTail follows one Codex rollout file (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl).
type codexTail struct {
	path    string
	offset  int64
	session string
	cwd     string
	model   string
	started time.Time
}

type codexLine struct {
	Timestamp time.Time       `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexPayload struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Cwd       string          `json:"cwd"`
	Model     string          `json:"model"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Input     string          `json:"input"`
	Text      string          `json:"text"`
	Message   string          `json:"message"`
	ExitCode  *int            `json:"exit_code"`
	Info      json.RawMessage `json:"info"`
	Timestamp time.Time       `json:"timestamp"`
}

// peekCodexMeta reads the session_meta line of a rollout.
func peekCodexMeta(path string) (id, cwd string, started time.Time, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256<<10)
	for i := 0; i < 5; i++ {
		line, err := r.ReadBytes('\n')
		var l codexLine
		if json.Unmarshal(line, &l) == nil && l.Type == "session_meta" {
			var p codexPayload
			_ = json.Unmarshal(l.Payload, &p)
			return p.ID, p.Cwd, l.Timestamp, p.Cwd != ""
		}
		if err != nil {
			return
		}
	}
	return
}

func (t *codexTail) read(toolsTil time.Time) *Update {
	f, err := os.Open(t.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		if st.Size() < t.offset {
			t.offset = 0
		}
		if st.Size() == t.offset {
			return nil
		}
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil
	}
	u := &Update{Provider: "codex", Path: t.path, Usage: Usage{Absolute: true}}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			t.offset += int64(len(line))
			t.parse(line, u)
		}
		if err != nil {
			break
		}
	}
	u.Session, u.Cwd, u.Started = t.session, t.cwd, t.started
	u.Usage.Model = t.model
	return u
}

func (t *codexTail) parse(raw []byte, u *Update) {
	var l codexLine
	if json.Unmarshal(raw, &l) != nil {
		return
	}
	var p codexPayload
	_ = json.Unmarshal(l.Payload, &p)
	if !l.Timestamp.IsZero() {
		u.LastSeen = l.Timestamp
	}
	mk := func(kind, detail string) event.Event {
		return event.Event{TS: l.Timestamp, Provider: "codex", Session: t.session, Cwd: t.cwd, Kind: kind, Detail: detail}
	}
	switch l.Type {
	case "session_meta":
		t.session, t.cwd = p.ID, p.Cwd
		if t.started.IsZero() {
			t.started = l.Timestamp
		}
	case "turn_context":
		if p.Model != "" {
			t.model = p.Model
		}
		if p.Cwd != "" {
			t.cwd = p.Cwd
		}
	case "response_item":
		switch p.Type {
		case "function_call", "local_shell_call":
			var a struct {
				Command any    `json:"command"`
				Cmd     string `json:"cmd"`
				Workdir string `json:"workdir"`
			}
			_ = json.Unmarshal([]byte(p.Arguments), &a)
			cmd := a.Cmd
			switch c := a.Command.(type) {
			case string:
				cmd = c
			case []any:
				var parts []string
				for _, x := range c {
					s, _ := x.(string)
					parts = append(parts, s)
				}
				if len(parts) >= 3 && (parts[0] == "bash" || parts[0] == "sh" || parts[0] == "zsh") && strings.HasPrefix(parts[1], "-") {
					cmd = parts[len(parts)-1]
				} else {
					cmd = strings.Join(parts, " ")
				}
			}
			if cmd == "" {
				cmd = p.Name
			}
			ev := mk(event.Bash, firstLine(cmd))
			ev.Tool = "Bash"
			dir := t.cwd
			if filepath.IsAbs(a.Workdir) {
				dir = a.Workdir
			} else if a.Workdir != "" {
				dir = filepath.Join(dir, a.Workdir)
			}
			ev.Creates = git.ParseCreates(cmd, dir)
			u.Events = append(u.Events, ev)
		case "custom_tool_call":
			if p.Name == "apply_patch" {
				u.Events = append(u.Events, patchEvents(p.Input, mk)...)
			}
		}
	case "event_msg":
		switch p.Type {
		case "agent_reasoning":
			if s := oneLine(p.Text); s != "" {
				u.Events = append(u.Events, mk(event.Think, s))
			}
		case "agent_message":
			if s := oneLine(p.Message); s != "" {
				u.Events = append(u.Events, mk(event.Think, s))
			}
		case "user_message":
			ev := mk(event.Prompt, oneLine(p.Message))
			ev.State = event.StateRunning
			u.Events = append(u.Events, ev)
		case "task_complete":
			ev := mk(event.Session, "turn finished · waiting for you")
			ev.State = event.StateIdle
			u.Events = append(u.Events, ev)
		case "exec_command_end":
			if p.ExitCode != nil && *p.ExitCode != 0 {
				for i := len(u.Events) - 1; i >= 0; i-- {
					if u.Events[i].Kind == event.Bash {
						u.Events[i].Failed = true
						u.Events[i].Detail += " → exit " + itoa(*p.ExitCode)
						break
					}
				}
			}
		case "error", "stream_error":
			ev := mk(event.Error, oneLine(p.Message))
			ev.Failed = true
			if reCtxErr.MatchString(p.Message) {
				ev.Detail = "context limit reached"
			}
			u.Events = append(u.Events, ev)
		case "token_count":
			var info struct {
				Total struct {
					Input  int64 `json:"input_tokens"`
					Cached int64 `json:"cached_input_tokens"`
					Output int64 `json:"output_tokens"`
				} `json:"total_token_usage"`
				Last struct {
					Input int64 `json:"input_tokens"`
					Total int64 `json:"total_tokens"`
				} `json:"last_token_usage"`
				Window int64 `json:"model_context_window"`
			}
			if json.Unmarshal(p.Info, &info) == nil && (info.Total.Input > 0 || info.Total.Output > 0) {
				u.Usage.In = info.Total.Input
				u.Usage.CacheRead = info.Total.Cached
				u.Usage.Fresh = info.Total.Input - info.Total.Cached
				u.Usage.Out = info.Total.Output
				u.Usage.CtxTokens = info.Last.Total
				u.Usage.CtxWindow = info.Window
			}
		}
	}
}

// patchEvents turns an apply_patch body into EDIT/WRITE events with +/− counts.
func patchEvents(patch string, mk func(string, string) event.Event) []event.Event {
	var out []event.Event
	var cur *event.Event
	for _, l := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(l, "*** Update File: "):
			out = append(out, mk(event.Edit, strings.TrimPrefix(l, "*** Update File: ")))
			cur = &out[len(out)-1]
		case strings.HasPrefix(l, "*** Add File: "):
			out = append(out, mk(event.Write, strings.TrimPrefix(l, "*** Add File: ")))
			cur = &out[len(out)-1]
		case strings.HasPrefix(l, "*** Delete File: "):
			out = append(out, mk(event.Edit, strings.TrimPrefix(l, "*** Delete File: ")+" (deleted)"))
			cur = nil
		case cur == nil, strings.HasPrefix(l, "***"):
		case strings.HasPrefix(l, "+"):
			cur.Added++
		case strings.HasPrefix(l, "-"):
			cur.Removed++
		}
	}
	for i := range out {
		out[i].File = out[i].Detail
		out[i].Tool = "Edit"
	}
	return out
}

func firstLine(s string) string { return oneLine(s) }

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// codexRollouts lists rollout files modified within maxAge.
func codexRollouts(maxAge time.Duration) []string {
	h, _ := os.UserHomeDir()
	base := filepath.Join(h, ".codex", "sessions")
	var res []string
	for d := 0; d <= int(maxAge.Hours()/24)+1; d++ {
		day := time.Now().AddDate(0, 0, -d)
		dir := filepath.Join(base, day.Format("2006"), day.Format("01"), day.Format("02"))
		m, _ := filepath.Glob(filepath.Join(dir, "rollout-*.jsonl"))
		for _, p := range m {
			if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) < maxAge {
				res = append(res, p)
			}
		}
	}
	return res
}

var _ = hook.ToolSummary
