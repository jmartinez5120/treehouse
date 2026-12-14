// Package hook is the client side of the event socket: the `deckhand hook`
// command Claude Code runs for its hooks, the Codex notify command, and the
// installer that writes the hook configuration.
package hook

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"deckhand/internal/event"
)

// claudeInput is what Claude Code writes to a hook's stdin.
type claudeInput struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	HookEventName  string          `json:"hook_event_name"`
	ToolName       string          `json:"tool_name"`
	ToolInput      map[string]any  `json:"tool_input"`
	ToolResponse   json.RawMessage `json:"tool_response"`
	Message        string          `json:"message"`
	Prompt         string          `json:"prompt"`
	Source         string          `json:"source"`
	Reason         string          `json:"reason"`
	Error          string          `json:"error"`
}

// Send writes one event to the socket. When the event awaits, it returns the
// TUI's decision. ok=false means the TUI is not running.
func Send(ev event.Event, wait time.Duration) (d event.Decision, ok bool) {
	conn, err := net.DialTimeout("unix", event.SocketPath(), 500*time.Millisecond)
	if err != nil {
		return d, false
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write(ev.Marshal()); err != nil {
		return d, false
	}
	if !ev.Await {
		return d, true
	}
	if wait > 0 {
		_ = conn.SetReadDeadline(time.Now().Add(wait))
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return d, false
	}
	if json.Unmarshal(line, &d) != nil {
		return d, false
	}
	return d, true
}

// RunClaude handles one Claude Code hook invocation: stdin JSON in, optional
// decision JSON out. It never fails the hook: any problem means "no opinion".
func RunClaude(stdin io.Reader, stdout io.Writer) {
	raw, _ := io.ReadAll(stdin)
	var in claudeInput
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	ev := Translate(in)
	if ev == nil {
		return
	}
	if !ev.Await {
		Send(*ev, 0)
		return
	}
	d, ok := Send(*ev, 0)
	if !ok || d.Decision == "" || d.Decision == "pass" {
		return
	}
	out := map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       d.Decision,
		"permissionDecisionReason": firstNonEmpty(d.Reason, "deckhand: "+d.Decision),
	}
	if len(d.UpdatedInput) > 0 {
		out["updatedInput"] = d.UpdatedInput
	}
	_ = json.NewEncoder(stdout).Encode(map[string]any{"hookSpecificOutput": out})
}

// Translate maps a Claude Code hook payload to an event (nil = ignore).
func Translate(in claudeInput) *event.Event {
	ev := &event.Event{
		TS:         time.Now().UTC(),
		Provider:   "claude-code",
		Session:    in.SessionID,
		Cwd:        in.Cwd,
		Transcript: in.TranscriptPath,
		Tool:       in.ToolName,
		Hook:       in.HookEventName,
		Pid:        os.Getppid(),
	}
	switch in.HookEventName {
	case "PreToolUse":
		ev.Kind = event.Hook
		ev.Await = true
		ev.Input = in.ToolInput
		ev.Detail = ToolSummary(in.ToolName, in.ToolInput, in.Cwd)
		if s, ok := in.ToolInput["description"].(string); ok {
			ev.Reason = s
		}
	case "PostToolUse":
		post(ev, in)
	case "PostToolUseFailure":
		ev.Kind = event.Error
		ev.Failed = true
		ev.Detail = ToolSummary(in.ToolName, in.ToolInput, in.Cwd) + " failed" + suffix(firstLine(in.Error))
	case "Notification":
		ev.Kind = event.Wait
		ev.State = event.StateIdle
		ev.Detail = firstNonEmpty(in.Message, "waiting for input")
	case "Stop", "SubagentStop":
		if in.HookEventName == "SubagentStop" {
			return nil
		}
		ev.Kind = event.Session
		ev.State = event.StateIdle
		ev.Detail = "turn finished · waiting for you"
	case "UserPromptSubmit":
		ev.Kind = event.Prompt
		ev.State = event.StateRunning
		ev.Detail = firstLine(in.Prompt)
	case "SessionStart":
		ev.Kind = event.Session
		ev.State = event.StateStart
		ev.Detail = "session " + firstNonEmpty(in.Source, "start")
	case "SessionEnd":
		ev.Kind = event.Session
		ev.State = event.StateEnded
		ev.Detail = "session ended" + suffix(in.Reason)
	case "PreCompact":
		ev.Kind = event.Think
		ev.Detail = "compacting context"
	default:
		return nil
	}
	return ev
}

func post(ev *event.Event, in claudeInput) {
	ev.Detail = ToolSummary(in.ToolName, in.ToolInput, in.Cwd)
	ev.File = rel(in.Cwd, strField(in.ToolInput, "file_path", "notebook_path"))
	switch in.ToolName {
	case "Read", "Grep", "Glob", "LS", "WebFetch", "WebSearch", "NotebookRead":
		ev.Kind = event.Read
	case "Edit":
		ev.Kind = event.Edit
		ev.Added, ev.Removed = lineDelta(strField(in.ToolInput, "old_string"), strField(in.ToolInput, "new_string"))
	case "MultiEdit":
		ev.Kind = event.Edit
		if edits, ok := in.ToolInput["edits"].([]any); ok {
			for _, e := range edits {
				if m, ok := e.(map[string]any); ok {
					a, r := lineDelta(strField(m, "old_string"), strField(m, "new_string"))
					ev.Added += a
					ev.Removed += r
				}
			}
		}
	case "NotebookEdit":
		ev.Kind = event.Edit
		ev.Added = countLines(strField(in.ToolInput, "new_source"))
	case "Write":
		ev.Kind = event.Write
		ev.Added = countLines(strField(in.ToolInput, "content"))
	case "Bash":
		ev.Kind = event.Bash
		var resp struct {
			Stdout      string `json:"stdout"`
			Stderr      string `json:"stderr"`
			Interrupted bool   `json:"interrupted"`
		}
		_ = json.Unmarshal(in.ToolResponse, &resp)
		if s := OutcomeLine(resp.Stdout + "\n" + resp.Stderr); s != "" {
			ev.Detail += " → " + s
			ev.Failed = reFail.MatchString(s)
		}
		if resp.Interrupted {
			ev.Detail += " → interrupted"
		}
	case "Task", "Agent":
		ev.Kind = event.Think
	case "TodoWrite":
		ev.Kind = event.Think
	default:
		ev.Kind = event.Read
	}
}

var (
	reOutcome = regexp.MustCompile(`(?i)(\d+\s+(passed|failed|failing|passing|errors?|tests?)\b|^(ok|FAIL|PASS)\b|\berror\b|^Tests?:|✓|✗)`)
	reFail    = regexp.MustCompile(`(?i)(\b[1-9]\d*\s+(failed|failing|errors?)\b|^FAIL\b|\berror\b|✗)`)
	reANSI    = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
)

// OutcomeLine picks the most telling line of command output (test summaries,
// errors); empty when nothing stands out.
func OutcomeLine(out string) string {
	lines := strings.Split(reANSI.ReplaceAllString(out, ""), "\n")
	start := len(lines) - 40
	if start < 0 {
		start = 0
	}
	best := ""
	for _, l := range lines[start:] {
		l = strings.TrimSpace(l)
		if l != "" && reOutcome.MatchString(l) {
			best = l
		}
	}
	if len(best) > 90 {
		best = best[:89] + "…"
	}
	return best
}

// ToolSummary renders a tool call the way the activity log shows it.
func ToolSummary(tool string, in map[string]any, cwd string) string {
	switch tool {
	case "Bash":
		return firstLine(strField(in, "command"))
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit", "NotebookRead":
		return rel(cwd, strField(in, "file_path", "notebook_path"))
	case "Grep":
		s := "grep " + strField(in, "pattern")
		if p := strField(in, "path"); p != "" {
			s += " " + rel(cwd, p)
		}
		return s
	case "Glob":
		return "glob " + strField(in, "pattern")
	case "LS":
		return "ls " + rel(cwd, strField(in, "path"))
	case "WebFetch":
		return "fetch " + strField(in, "url")
	case "WebSearch":
		return "search " + strField(in, "query")
	case "Task", "Agent":
		return "subagent: " + strField(in, "description")
	case "TodoWrite":
		if t, ok := in["todos"].([]any); ok {
			return fmt.Sprintf("todo list · %d items", len(t))
		}
		return "todo list"
	}
	return tool
}

func lineDelta(old, new string) (added, removed int) {
	ol, nl := splitLines(old), splitLines(new)
	count := map[string]int{}
	for _, l := range ol {
		count[l]++
	}
	for _, l := range nl {
		if count[l] > 0 {
			count[l]--
		} else {
			added++
		}
	}
	for _, c := range count {
		removed += c
	}
	return
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func countLines(s string) int { return len(splitLines(s)) }

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func rel(cwd, p string) string {
	if p == "" || cwd == "" || !filepath.IsAbs(p) {
		return p
	}
	if r, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	return s
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

func suffix(s string) string {
	if s == "" {
		return ""
	}
	return " · " + s
}

// RunCodexNotify handles Codex's `notify` program call (one JSON argument).
func RunCodexNotify(arg string) {
	var n map[string]any
	if json.Unmarshal([]byte(arg), &n) != nil {
		return
	}
	cwd, _ := n["cwd"].(string)
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	ev := event.Event{TS: time.Now().UTC(), Provider: "codex", Kind: event.Session, State: event.StateIdle, Cwd: cwd}
	if t, _ := n["thread-id"].(string); t != "" {
		ev.Session = t
	}
	typ, _ := n["type"].(string)
	msg, _ := n["last-assistant-message"].(string)
	ev.Detail = firstNonEmpty(firstLine(msg), typ, "turn finished")
	Send(ev, 0)
}

// Emit forwards NDJSON events from r to the socket (for scripts and other tools).
func Emit(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var ev event.Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			return err
		}
		if ev.TS.IsZero() {
			ev.TS = time.Now().UTC()
		}
		ev.Await = false
		if _, ok := Send(ev, 0); !ok {
			return fmt.Errorf("deckhand is not running (no socket at %s)", event.SocketPath())
		}
	}
	return sc.Err()
}
