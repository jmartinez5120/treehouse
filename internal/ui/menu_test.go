package ui

import (
	"strings"
	"testing"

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
	// s2 (codex on fix/rate-limit-race) runs in a terminal deckhand did not open.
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
