package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
)

const transcript = `{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-12T15:24:00Z","message":{"role":"user","content":"add pkce"}}
{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-12T15:24:01Z","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"thinking","thinking":"store code_verifier in session\nmore"}],"usage":{"input_tokens":10,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":5}}}
{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-12T15:24:02Z","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"pnpm test auth"}}],"usage":{"input_tokens":10,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":50}}}
{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-12T15:24:30Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"Tests: 33 passed, 33 total"}]}}
`

func TestClaudeTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	os.WriteFile(p, []byte(transcript), 0o644)
	tail := &claudeTail{path: p, seen: map[string]usageSeen{}, toolsTil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	u := tail.read()
	if u == nil || u.Session != "s1" || u.Usage.Model != "claude-opus-5-5" {
		t.Fatalf("update %+v", u)
	}
	if u.Usage.In != 1110 || u.Usage.Out != 50 || u.Usage.CtxTokens != 1110 {
		t.Fatalf("usage %+v", u.Usage)
	}
	if len(u.Events) != 2 || u.Events[0].Kind != event.Think || u.Events[0].Detail != "store code_verifier in session" {
		t.Fatalf("events %+v", u.Events)
	}
	if u.Events[1].Detail != "pnpm test auth → Tests: 33 passed, 33 total" {
		t.Fatalf("bash %q", u.Events[1].Detail)
	}
	if tail.read() != nil {
		t.Fatal("second read should be empty")
	}
}

func TestPatchEvents(t *testing.T) {
	patch := "*** Begin Patch\n*** Update File: src/a.ts\n@@\n-old\n+new\n+more\n*** Add File: b.lua\n+x\n*** End Patch"
	evs := patchEvents(patch, func(k, d string) event.Event { return event.Event{Kind: k, Detail: d} })
	if len(evs) != 2 || evs[0].Added != 2 || evs[0].Removed != 1 || evs[1].Kind != event.Write || evs[1].Added != 1 {
		t.Fatalf("%+v", evs)
	}
}
