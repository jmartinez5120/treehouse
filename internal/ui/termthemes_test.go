package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/wtheme"
)

func TestWorktreesGetDistinctTerminalThemes(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	for _, r := range m.repos {
		m.assignThemes(r)
	}
	seen := map[string]bool{}
	for _, w := range m.allWTs() {
		th, ok := m.termTheme(w.Path)
		if !ok {
			t.Fatalf("%s has no theme", w.Path)
		}
		if seen[th.Name] {
			t.Errorf("theme %s given twice while others are free", th.Name)
		}
		seen[th.Name] = true
		if st := m.termStyle(w.Path); st == nil || st.BG != th.BG || !strings.Contains(st.Title, w.Branch) {
			t.Errorf("style for %s = %+v", w.Path, st)
		}
	}
	// The lane's bar and name take the theme's accent.
	checkFrame(t, m, "bridge")
	acc := m.accent("/wt/fix-rate-limit-race")
	bar, ok := m.laneBar(m.wtByPath("/wt/fix-rate-limit-race"))
	found := ok && bar.T == "▎" && bar.Hex == acc
	if acc == "" || !found {
		t.Error("the lane's bar is not in its theme's accent")
	}
	// ⏎ → T opens the picker; choosing changes the worktree's theme.
	path := "/wt/fix-rate-limit-race"
	for i, l := range m.lanes() {
		if l.Path == path {
			m.sel = i
		}
	}
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	out := checkFrame(t, m, "menu")
	cur, _ := m.termTheme(path)
	if !strings.Contains(out, "terminal theme: "+cur.Name) || !strings.Contains(out, "terminal ██ "+cur.Name) || !strings.Contains(out, "T change") {
		t.Fatal("the menu does not show the worktree's terminal theme")
	}
	m.onKey(keyMsg("T"))
	if m.ov == nil || m.ov.kind != ovThemes {
		t.Fatal("T did not open the theme picker")
	}
	out = checkFrame(t, m, "picker")
	for _, want := range []string{"SCI-FI", "Blade Runner", "Matrix", "✓ ██ " + cur.Name, "claude · opus"} {
		if !strings.Contains(out, want) {
			t.Errorf("picker is missing %q", want)
		}
	}
	m.ov.tp.sel = 0 // Matrix
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	if th, _ := m.termTheme(path); th.Name != wtheme.All[0].Name {
		t.Errorf("theme after choosing = %s", th.Name)
	}
	// esc in the picker goes back to the menu.
	m.openMenu(m.wtByPath(path))
	m.onKey(keyMsg("T"))
	m.onKey(keyMsg("esc"))
	if m.ov == nil || m.ov.kind != ovMenu {
		t.Error("esc in the picker did not return to the menu")
	}
	m.ov = nil
	// The New worktree form has the field; its choice is kept for the path.
	m.openNewWT("feat/themed")
	if m.nw.theme == "" {
		t.Fatal("the form has no terminal theme")
	}
	if out := checkFrame(t, m, "form"); !strings.Contains(out, "terminal") || !strings.Contains(out, m.nw.theme+" ▾") {
		t.Error("the form does not show the terminal theme")
	}
	m.nw.focus = fTheme
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.ov == nil || m.ov.kind != ovThemes {
		t.Fatal("⏎ on the field did not open the picker")
	}
	m.ov.tp.sel = 1
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.nw == nil || m.nw.theme != wtheme.All[1].Name {
		t.Fatalf("form theme = %v", m.nw)
	}
	// Deleting a worktree frees its theme.
	m.nw = nil
	m.removeWorktreeAnd(path, "fix/rate-limit-race", false, false)
	if _, ok := m.st.Themes[path]; ok {
		t.Error("a removed worktree keeps its theme")
	}
	// Off in Settings: no styles, no swatches.
	m.cfg.Agents.ColorTerminals = false
	if m.termStyle("/w/payments-api") != nil || m.swatch("/w/payments-api") != nil {
		t.Error("terminal themes still apply when turned off")
	}
}
