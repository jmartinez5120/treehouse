package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmartinez5120/treehouse/internal/event"
)

func TestTranslatePostEdit(t *testing.T) {
	ev := Translate(claudeInput{
		HookEventName: "PostToolUse", ToolName: "Edit", Cwd: "/w",
		ToolInput: map[string]any{"file_path": "/w/src/a.ts", "old_string": "a\nb\nc", "new_string": "a\nB\nc\nd"},
	})
	if ev.Kind != event.Edit || ev.Detail != "src/a.ts" || ev.Added != 2 || ev.Removed != 1 {
		t.Fatalf("got %+v", ev)
	}
}

func TestTranslateBashOutcome(t *testing.T) {
	resp, _ := json.Marshal(map[string]any{"stdout": "running\nTests: 2 failed, 31 passed, 33 total\n"})
	ev := Translate(claudeInput{HookEventName: "PostToolUse", ToolName: "Bash",
		ToolInput: map[string]any{"command": "pnpm test auth"}, ToolResponse: resp})
	if ev.Detail != "pnpm test auth → Tests: 2 failed, 31 passed, 33 total" || !ev.Failed {
		t.Fatalf("got %q failed=%v", ev.Detail, ev.Failed)
	}
}

func TestTranslatePre(t *testing.T) {
	ev := Translate(claudeInput{HookEventName: "PreToolUse", ToolName: "Bash",
		ToolInput: map[string]any{"command": "pnpm run migrate:dev", "description": "Need the column"}})
	if ev.Await || ev.Kind != event.Hook || ev.Reason != "Need the column" {
		t.Fatalf("got %+v", ev)
	}
}

// Treehouse only monitors: the hook must never print a decision, even when
// Treehouse is running and listening.
func TestHookNeverAnswers(t *testing.T) {
	t.Setenv("TH_SOCK", filepath.Join(t.TempDir(), "none.sock"))
	in, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "git push --force"}})
	var out strings.Builder
	RunClaude(strings.NewReader(string(in)), &out)
	if out.Len() != 0 {
		t.Fatalf("hook wrote %q; it must stay silent", out.String())
	}
}

func TestInstallMerges(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(p, []byte(`{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`), 0o644)
	if err := Install(p); err != nil {
		t.Fatal(err)
	}
	if err := Install(p); err != nil { // idempotent
		t.Fatal(err)
	}
	var s map[string]any
	b, _ := os.ReadFile(p)
	json.Unmarshal(b, &s)
	if s["model"] != "opus" {
		t.Fatal("lost unrelated key")
	}
	stop := s["hooks"].(map[string]any)["Stop"].([]any)
	if len(stop) != 2 {
		t.Fatalf("Stop hooks = %d, want 2 (user's + Treehouse's)", len(stop))
	}
}

// Treehouse was called deckhand: its hook entries are replaced, not doubled.
func TestInstallReplacesDeckhandHooks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	old := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/Users/x/.local/bin/deckhand hook"}]},{"hooks":[{"type":"command","command":"say done"}]}]}}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "deckhand hook") {
		t.Errorf("the deckhand hook is still there: %s", b)
	}
	if !strings.Contains(string(b), "say done") || strings.Count(string(b), " hook\"") < 1 {
		t.Errorf("settings after install: %s", b)
	}
}

// The log shows a command's first line; what it creates is read from all of it.
func TestTranslateReadsCreatesFromTheWholeCommand(t *testing.T) {
	in := claudeInput{HookEventName: "PreToolUse", ToolName: "Bash", Cwd: "/w/api",
		ToolInput: map[string]any{"command": "R=/w/gate\ngit worktree add --detach $R"}}
	ev := Translate(in)
	if ev.Detail != "R=/w/gate …" || len(ev.Creates) != 1 || ev.Creates[0].Worktree != "/w/gate" {
		t.Fatalf("got %+v", ev)
	}
}
