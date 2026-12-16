// Package agent reads agent transcripts: Claude Code JSONL transcripts under
// ~/.claude/projects and Codex rollouts under ~/.codex/sessions. They supply
// token usage, cost, THINK lines and history from before Treehouse started.
package agent

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/hook"
)

// Usage deltas and context occupancy from one read.
type Usage struct {
	Model      string
	In, Out    int64 // In includes cache reads and writes
	CacheRead  int64
	CacheWrite int64
	Fresh      int64 // uncached input
	CtxTokens  int64 // tokens in the context at the last message
	CtxWindow  int64 // 0 = unknown (use pricing table)
	Absolute   bool  // values are totals, not deltas (Codex)
}

// Update is what a transcript read produced for one session.
type Update struct {
	Session  string
	Provider string
	Cwd      string
	Path     string
	Usage    Usage
	Events   []event.Event
	Started  time.Time
	LastSeen time.Time
}

type claudeLine struct {
	Type          string    `json:"type"`
	SessionID     string    `json:"sessionId"`
	Cwd           string    `json:"cwd"`
	Timestamp     time.Time `json:"timestamp"`
	IsAPIErrorMsg bool      `json:"isApiErrorMessage"`
	IsSidechain   bool      `json:"isSidechain"`
	Message       struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			Input       int64 `json:"input_tokens"`
			CacheCreate int64 `json:"cache_creation_input_tokens"`
			CacheRead   int64 `json:"cache_read_input_tokens"`
			Output      int64 `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

type usageSeen struct{ in, cc, cr, out int64 }

// claudeTail keeps the read position and per-message usage of one transcript.
type claudeTail struct {
	path     string
	offset   int64
	seen     map[string]usageSeen
	pending  map[string]int // tool_use id → index into the current batch
	toolsTil time.Time      // emit tool events only for lines before this time
	session  string
	cwd      string
	started  time.Time
}

var reCtxErr = regexp.MustCompile(`(?i)prompt is too long|context (window|length|limit)|exceed.*context`)

// read consumes new lines and returns an update (nil when nothing new).
func (t *claudeTail) read() *Update {
	f, err := os.Open(t.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < t.offset {
		t.offset = 0 // truncated or rotated
	}
	if st != nil && st.Size() == t.offset {
		return nil
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil
	}
	u := &Update{Provider: "claude-code", Path: t.path}
	r := bufio.NewReaderSize(f, 1<<20)
	var batch []event.Event
	t.pending = map[string]int{}
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			t.offset += int64(len(line))
			t.parse(line, u, &batch)
		}
		if err != nil {
			break // a partial last line is re-read next time
		}
	}
	u.Session, u.Cwd, u.Started = t.session, t.cwd, t.started
	u.Events = batch
	if len(batch) > 0 {
		u.LastSeen = batch[len(batch)-1].TS
	}
	return u
}

func (t *claudeTail) parse(raw []byte, u *Update, batch *[]event.Event) {
	var l claudeLine
	if json.Unmarshal(raw, &l) != nil {
		return
	}
	if l.SessionID != "" {
		t.session = l.SessionID
	}
	if l.Cwd != "" && t.cwd == "" {
		t.cwd = l.Cwd
	}
	if !l.Timestamp.IsZero() {
		if t.started.IsZero() {
			t.started = l.Timestamp
		}
		u.LastSeen = l.Timestamp
	}
	if l.IsSidechain {
		return // subagent traffic: count usage but not log lines
	}
	var blocks []block
	if len(l.Message.Content) > 0 && l.Message.Content[0] == '[' {
		_ = json.Unmarshal(l.Message.Content, &blocks)
	}
	mk := func(kind, detail string) event.Event {
		return event.Event{TS: l.Timestamp, Provider: "claude-code", Session: t.session, Cwd: t.cwd, Kind: kind, Detail: detail}
	}
	switch l.Type {
	case "assistant":
		if l.Message.Model != "" && l.Message.Model != "<synthetic>" {
			u.Usage.Model = l.Message.Model
		}
		if us := l.Message.Usage; us != nil && l.Message.ID != "" {
			prev := t.seen[l.Message.ID]
			cur := usageSeen{maxI(prev.in, us.Input), maxI(prev.cc, us.CacheCreate), maxI(prev.cr, us.CacheRead), maxI(prev.out, us.Output)}
			t.seen[l.Message.ID] = cur
			u.Usage.Fresh += cur.in - prev.in
			u.Usage.CacheWrite += cur.cc - prev.cc
			u.Usage.CacheRead += cur.cr - prev.cr
			u.Usage.In += (cur.in - prev.in) + (cur.cc - prev.cc) + (cur.cr - prev.cr)
			u.Usage.Out += cur.out - prev.out
			u.Usage.CtxTokens = cur.in + cur.cc + cur.cr
		}
		for _, b := range blocks {
			switch b.Type {
			case "thinking":
				if s := oneLine(b.Thinking); s != "" {
					*batch = append(*batch, mk(event.Think, s))
				}
			case "text":
				if l.IsAPIErrorMsg {
					ev := mk(event.Error, oneLine(b.Text))
					if reCtxErr.MatchString(b.Text) {
						ev.Detail = "context limit reached"
					}
					ev.Failed = true
					*batch = append(*batch, ev)
				} else if s := oneLine(b.Text); s != "" {
					*batch = append(*batch, mk(event.Think, s))
				}
			case "tool_use":
				if !l.Timestamp.Before(t.toolsTil) {
					continue // live hooks report these
				}
				ev := toolEvent(b.Name, b.Input, t.cwd)
				ev.TS, ev.Session, ev.Cwd, ev.Provider = l.Timestamp, t.session, t.cwd, "claude-code"
				t.pending[b.ID] = len(*batch)
				*batch = append(*batch, ev)
			}
		}
	case "user":
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			i, ok := t.pending[b.ToolUseID]
			if !ok {
				continue
			}
			ev := &(*batch)[i]
			if ev.Kind == event.Bash {
				if s := hook.OutcomeLine(resultText(b.Content)); s != "" {
					ev.Detail += " → " + s
				}
			}
			if b.IsError {
				ev.Failed = true
			}
		}
	}
}

func toolEvent(name string, in map[string]any, cwd string) event.Event {
	ev := event.Event{Tool: name, Detail: hook.ToolSummary(name, in, cwd)}
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch name {
	case "Read", "Grep", "Glob", "LS", "WebFetch", "WebSearch":
		ev.Kind = event.Read
	case "Edit":
		ev.Kind = event.Edit
		ev.Added, ev.Removed = delta(str("old_string"), str("new_string"))
	case "MultiEdit", "NotebookEdit":
		ev.Kind = event.Edit
	case "Write":
		ev.Kind = event.Write
		ev.Added = len(strings.Split(strings.TrimSuffix(str("content"), "\n"), "\n"))
	case "Bash":
		ev.Kind = event.Bash
	default:
		ev.Kind = event.Think
	}
	return ev
}

func delta(old, new string) (int, int) {
	ol := strings.Split(old, "\n")
	nl := strings.Split(new, "\n")
	c := map[string]int{}
	for _, l := range ol {
		c[l]++
	}
	a := 0
	for _, l := range nl {
		if c[l] > 0 {
			c[l]--
		} else {
			a++
		}
	}
	r := 0
	for _, n := range c {
		r += n
	}
	return a, r
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var bs []block
	if json.Unmarshal(raw, &bs) == nil {
		var sb strings.Builder
		for _, b := range bs {
			sb.WriteString(b.Text)
			sb.WriteByte('\n')
		}
		return sb.String()
	}
	return ""
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if len(s) > 160 {
		s = s[:159] + "…"
	}
	return s
}

func maxI(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// ClaudeProjectDir is where Claude Code keeps transcripts for a cwd.
func ClaudeProjectDir(cwd string) string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude", "projects", ClaudeProjectKey(cwd))
}

var reProjectKey = regexp.MustCompile(`[^A-Za-z0-9]`)

// ClaudeProjectKey is a cwd escaped the way Claude Code names its folder
// under ~/.claude/projects.
func ClaudeProjectKey(cwd string) string {
	return reProjectKey.ReplaceAllString(cwd, "-")
}

// LatestClaudeTranscript finds the newest transcript for a worktree modified
// within maxAge.
func LatestClaudeTranscript(cwd string, maxAge time.Duration) string {
	matches, _ := filepath.Glob(filepath.Join(ClaudeProjectDir(cwd), "*.jsonl"))
	type fm struct {
		p string
		t time.Time
	}
	var fs []fm
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && time.Since(st.ModTime()) < maxAge {
			fs = append(fs, fm{m, st.ModTime()})
		}
	}
	if len(fs) == 0 {
		return ""
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].t.After(fs[j].t) })
	return fs[0].p
}
