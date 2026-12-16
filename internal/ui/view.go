package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/jmartinez5120/treehouse/internal/theme"
)

// View renders the whole screen.
func (m *Model) View() string {
	if m.w < 40 || m.h < 12 {
		m.zones = nil
		return "Treehouse needs at least 40×12 (now " + fmt.Sprint(m.w, "×", m.h) + ")"
	}
	m.r.zones.reset()
	bodyH := m.h - 3
	body := m.screenBody(bodyH)
	// A pop-up draws over a blurred (dimmed, monochrome) copy of what is
	// behind it, so the eye goes to the pop-up. The copy has no click zones:
	// pop-ups are modal.
	if m.nw != nil {
		box, w := m.viewNewWT(m.w, bodyH)
		body = spliceBox(m.blur(body), box, w, m.w, bodyH)
	}
	if m.ov != nil {
		body = m.renderOverlay(m.blur(body), m.w, bodyH)
	}
	out := make([]string, 0, m.h)
	out = append(out, m.header())
	out = append(out, body...)
	out = append(out, m.statusLine())
	out = append(out, m.footer())
	out, m.zones = scanZones(out, m.r.zones.ids)
	return strings.Join(out, "\n")
}

// screenBody renders the current screen, exactly bodyH lines.
func (m *Model) screenBody(bodyH int) []string {
	var body []string
	switch {
	case m.scr == scrBridge:
		body = m.viewBridge(m.w, bodyH)
	case m.scr == scrAgents:
		body = m.viewAgents(m.w, bodyH)
	case m.scr == scrPRs:
		body = m.viewPRs(m.w, bodyH)
	case m.scr == scrCI:
		body = m.viewCI(m.w, bodyH)
	case m.scr == scrSettings:
		body = m.viewSettings(m.w, bodyH)
	}
	for len(body) < bodyH {
		body = append(body, m.r.line(blank(), m.w, theme.BG))
	}
	return body[:bodyH]
}

// blur redraws lines in the faint line color on the background: the text
// stays readable as shapes, nothing competes with the pop-up.
func (m *Model) blur(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = m.r.line(Row{S: []Seg{s(ansi.Strip(l), theme.Line)}, BG: theme.BG}, m.w, theme.BG)
	}
	return out
}

// spliceBox centers a box of width w over the body.
func spliceBox(body, box []string, w, bw, bh int) []string {
	top := max(0, (bh-len(box))/2)
	left := max(0, (bw-w)/2)
	out := append([]string(nil), body...)
	for i, l := range box {
		if y := top + i; y < len(out) {
			out[y] = spliceLine(out[y], l, left, w, bw)
		}
	}
	return out
}

func spliceLine(under, over string, left, w, total int) string {
	return ansi.Truncate(under, left, "") + over + ansi.TruncateLeft(under, left+w, "")
}

func (m *Model) header() string {
	tabs := []struct {
		key, name string
		s         screen
	}{{"1", "Bridge", scrBridge}, {"2", "Agents", scrAgents}, {"3", "PRs", scrPRs}, {"4", "CI", scrCI}, {",", "Settings", scrSettings}}
	segs := []Seg{s(" ", theme.FG), s("◈", theme.Hi), s(" ", theme.FG), sb("Treehouse", theme.FG)}
	segs = append(segs, m.scopeSegs()...)
	for _, t := range tabs {
		label := " " + t.key + " " + t.name + " "
		zid := zf("scr", int(t.s))
		if m.scr == t.s && m.nw == nil {
			segs = append(segs, fillb(label, theme.On, theme.FG).z(zid))
		} else {
			segs = append(segs, s(label, theme.FG).z(zid))
		}
		segs = append(segs, s(" ", theme.FG))
	}
	banner := m.updateBanner()
	var urgent []Seg // what needs you: select mode, agents waiting
	if m.selectOn {
		// Not just color: the glyph and the word say it too.
		urgent = append(urgent, fillb(" ✂ SELECT · M ", theme.On, theme.Hi).z("key:M"), s(" ", theme.Dim))
	}
	if n := m.waitingCount(); n > 0 {
		urgent = append(urgent, sb(fmt.Sprintf("◈ %d waiting on you", n), theme.Err), s(" · ", theme.Dim))
	}
	var status []Seg
	if ok, synced, errText := m.ghStatus(); ok {
		status = append(status, s("gh ", theme.Dim), s("✓", theme.OK), s(" authed · synced "+ago(synced)+" ago", theme.Dim))
		if m.ghWarn() {
			status = append(status, s(" ", theme.Dim), s("⚠", theme.Warn))
		}
	} else if len(m.repos) > 0 {
		status = append(status, s("gh ", theme.Dim), s("✗", theme.Err), s(" "+firstNonEmpty(shortErr(errText), "connecting…"), theme.Dim))
	}
	status = append(status, s(fmt.Sprintf(" · %s · %s live · %s ", plural(len(m.allWTs()), "worktree"), plural(len(m.liveSessions()), "agent"), time.Now().Format("15:04")), theme.Dim))
	join := func(parts ...[]Seg) []Seg {
		var out []Seg
		for _, p := range parts {
			out = append(out, p...)
		}
		if n := len(out); n > 0 && out[n-1].T == " · " {
			out[n-1].T = " " // nothing follows the separator
		}
		return out
	}
	right := join(banner, urgent, status)
	// With an update notice, the tabs stay whole: the status text goes
	// first, then what's urgent; the notice stays.
	if len(banner) > 0 {
		for _, try := range [][]Seg{right, join(banner, urgent, []Seg{s(time.Now().Format("15:04")+" ", theme.Dim)}), join(banner, urgent), banner} {
			right = try
			if segsWidth(segs)+segsWidth(try)+1 <= m.w {
				break
			}
		}
	}
	return m.r.line(Row{S: segs, BG: theme.Panel, Right: right}, m.w, theme.Panel)
}

func shortErr(e string) string {
	if len(e) > 40 {
		return e[:39] + "…"
	}
	return e
}

type key struct{ k, label string }

func (m *Model) footerKeys() ([]key, string) {
	if m.nw != nil && m.nw.pick != nil {
		return []key{{"type", "filter"}, {"↑↓", "move"}, {"⏎", "choose"}, {"esc", "close"}}, "CHOOSE REPOSITORY"
	}
	if m.nw != nil {
		return []key{{"tab", "next field"}, {"space", "open/close autostart"}, {"⏎", "create"}, {"^s", "create only"}, {"esc", "cancel"}}, "INSERT"
	}
	if m.ov != nil && m.ov.kind == ovPrompt || m.msgFocus {
		return []key{{"⏎", "send"}, {"esc", "cancel"}}, "INSERT"
	}
	switch m.scr {
	case scrAgents:
		return []key{{"←↑↓→", "move"}, {"⏎", "actions"}, {"F", "its terminal"}, {"i", "message"}, {"s", "stop"}, {"R", "restart"}, {"l", "full log"}, {"z", "zoom pane"}, {"n", "new worktree"}, {"M", "select text"}, {"q", "quit"}}, "NORMAL"
	case scrPRs:
		return []key{{"↑↓", "select"}, {"⏎", "open in browser"}, {"h", "hand to agent"}, {"r", "rebase"}, {"m", "merge"}, {"c", "checkout"}, {"R", "request review"}, {"d", "diff"}, {"n", "new worktree"}, {"M", "select text"}, {"q", "quit"}}, "NORMAL"
	case scrCI:
		return []key{{"↑↓", "select run"}, {"⏎", "open run"}, {"w", "watch"}, {"R", "re-run"}, {"h", "hand log to agent"}, {"l", "log"}, {"o", "open on GitHub"}, {"n", "new worktree"}, {"M", "select text"}}, "NORMAL"
	case scrSettings:
		return []key{{"tab", "next field"}, {"space", "toggle"}, {"⏎", "save"}, {"esc", "back"}}, "SETTINGS"
	}
	return []key{{"n", "new worktree"}, {"a", "add repo"}, {"O", "repos"}, {"⏎", "actions"}, {"F", "its terminal"}, {"i", "message"}, {"r", "rebase"}, {"p", "open PR"}, {"m", "merge"}, {"x", "kill agent"}, {"/", "filter"}, {"M", "select text"}, {"?", "help"}, {"q", "quit"}}, "NORMAL"
}

func (m *Model) footer() string {
	keys, mode := m.footerKeys()
	if m.selectOn {
		mode = "✂ SELECT"
	}
	segs := []Seg{s(" ", theme.On)}
	for _, k := range keys {
		id := ""
		if n := keyName(k.k); n != "" {
			id = "key:" + n
		}
		if m.nw != nil && k.k == "space" {
			id = zn("nw", int(fAuto), -1)
		}
		segs = append(segs, sb(k.k, theme.On).z(id), s(" "+k.label, theme.On).z(id), s("   ", theme.On))
	}
	right := []Seg{sb("t", theme.On).z("nexttheme"), s(" theme: "+m.th.Name, theme.On).z("nexttheme"), s("   ", theme.On), sb(mode+" ", theme.On)}
	return m.r.line(Row{S: segs, BG: theme.FG, Right: right}, m.w, theme.FG)
}

// statusLine is the events ticker (Bridge) or a flash message.
func (m *Model) statusLine() string {
	if m.flash != "" {
		fg, glyph := theme.OK, "✓ "
		if m.flashBad {
			fg, glyph = theme.Err, "✗ "
		}
		return m.r.line(Row{S: []Seg{s(" ", theme.FG), sb(glyph, fg), s(m.flash, theme.FG)}, BG: theme.Panel}, m.w, theme.Panel)
	}
	if m.scr != scrBridge || m.nw != nil {
		return m.r.line(blank(), m.w, theme.BG)
	}
	items := append([]tickerItem(nil), m.ticker...)
	for _, r := range m.repos {
		name := ""
		if len(m.repos) > 1 {
			name = r.label() + " "
		}
		for _, f := range r.gh.Feed {
			items = append(items, tickerItem{TS: f.When, Text: name + f.Text, Bad: f.Bad})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].TS.After(items[j].TS) })
	segs := []Seg{s(" ", theme.FG), sb("EVENTS ▸", theme.FG)}
	if len(items) == 0 {
		segs = append(segs, s(" waiting for activity · agents report through hooks, GitHub every "+m.cfg.PollInterval().String(), theme.Dim))
	}
	seen := map[string]bool{}
	n := 0
	for _, it := range items {
		if seen[it.Text] || n >= 10 {
			continue
		}
		seen[it.Text] = true
		if n > 0 {
			segs = append(segs, s(" ·", theme.Dim))
		}
		fg := theme.Dim
		if it.Bad {
			fg = theme.Err
		}
		segs = append(segs, s(" "+it.TS.Local().Format("15:04")+" ", theme.Dim), s(it.Text, fg))
		n++
	}
	return m.r.line(Row{S: segs, BG: theme.BG}, m.w, theme.BG)
}
