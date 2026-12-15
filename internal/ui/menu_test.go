package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/agent"

	tea "github.com/charmbracelet/bubbletea"
)

func TestEnterOpensTheWorktreeMenu(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	m.clis = []cliTool{cliTools[0], cliTools[1]} // claude and codex "installed"
	var w *WT
	for i, l := range m.lanes() {
		if l.Branch == "fix/rate-limit-race" {
			m.sel, w = i, l
		}
	}
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.ov == nil || m.ov.kind != ovMenu {
		t.Fatal("⏎ did not open the menu")
	}
	out := checkFrame(t, m, "menu")
	for _, want := range []string{"FIX/RATE-LIMIT-RACE", "OPEN IN A NEW TERMINAL", "shell", "Claude Code", " default ", "opus", "Codex",
		"open in $EDITOR", "copy the path", "open PR #409", "rebase onto main", "DELETE", "delete the worktree", "keeps branch fix/rate-limit-race",
		"delete the worktree and branch fix/rate-limit-race"} {
		if !strings.Contains(out, want) {
			t.Errorf("menu is missing %q", want)
		}
	}
	// ←→ on the Claude row picks a model; the command carries it.
	mn := m.ov.menu
	for i, it := range mn.items {
		if it.label == "Claude Code" {
			mn.sel = i
		}
	}
	m.onKey(keyMsg("right"))
	if v := mn.items[mn.sel].variants[mn.items[mn.sel].vi]; v != "opus" {
		t.Fatalf("→ picked %q, want opus", v)
	}
	if c := m.cliCommand(cliTools[0], "opus"); c != "claude --model opus" {
		t.Errorf("claude command = %q", c)
	}
	if c := withModel("claude --model sonnet --verbose", "haiku"); c != "claude --model haiku --verbose" {
		t.Errorf("withModel replaced to %q", c)
	}
	// d asks before deleting, keeps the branch, and says what is at risk.
	m.onKey(keyMsg("d"))
	if m.ov == nil || m.ov.kind != ovConfirm {
		t.Fatal("d did not ask for confirmation")
	}
	text := strings.Join(m.ov.lines, " ")
	if !strings.Contains(text, "The branch fix/rate-limit-race stays") || !strings.Contains(text, "its agent is still running") {
		t.Errorf("delete confirmation = %q", text)
	}
	checkFrame(t, m, "confirm delete")
	m.onKey(keyMsg("n"))
	// The base checkout can't be deleted from its menu.
	for i, l := range m.lanes() {
		if l.IsMain {
			m.sel = i
		}
	}
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	if out := checkFrame(t, m, "main menu"); strings.Contains(out, "delete the worktree") {
		t.Error("the base checkout offers delete")
	}
	_ = w
	// Clicking the selected lane opens the menu too; esc closes it.
	m.onKey(keyMsg("esc"))
	if m.ov != nil {
		t.Fatal("esc did not close the menu")
	}
}

func TestMenuDoesNotStartASecondAgent(t *testing.T) {
	m := fixture(t)
	// s2 (codex on fix/rate-limit-race) runs in a terminal Treehouse did not open.
	if cmd := m.sendToAgent("/wt/fix-rate-limit-race", "fix/rate-limit-race", "hi"); cmd != nil {
		t.Error("sendToAgent started an agent next to a live one")
	}
	if !m.flashBad || !strings.Contains(m.flash, "own terminal") {
		t.Errorf("flash = %q", m.flash)
	}
}

// A conflict is about the branch, not the agent: the corner keeps ● WORKING
// while the lane's PR line and the GIT ─ GITHUB pane show the conflict.
func TestConflictDoesNotHideAgentState(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	r := m.repos[0]
	for i := range r.gh.PRs {
		if r.gh.PRs[i].Branch == "fix/rate-limit-race" {
			r.gh.PRs[i].Mergeable = "CONFLICTING"
		}
	}
	var w *WT
	for i, l := range m.lanes() {
		if l.Branch == "fix/rate-limit-race" {
			m.sel, w = i, l
		}
	}
	if st := m.laneState(w); st != "running" {
		t.Fatalf("lane state = %q, want running", st)
	}
	if !m.hasConflict(w) {
		t.Fatal("the conflict was lost")
	}
	out := checkFrame(t, m, "conflict lane")
	if strings.Contains(out, "CONFLICT ") && strings.Contains(out, "✗ CONFLICT") {
		t.Error("the corner still shows ✗ CONFLICT")
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "fix/rate-limit-race") && strings.Contains(line, "▶") && !strings.Contains(line, "● WORKING") {
			t.Errorf("selected lane title = %q, want ● WORKING", line)
		}
	}
	if !strings.Contains(out, "✗ conflicts w/ main") {
		t.Error("the lane's PR line does not show GitHub's conflict")
	}
	// Conflicted lanes still sort above plain working ones.
	ls := m.lanes()
	wi, oi := -1, -1
	for i, l := range ls {
		if l.Path == w.Path {
			wi = i
		}
		if !l.IsMain && l.Path != w.Path && m.laneState(l) == "running" && !m.hasConflict(l) {
			oi = i
		}
	}
	if oi >= 0 && wi > oi {
		t.Errorf("conflicted lane at %d sorts below a plain working lane at %d", wi, oi)
	}
}

// ⏎ lists the sessions that ran in the worktree (from Claude Code's and
// Codex's own files) with id, model and first prompt, and resumes them.
func TestMenuResumesEarlierSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := fixture(t)
	m.w, m.h = 184, 45
	path := "/wt/fix-rate-limit-race"
	dir := agent.ClaudeProjectDir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cl := `{"type":"user","message":{"role":"user","content":"<command-name>/clear</command-name>"}}
{"type":"user","message":{"role":"user","content":"fix the rate limiter race in auth"}}
{"type":"assistant","message":{"model":"claude-opus-5-5","content":[]}}
`
	id := "aaaa1111-2222-3333-4444-555566667777"
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(cl), 0o644); err != nil {
		t.Fatal(err)
	}
	day := time.Now()
	cdir := filepath.Join(home, ".codex", "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	_ = os.MkdirAll(cdir, 0o755)
	cx := `{"timestamp":"2026-12-15T09:00:00Z","type":"session_meta","payload":{"id":"cdx-9999","cwd":"` + path + `"}}
{"type":"turn_context","payload":{"model":"gpt-5-codex"}}
{"type":"event_msg","payload":{"type":"user_message","message":"add tests for the limiter"}}
`
	cf := filepath.Join(cdir, "rollout-x.jsonl")
	_ = os.WriteFile(cf, []byte(cx), 0o644)
	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(cf, old, old) // the Claude session is the newest

	for i, l := range m.lanes() {
		if l.Path == path {
			m.sel = i
		}
	}
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	out := checkFrame(t, m, "resume menu")
	for _, want := range []string{"RESUME A SESSION", "claude-code aaaa1111", "opus", "fix the rate limiter race",
		"codex cdx-9999", "gpt-5-codex", "add tests for the limiter", "new terminal", "here", "copy the session id"} {
		if !strings.Contains(out, want) {
			t.Errorf("menu is missing %q", want)
		}
	}
	if !strings.Contains(out, "running now") {
		t.Error("the live codex session is offered for resume")
	}
	if strings.Contains(out, "/clear") {
		t.Error("a slash command was taken as the session's title")
	}
	if c := m.resumeCommand("claude-code", id); c != "claude --resume "+id && c != "claude --resume '"+id+"'" {
		t.Errorf("claude resume = %q", c)
	}
	if c := m.resumeCommand("codex", "cdx-9999"); !strings.Contains(c, "codex") || !strings.HasSuffix(c, "resume cdx-9999") && !strings.HasSuffix(c, "resume 'cdx-9999'") {
		t.Errorf("codex resume = %q", c)
	}
	// c continues the latest, here: a launch that resumes it (queued: max 0).
	m.cfg.Agents.MaxLive = 0
	mn := m.ov.menu
	for i, it := range mn.items {
		if it.key == "c" {
			mn.sel = i
			if it.variants[1] != "here" {
				t.Fatalf("variants = %v", it.variants)
			}
			mn.items[i].vi = 1
		}
	}
	m.onKey(keyMsg("c"))
	l := m.st.Launches[path]
	if l == nil || l.Resume != id || !strings.Contains(l.Command, "--resume") || !l.Queued {
		t.Fatalf("launch after c = %+v", l)
	}
}

// M hands the mouse to the terminal for copying (also inside the menu), and
// back; while typing, M is just a letter.
func TestSelectModeForCopying(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter}) // the menu is open
	cmd := m.onKey(keyMsg("M"))
	if !m.selectOn || cmd == nil {
		t.Fatal("M did not turn on select mode")
	}
	if msg := cmd(); fmt.Sprintf("%T", msg) != fmt.Sprintf("%T", tea.DisableMouse()) {
		t.Errorf("M sent %T, want the mouse disabled", msg)
	}
	if m.ov == nil || m.ov.kind != ovMenu {
		t.Error("select mode closed the menu")
	}
	out := checkFrame(t, m, "select mode")
	if !strings.Contains(out, "✂ SELECT · M") || !strings.Contains(out, "select text") {
		t.Error("select mode is not shown")
	}
	if cmd := m.onKey(keyMsg("M")); m.selectOn || cmd == nil || fmt.Sprintf("%T", cmd()) != fmt.Sprintf("%T", tea.EnableMouseCellMotion()) {
		t.Error("M did not give the mouse back")
	}
	// Typing in a prompt: M is a letter.
	m.onKey(keyMsg("esc"))
	m.onKey(keyMsg("/"))
	m.onKey(keyMsg("M"))
	if m.selectOn || m.ov == nil || m.ov.input.Value() != "M" {
		t.Errorf("M in the filter prompt: select=%v value=%q", m.selectOn, m.ov.input.Value())
	}
}
