package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
)

// The agent ends its turn while a background script runs: the lane says
// SCRIPT (glyph and word), with what it waits on, until the job reports done.
func TestScriptStateWhileBackgroundJobRuns(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	const path = "/wt/fix-rate-limit-race"
	s := m.sessionFor(path)
	out := filepath.Join(t.TempDir(), "bj8.output")
	os.WriteFile(out, []byte("> Task :app:compileKotlin\r> Task :app:test 40%\n\n"), 0o644)
	now := time.Now()
	job := func(state, id, tool, detail, file string, ts time.Time) event.Event {
		return event.Event{TS: ts, Kind: event.Job, State: state, Task: id, Tool: tool, Detail: detail, File: file, Worktree: "fix/rate-limit-race"}
	}
	m.applyEvent(s, job(event.StateStart, "bj8", "Bash", "Run full Android JVM suite", out, now.Add(-4*time.Minute)), false)
	m.applyEvent(s, event.Event{TS: now.Add(-3 * time.Minute), Kind: event.Session, State: event.StateIdle}, false)

	w := m.wtByPath(path)
	if st := m.laneState(w); st != "script" {
		t.Fatalf("lane state = %q, want script", st)
	}
	m.pollJobs()
	m.sel = laneIndex(m, path)
	frame := checkFrame(t, m, "bridge")
	for _, want := range []string{"◷ SCRIPT", "waiting on 1 background job · 4m", "◷ Run full Android JVM suite",
		"script · 4m", "└ > Task :app:test 40%", "JOB", "script started in the background"} {
		if !strings.Contains(frame, want) {
			t.Errorf("Bridge is missing %q", want)
		}
	}
	// Agents screen: same badge and job list.
	m.scr = scrAgents
	if out := checkFrame(t, m, "agents"); !strings.Contains(out, "◷ SCRIPT") || !strings.Contains(out, "◷ Run full Android JVM suite") {
		t.Error("Agents screen does not show the script")
	}
	m.scr = scrBridge

	// A second job; the first one finishes: still SCRIPT.
	m.applyEvent(s, job(event.StateStart, "a77", "Agent", "Audit animations", "", now.Add(-time.Minute)), false)
	m.applyEvent(s, job("completed", "bj8", "", `Background command "Run full Android JVM suite" completed (exit code 0)`, "", now), false)
	if st := m.laneState(w); st != "script" || len(s.Jobs) != 1 {
		t.Fatalf("after one of two jobs: state %q, jobs %d", st, len(s.Jobs))
	}
	if !strings.Contains(logText(s), "✓ Background command \"Run full Android JVM suite\" completed (exit code 0) · after 4m") {
		t.Errorf("log does not record the finish: %s", logText(s))
	}
	// A duplicate notification changes nothing; the last one ends SCRIPT.
	m.applyEvent(s, job("completed", "bj8", "", "again", "", now), false)
	fail := job("failed", "a77", "", `Agent "Audit animations" failed`, "", now)
	fail.Failed = true
	m.applyEvent(s, fail, false)
	if st := m.laneState(w); st != "idle" || len(s.Jobs) != 0 {
		t.Fatalf("after all jobs: state %q, jobs %d", st, len(s.Jobs))
	}
	if !strings.Contains(checkFrame(t, m, "failed job"), "✗ Agent \"Audit animations\" failed") {
		t.Error("a failed job is not shown with ✗")
	}
}

// Jobs never outlive their agent, or their output file.
func TestScriptJobsAreCleanedUp(t *testing.T) {
	m := fixture(t)
	s := m.sessionFor("/wt/fix-rate-limit-race")
	s.State = stIdle
	now := time.Now()
	start := func(id, file string) {
		m.applyEvent(s, event.Event{TS: now, Kind: event.Job, State: event.StateStart, Task: id, Tool: "Bash", Detail: id, File: file}, false)
	}
	gone := filepath.Join(t.TempDir(), "gone.output")
	start("gone", gone)
	start("nofile", "")
	s.Jobs[0].seen = now.Add(-jobGrace - time.Second)
	m.pollJobs()
	if len(s.Jobs) != 1 || s.Jobs[0].ID != "nofile" {
		t.Fatalf("a job whose output file is gone was kept: %+v", s.Jobs)
	}
	// The agent's session ends: its jobs go with it.
	m.applyEvent(s, event.Event{TS: now, Kind: event.Session, State: event.StateEnded, Detail: "session ended · exit"}, false)
	if len(s.Jobs) != 0 {
		t.Fatal("jobs outlived their session")
	}
	// An agent that errors: pollJobs drops them.
	s.State = stIdle
	start("x", "")
	s.State = stError
	m.pollJobs()
	if len(s.Jobs) != 0 {
		t.Fatal("jobs outlived an errored session")
	}
}

func laneIndex(m *Model, path string) int {
	for i, l := range m.lanes() {
		if l.Path == path {
			return i
		}
	}
	return 0
}
