package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/term"
	"github.com/jmartinez5120/treehouse/internal/theme"
	"github.com/jmartinez5120/treehouse/internal/wtheme"
)

// Each worktree has a terminal theme: its terminal windows and tmux panes
// get those colors, and its lane shows the same accent, so a window can be
// matched to its worktree at a glance. Themes are handed out automatically
// (least used first) and changed from the ⏎ menu or the New worktree form.
//
// The swatches below draw a terminal palette's own colors (Seg.Hex), like
// Settings' theme previews do: they show a palette, not Treehouse's UI.

// assignThemes gives every worktree of r without a theme one.
func (m *Model) assignThemes(r *repoState) {
	changed := false
	for _, w := range r.git.WTs {
		if _, ok := m.st.Themes[w.Path]; !ok {
			m.st.Themes[w.Path] = wtheme.Pick(m.themeUse()).Name
			changed = true
		}
	}
	if changed {
		m.st.save()
	}
}

// themeUse counts the worktrees on each theme.
func (m *Model) themeUse() map[string]int {
	used := map[string]int{}
	for _, n := range m.st.Themes {
		used[n]++
	}
	return used
}

// termTheme is a worktree's terminal theme.
func (m *Model) termTheme(path string) (wtheme.Theme, bool) {
	return wtheme.Get(m.st.Themes[path])
}

// termStyle is how a worktree's new terminals look (nil: themes are off).
func (m *Model) termStyle(path string) *term.Style {
	if !m.cfg.Agents.ColorTerminals {
		return nil
	}
	t, ok := m.termTheme(path)
	if !ok {
		return nil
	}
	return &term.Style{Title: m.windowTitle(path), BG: t.BG, FG: t.FG, Accent: t.Accent, Sel: t.Sel, RGB16: wtheme.RGB16}
}

// windowTitle names a worktree's windows: "repo · branch".
func (m *Model) windowTitle(path string) string {
	w := m.wtByPath(path)
	if w == nil {
		return path
	}
	name := firstNonEmpty(w.Branch, "(detached)")
	if w.R != nil {
		return w.R.repo.Name + " · " + name
	}
	return name
}

// setTermTheme changes a worktree's theme and recolors its live tmux pane.
func (m *Model) setTermTheme(path, name string) {
	m.st.Themes[path] = name
	m.st.save()
	if p, ok := m.paneFor(path); ok {
		term.StylePane(p.ID, m.termStyle(path))
	}
	m.setFlash(fmt.Sprintf("%s now uses %s · new terminals get it; tmux panes change now", m.windowTitle(path), name), false)
}

// swatch is a worktree's theme accent, for its lane.
func (m *Model) swatch(path string) []Seg {
	t, ok := m.termTheme(path)
	if !ok || !m.cfg.Agents.ColorTerminals {
		return nil
	}
	return []Seg{{T: "██", Hex: t.Accent, BG: theme.None}, s(" ", theme.FG)}
}

// accent is a worktree's theme accent ("" when themes are off), which its
// lane uses for its bar and its repository's name.
func (m *Model) accent(path string) string {
	t, ok := m.termTheme(path)
	if !ok || !m.cfg.Agents.ColorTerminals {
		return ""
	}
	return t.Accent
}

// themePreview is a theme's look: its colors on its background.
func themePreview(t wtheme.Theme) []Seg {
	return []Seg{{T: " ❯ ", Hex: t.Accent, HexBG: t.BG, B: true}, {T: "claude · ", Hex: t.FG, HexBG: t.BG}, {T: "opus", Hex: t.Accent, HexBG: t.BG}, {T: " ▌", Hex: t.Accent, HexBG: t.BG}}
}

// --- the picker ----------------------------------------------------------

type themePick struct {
	path   string            // the worktree being themed ("" = the New worktree form)
	cur    string            // its theme now
	sel    int               // into wtheme.All
	scroll int               //
	done   func(name string) // applies the choice
	back   func()            // reopens what was open before (the menu), on esc
}

func (m *Model) openThemePick(path, cur string, done func(string), back func()) {
	tp := &themePick{path: path, cur: cur, done: done, back: back}
	for i, t := range wtheme.All {
		if t.Name == cur {
			tp.sel = i
		}
	}
	title := "TERMINAL THEME"
	if path != "" {
		title += " · " + strings.ToUpper(m.windowTitle(path))
	}
	m.ov = &overlay{kind: ovThemes, title: title, border: theme.Hi, tp: tp}
}

func (m *Model) themePickRows(inner, maxH int) []Row {
	tp := m.ov.tp
	used := m.themeUse()
	page := max(4, maxH-6)
	if tp.sel < tp.scroll {
		tp.scroll = tp.sel
	}
	if tp.sel >= tp.scroll+page {
		tp.scroll = tp.sel - page + 1
	}
	rows := []Row{row(s("Each worktree's terminal windows and tmux panes get its theme; its lane's ▎ bar shows the color.", theme.Dim))}
	if !m.cfg.Agents.ColorTerminals {
		rows = append(rows, row(s("⚠ terminal colors are off · Settings → color worktree terminals", theme.Warn)))
	}
	rows = append(rows, blank())
	nw := 0
	for _, t := range wtheme.All {
		nw = max(nw, width(t.Name))
	}
	end := min(len(wtheme.All), tp.scroll+page)
	kind := ""
	for i := tp.scroll; i < end; i++ {
		t := wtheme.All[i]
		if t.Kind != kind {
			kind = t.Kind
			rows = append(rows, row(sb(strings.ToUpper(kind), theme.Dim)))
		}
		bg, mark := theme.None, "  "
		if i == tp.sel {
			bg, mark = theme.Sel, "▶ "
		}
		cur := "  "
		if t.Name == tp.cur {
			cur = "✓ "
		}
		segs := []Seg{s(mark, theme.Hi), s(cur, theme.OK), {T: "██", Hex: t.Accent, BG: theme.None}, s(" ", theme.FG), sb(padTo(t.Name, nw+2), theme.FG)}
		segs = append(segs, themePreview(t)...)
		note := "  " + t.Note
		if n := used[t.Name]; n > 0 {
			note += fmt.Sprintf(" · %s", plural(n, "worktree"))
		}
		segs = append(segs, s(note, theme.Dim))
		rows = append(rows, Row{S: segs, BG: bg, Z: zf("ovtheme", i)})
	}
	if len(wtheme.All) > page {
		rows = append(rows, row(s(fmt.Sprintf("  %d–%d of %d", tp.scroll+1, end, len(wtheme.All)), theme.Dim)))
	}
	rows = append(rows, blank())
	key := func(k, id, label string) []Seg {
		return []Seg{sb(k, theme.Hi).z("ovkey:" + id), s(" "+label+"   ", theme.Dim).z("ovkey:" + id)}
	}
	var hint []Seg
	hint = append(hint, key("↑↓", "", "select")...)
	hint = append(hint, key("⏎", "enter", "use it")...)
	hint = append(hint, key("esc", "esc", "back")...)
	return append(rows, row(hint...))
}

func (m *Model) themePickKey(k tea.KeyMsg) tea.Cmd {
	tp := m.ov.tp
	n := len(wtheme.All)
	switch k.String() {
	case "esc", "q":
		m.ov = nil
		if tp.back != nil {
			tp.back()
		}
	case "up", "k":
		tp.sel = (tp.sel - 1 + n) % n
	case "down", "j", "tab":
		tp.sel = (tp.sel + 1) % n
	case "pgup":
		tp.sel = max(0, tp.sel-8)
	case "pgdown":
		tp.sel = min(n-1, tp.sel+8)
	case "home":
		tp.sel = 0
	case "end":
		tp.sel = n - 1
	case "enter", " ", "space":
		return m.chooseTheme(tp.sel)
	}
	return nil
}

func (m *Model) chooseTheme(i int) tea.Cmd {
	tp := m.ov.tp
	if i < 0 || i >= len(wtheme.All) {
		return nil
	}
	m.ov = nil
	tp.done(wtheme.All[i].Name)
	return nil
}

// themeClick selects a row; a click on the selected row chooses it.
func (m *Model) themeClick(i int) tea.Cmd {
	tp := m.ov.tp
	if i != tp.sel {
		tp.sel = i
		return nil
	}
	return m.chooseTheme(i)
}
