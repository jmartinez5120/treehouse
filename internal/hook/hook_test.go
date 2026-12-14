package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"deckhand/internal/event"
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
	if !ev.Await || ev.Kind != event.Hook || ev.Reason != "Need the column" {
		t.Fatalf("got %+v", ev)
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
		t.Fatalf("Stop hooks = %d, want 2 (user's + deckhand's)", len(stop))
	}
}
