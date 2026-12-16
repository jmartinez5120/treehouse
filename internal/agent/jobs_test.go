package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
)

// The shapes Claude Code writes: a background Bash call and its result with
// a task id; a background subagent; the <task-notification>s that end them,
// each written three times (enqueue, dequeue, attachment); one for a job
// this transcript never started.
const jobsTranscript = `{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:01:08Z","message":{"id":"m1","content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"./gradlew test","description":"Run full Android JVM suite","run_in_background":true}}]}}
{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:01:08Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu1","content":"Command running in background with ID: bj8"}]},"toolUseResult":{"stdout":"","backgroundTaskId":"bj8","backgroundOutputPath":"/tmp/t/bj8.output"}}
{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:01:10Z","message":{"id":"m2","content":[{"type":"tool_use","id":"tu2","name":"Agent","input":{"description":"Audit animations","prompt":"…","run_in_background":true}}]}}
{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:01:10Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu2","content":"launched"}]},"toolUseResult":{"isAsync":true,"status":"async_launched","agentId":"a77","description":"Audit animations","outputFile":"/tmp/t/a77.output"}}
{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:01:12Z","message":{"id":"m3","content":[{"type":"tool_use","id":"tu3","name":"Bash","input":{"command":"sleep 600","description":"Wait for the emulator"}}]}}
{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:01:20Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu3","content":"moved to background"}]},"toolUseResult":{"backgroundTaskId":"bq9","backgroundOutputPath":"/tmp/t/bq9.output"}}
{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-15T21:02:02Z","sessionId":"s1","content":"<task-notification>\n<task-id>bj8</task-id>\n<status>completed</status>\n<summary>Background command \"Run full Android JVM suite\" completed (exit code 0)</summary>\n</task-notification>"}
{"type":"queue-operation","operation":"remove","timestamp":"2026-12-15T21:02:03Z","sessionId":"s1","content":"<task-notification>\n<task-id>bj8</task-id>\n<status>completed</status>\n</task-notification>"}
{"type":"attachment","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:02:03Z","attachment":{"type":"queued_command","prompt":"<task-notification>\n<task-id>bj8</task-id>\n<status>completed</status>\n</task-notification>"}}
{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-15T21:03:00Z","message":{"role":"user","content":"<task-notification>\n<task-id>bq9</task-id>\n<status>failed</status>\n<summary>Background command \"Wait for the emulator\" failed with exit code 144</summary>\n</task-notification>\n<task-notification>\n<task-id>zzz</task-id>\n<status>completed</status>\n</task-notification>"}}
`

func TestBackgroundJobs(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	os.WriteFile(p, []byte(jobsTranscript), 0o644)
	tail := &claudeTail{path: p, seen: map[string]usageSeen{}, toolsTil: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)}
	u := tail.read()
	var got []string
	for _, ev := range u.Events {
		if ev.Kind == event.Job {
			got = append(got, strings.Join([]string{ev.State, ev.Task, ev.Tool, ev.Detail, ev.File}, "|"))
			if ev.Task == "bq9" && ev.State == "failed" && !ev.Failed {
				t.Error("a failed job is not marked failed")
			}
		}
	}
	want := []string{
		"start|bj8|Bash|Run full Android JVM suite|/tmp/t/bj8.output",
		"start|a77|Agent|Audit animations|/tmp/t/a77.output",
		"start|bq9|Bash|Wait for the emulator|/tmp/t/bq9.output", // moved to the background while running
		`completed|bj8||Background command "Run full Android JVM suite" completed (exit code 0)|`,
		`failed|bq9||Background command "Wait for the emulator" failed with exit code 144|`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("job events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(tail.jobs) != 1 || !tail.jobs["a77"] {
		t.Errorf("open jobs = %v, want only the subagent", tail.jobs)
	}
}
