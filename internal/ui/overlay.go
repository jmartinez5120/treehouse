package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/theme"
)

type ovKind int

const (
	ovConfirm ovKind = iota
	ovPrompt
	ovText
	ovRepos  // the repositories list (repos.go)
	ovBrowse // the repository browser (browse.go)
	ovMenu   // a worktree's menu (menu.go)
	ovThemes // the terminal theme picker (termthemes.go)
	ovUpdate // a newer Treehouse release (update.go)
	ovNotice // a short message, sized to its text
)

type overlay struct {
	kind     ovKind
	title    string
	lines    []string
	diff     bool // color diff lines
	input    *textinput.Model
	hint     string
	onYes    func(m *Model) tea.Cmd
	onSubmit func(m *Model, v string) tea.Cmd
	scroll   int
	waitJob  int64
	border   theme.Tok
	sel      int    // ovRepos: selected row
	paths    bool   // ovPrompt: tab completes directories
	action   string // ovPrompt: what ⏎ does ("send" when empty)
	br       *browser
	menu     *wtMenu
	tp       *themePick
}

func confirmOverlay(title, question string, yes func(m *Model) tea.Cmd) *overlay {
	return &overlay{kind: ovConfirm, title: title, lines: []string{question}, onYes: yes, border: theme.Warn}
}

func (m *Model) promptOverlay(title, value, hint string, submit func(m *Model, v string) tea.Cmd) *overlay {
	in := textinput.New()
	in.Prompt = "› "
	in.SetValue(value)
	in.CharLimit = 8000
	in.Focus()
	in.CursorEnd()
	in.PromptStyle = m.r.style(theme.Hi, theme.BG, false, false)
	in.TextStyle = m.r.style(theme.FG, theme.BG, false, false)
	in.Cursor.Style = m.r.style(theme.BG, theme.FG, false, false)
	in.Cursor.TextStyle = m.r.style(theme.FG, theme.BG, false, false)
	return &overlay{kind: ovPrompt, title: title, input: &in, hint: hint, onSubmit: submit, border: theme.Hi}
}

// noticeOverlay is a small pop-up with a few lines of text and no choice.
func noticeOverlay(title string, lines ...string) *overlay {
	return &overlay{kind: ovNotice, title: title, lines: lines, border: theme.Warn}
}

func textOverlay(title string, text string, diff bool) *overlay {
	return &overlay{kind: ovText, title: title, lines: strings.Split(strings.TrimRight(text, "\n"), "\n"), diff: diff, border: theme.Line}
}

func (m *Model) overlayKey(k tea.KeyMsg) tea.Cmd {
	o := m.ov
	switch o.kind {
	case ovConfirm:
		switch k.String() {
		case "y", "Y", "enter":
			m.ov = nil
			if o.onYes != nil {
				return o.onYes(m)
			}
		case "n", "N", "esc", "q":
			m.ov = nil
		}
	case ovPrompt:
		switch k.Type {
		case tea.KeyEnter:
			m.ov = nil
			if o.onSubmit != nil {
				return o.onSubmit(m, o.input.Value())
			}
		case tea.KeyEsc:
			m.ov = nil
		case tea.KeyTab:
			if o.paths {
				v, hint := completeDir(o.input.Value())
				o.input.SetValue(v)
				o.input.CursorEnd()
				if hint != "" {
					o.lines = []string{hint}
				} else {
					o.lines = nil
				}
			}
		default:
			var c tea.Cmd
			*o.input, c = o.input.Update(k)
			return c
		}
	case ovRepos:
		return m.reposKey(k)
	case ovBrowse:
		return m.browseKey(k)
	case ovMenu:
		return m.menuKey(k)
	case ovThemes:
		return m.themePickKey(k)
	case ovUpdate:
		return m.updateKey(k)
	case ovNotice:
		switch k.String() {
		case "esc", "q", "enter":
			m.ov = nil
		}
	case ovText:
		page := m.h - 8
		switch k.String() {
		case "esc", "q", "enter", "l", "v", "d":
			m.ov = nil
		case "up", "k":
			o.scroll--
		case "down", "j":
			o.scroll++
		case "pgup", "b":
			o.scroll -= page
		case "pgdown", " ", "f":
			o.scroll += page
		case "g", "home":
			o.scroll = 0
		case "G", "end":
			o.scroll = len(o.lines)
		}
		o.scroll = clamp(o.scroll, 0, max(0, len(o.lines)-page))
	}
	return nil
}

// renderOverlay draws the overlay on top of the body lines.
func (m *Model) renderOverlay(body []string, bw, bh int) []string {
	o := m.ov
	w := min(bw-4, 110)
	if o.kind == ovConfirm || o.kind == ovPrompt || o.kind == ovUpdate {
		w = min(bw-4, 84)
	}
	if o.kind == ovNotice {
		w = min(bw-4, 72)
	}
	if o.kind == ovRepos || o.kind == ovBrowse {
		w = min(bw-4, 104)
	}
	if o.kind == ovMenu || o.kind == ovThemes {
		w = min(bw-4, 120) // session titles and notes need the room
	}
	if w < 20 {
		return body
	}
	var rows []Row
	h := 0
	switch o.kind {
	case ovConfirm:
		for _, l := range o.lines {
			for _, wl := range wrap(l, w-4) {
				rows = append(rows, row(s(wl, theme.FG)))
			}
		}
		rows = append(rows, blank(), row(fillb(" y ", theme.On, theme.Warn).z("ovkey:y"), s(" yes", theme.FG).z("ovkey:y"), s("    ", theme.FG), sb("n", theme.Hi).z("ovkey:n"), s(" / esc  no", theme.FG).z("ovkey:n")))
		h = len(rows) + 2
	case ovPrompt:
		o.input.Width = w - 8
		rows = append(rows, row(raw(o.input.View())))
		for _, l := range o.lines { // tab-completion candidates
			for _, wl := range wrap(l, w-4) {
				rows = append(rows, row(s(wl, theme.FG)))
			}
		}
		if o.hint != "" {
			for _, wl := range wrap(o.hint, w-4) {
				rows = append(rows, row(s(wl, theme.Dim)))
			}
		}
		rows = append(rows, row(sb("⏎", theme.Hi).z("ovkey:enter"), s(" "+firstNonEmpty(o.action, "send"), theme.Dim).z("ovkey:enter"), s("   ", theme.Dim), sb("esc", theme.Hi).z("ovkey:esc"), s(" cancel", theme.Dim).z("ovkey:esc")))
		h = len(rows) + 2
	case ovRepos:
		rows = m.reposRows(w - 4)
		h = len(rows) + 2
	case ovBrowse:
		rows = m.browseRows(w-4, bh-2)
		h = len(rows) + 2
	case ovMenu:
		rows = m.menuRows(w - 4)
		h = len(rows) + 2
	case ovThemes:
		rows = m.themePickRows(w-4, bh-2)
		h = len(rows) + 2
	case ovUpdate:
		rows = m.updateRows(w - 4)
		h = len(rows) + 2
	case ovNotice:
		for _, l := range o.lines {
			if l == "" {
				rows = append(rows, blank())
				continue
			}
			for _, wl := range wrap(l, w-4) {
				rows = append(rows, row(s(wl, theme.FG)))
			}
		}
		rows = append(rows, blank(), row(sb("esc", theme.Hi).z("ovkey:esc"), s(" close", theme.Dim).z("ovkey:esc")))
		h = len(rows) + 2
	case ovText:
		h = bh - 2
		page := h - 3
		end := min(len(o.lines), o.scroll+page)
		for _, l := range o.lines[o.scroll:end] {
			l = strings.ReplaceAll(l, "\t", "    ")
			fg := theme.Bash
			if o.diff {
				switch {
				case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "diff "):
					fg = theme.Hi
				case strings.HasPrefix(l, "+"):
					fg = theme.OK
				case strings.HasPrefix(l, "-"):
					fg = theme.Err
				case strings.HasPrefix(l, "@@"):
					fg = theme.Info
				}
			}
			rows = append(rows, row(s(l, fg)))
		}
		for len(rows) < page {
			rows = append(rows, blank())
		}
		pos := fmt.Sprintf("%d–%d of %d", min(o.scroll+1, len(o.lines)), end, len(o.lines))
		rows = append(rows, row(sb("↑↓", theme.Hi), s(" scroll  ", theme.Dim), sb("space", theme.Hi), s(" page  ", theme.Dim), sb("g/G", theme.Hi), s(" top/end  ", theme.Dim), sb("esc", theme.Hi).z("ovkey:esc"), s(" close", theme.Dim).z("ovkey:esc")).right(s(pos, theme.Dim)))
	}
	box := m.r.pane(w, h, o.border, []Seg{sb(o.title, o.border)}, rows, theme.Panel)
	top := max(0, (bh-h)/2)
	left := (bw - w) / 2
	out := append([]string(nil), body...)
	for i, l := range box {
		y := top + i
		if y >= len(out) {
			break
		}
		out[y] = spliceLine(out[y], l, left, w, bw)
	}
	return out
}
