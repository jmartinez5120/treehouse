package ui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/theme"
	"github.com/jmartinez5120/treehouse/internal/update"
)

// A newer release shows in the header (↑ v0.1.2 ready · U). U, or a click,
// opens a pop-up with what's new, the command to paste in a terminal (c
// copies it) and u to update in place. Checked at start and every 6 hours,
// unless Settings › GitHub › updates is off; a dev build never checks.

const updateEvery = 6 * time.Hour

type updState struct {
	rel        update.Release
	exe        string // the running binary
	cmd        string // what to paste in a terminal
	installing bool
	installed  bool
	err        string
}

type (
	updCheckMsg struct{}
	updFoundMsg struct {
		rel update.Release
		err error
	}
	updDoneMsg struct{ err error }
)

// updateTick schedules the next check.
func updateTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return updCheckMsg{} })
}

func (m *Model) checkUpdate() tea.Cmd {
	if !update.Valid(m.version) || !m.cfg.GitHub.CheckUpdates || (m.upd != nil && (m.upd.installing || m.upd.installed)) {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r, err := update.Latest(ctx)
		return updFoundMsg{rel: r, err: err}
	}
}

func (m *Model) onUpdateMsg(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case updCheckMsg:
		return tea.Batch(m.checkUpdate(), updateTick(updateEvery))
	case updFoundMsg:
		// A failed check (offline, rate limit) is silent: it is retried later.
		if msg.err != nil || !update.Newer(m.version, msg.rel.Version()) {
			return nil
		}
		if m.upd != nil && (m.upd.installing || m.upd.installed) {
			return nil
		}
		exe, _ := update.Executable()
		m.upd = &updState{rel: msg.rel, exe: exe, cmd: update.Command(exe)}
	case updDoneMsg:
		if m.upd == nil {
			return nil
		}
		m.upd.installing = false
		if msg.err != nil {
			m.upd.err = msg.err.Error()
			m.setFlash("update failed: "+m.upd.err, true)
			return nil
		}
		m.upd.installed, m.upd.err = true, ""
		m.setFlash("Treehouse "+m.upd.rel.Tag+" installed · restart th to use it", false)
	}
	return nil
}

// updateBanner is the header's notice, or nothing.
func (m *Model) updateBanner() []Seg {
	u := m.upd
	if u == nil {
		return nil
	}
	var b Seg
	switch {
	case u.installed:
		b = fillb(" ✓ "+u.rel.Tag+" installed · restart th ", theme.On, theme.OK)
	case u.installing:
		b = fillb(" ◐ updating to "+u.rel.Tag+"… ", theme.On, theme.Hi)
	default:
		b = fillb(" ↑ "+u.rel.Tag+" ready · U ", theme.On, theme.Hi)
	}
	return []Seg{b.z("key:U"), s(" ", theme.Dim)}
}

func (m *Model) openUpdate() {
	if m.upd == nil {
		m.setFlash("Treehouse "+firstNonEmpty(m.version, "dev")+" is the latest", false)
		return
	}
	m.ov = &overlay{kind: ovUpdate, title: "UPDATE AVAILABLE", border: theme.Hi}
}

func (m *Model) startInstall() tea.Cmd {
	u := m.upd
	if u == nil || u.installing || u.installed {
		return nil
	}
	u.installing, u.err = true, ""
	rel, exe := u.rel, u.exe
	return func() tea.Msg {
		if exe == "" {
			var err error
			if exe, err = update.Executable(); err != nil {
				return updDoneMsg{err: err}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		return updDoneMsg{err: update.Install(ctx, rel, exe)}
	}
}

func (m *Model) updateKey(k tea.KeyMsg) tea.Cmd {
	u := m.upd
	switch k.String() {
	case "esc", "q", "U":
		m.ov = nil
	case "c", "y":
		if u != nil {
			return copyText(u.cmd)
		}
	case "u", "enter":
		return m.startInstall()
	case "o":
		if u != nil && u.rel.URL != "" {
			return openURL(u.rel.URL)
		}
	}
	return nil
}

func (m *Model) updateRows(inner int) []Row {
	u := m.upd
	if u == nil {
		return []Row{row(s("Treehouse is up to date", theme.Dim))}
	}
	head := []Seg{sb("Treehouse "+u.rel.Tag, theme.FG), s(" is out · you have v"+firstNonEmpty(m.version, "dev"), theme.Dim)}
	if !u.rel.Published.IsZero() {
		head = append(head, s(" · released "+ago(u.rel.Published)+" ago", theme.Dim))
	}
	rows := []Row{row(head...)}
	if notes := releaseNotes(u.rel.Notes, 6); len(notes) > 0 {
		rows = append(rows, blank())
		for _, n := range notes {
			for _, wl := range wrap(n, inner) {
				rows = append(rows, row(s(wl, theme.FG)))
			}
		}
	}
	rows = append(rows, blank(), row(s("Paste in a terminal:", theme.Dim)),
		row(s("  $ ", theme.Dim), sb(u.cmd, theme.Bash).z("ovkey:c"), s("   ", theme.Dim), sb("c", theme.Hi).z("ovkey:c"), s(" copy", theme.Dim).z("ovkey:c")),
		blank())
	switch {
	case u.installing:
		rows = append(rows, row(sb("◐", theme.Hi), s(" downloading "+u.rel.Tag+" and checking its checksum…", theme.FG)))
	case u.installed:
		rows = append(rows, row(sb("✓", theme.OK), s(" installed "+u.rel.Tag+" · restart th to use it", theme.FG)))
	case u.err != "":
		for i, wl := range wrap("update failed: "+u.err, inner-2) {
			g := sb("✗", theme.Err)
			if i > 0 {
				g = s(" ", theme.Err)
			}
			rows = append(rows, row(g, s(" "+wl, theme.FG)))
		}
		rows = append(rows, row(s("  nothing was changed · try the command above", theme.Dim)))
	}
	var keys []Seg
	if !u.installing && !u.installed {
		label := " u update now "
		if u.err != "" {
			label = " u try again "
		}
		keys = append(keys, fillb(label, theme.On, theme.Hi).z("ovkey:u"), s("   ", theme.Dim))
	}
	keys = append(keys, sb("c", theme.Hi).z("ovkey:c"), s(" copy command   ", theme.Dim).z("ovkey:c"))
	if u.rel.URL != "" {
		keys = append(keys, sb("o", theme.Hi).z("ovkey:o"), s(" release notes   ", theme.Dim).z("ovkey:o"))
	}
	closeLabel := " later"
	if u.installed {
		closeLabel = " close"
	}
	keys = append(keys, sb("esc", theme.Hi).z("ovkey:esc"), s(closeLabel, theme.Dim).z("ovkey:esc"))
	return append(rows, blank(), row(keys...))
}

// releaseNotes is the first n lines of a release body worth showing: the
// changelog entries, without markdown headings or commit hashes.
func releaseNotes(body string, n int) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "**Full Changelog") {
			continue
		}
		if t, ok := strings.CutPrefix(l, "* "); ok {
			l = t
		} else if t, ok := strings.CutPrefix(l, "- "); ok {
			l = t
		}
		// goreleaser: "f277e07 Nest subagent worktrees…"
		if f, rest, ok := strings.Cut(l, " "); ok && len(f) >= 7 && len(f) <= 40 && isHex(f) {
			l = rest
		}
		out = append(out, "• "+l)
		if len(out) == n {
			break
		}
	}
	return out
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}
