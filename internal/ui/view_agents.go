package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

func (m *Model) selectedAgent() *Session {
	ss := m.agentSessions()
	if len(ss) == 0 {
		return nil
	}
	return ss[clamp(m.agSel, 0, len(ss)-1)]
}

func (m *Model) agentCols() int {
	if m.w >= 100 {
		return 2
	}
	return 1
}

func (m *Model) viewAgents(W, H int) []string {
	ss := m.agentSessions()
	out := []string{m.r.line(m.agentSummary(ss), W, theme.BG), m.r.line(rule(W, theme.Line), W, theme.BG)}
	H -= 2
	if len(ss) == 0 {
		rows := []Row{row(s("no agent sessions yet", theme.Dim)), blank(),
			row(sb("n", theme.Hi), s(" new worktree with an agent  ·  ", theme.Dim), sb("1", theme.Hi), s(" Bridge, then ⏎ on a worktree to start one", theme.Dim)),
			blank(), row(s("Claude Code sessions report through hooks Treehouse installs in each worktree", theme.Dim)),
			row(s("(or run `th install-hooks --global` once to see every session).", theme.Dim))}
		return append(out, m.r.pane(W, H, theme.BAgent, []Seg{sb("AGENTS", theme.Agent)}, rows, theme.BG)...)
	}
	sel := clamp(m.agSel, 0, len(ss)-1)
	if m.zoom {
		return append(out, m.sessionPane(ss[sel], W, H, true)...)
	}
	cols := m.agentCols()
	rowsVisible := 2
	if H < 24 {
		rowsVisible = 1
	}
	ph := H / rowsVisible
	firstRow := 0
	if r := sel / cols; r >= rowsVisible {
		firstRow = r - rowsVisible + 1
	}
	for r := firstRow; r < firstRow+rowsVisible; r++ {
		h := ph
		if r == firstRow+rowsVisible-1 {
			h = H - ph*(rowsVisible-1)
		}
		var colsOut [][]string
		for c := 0; c < cols; c++ {
			w := W / cols
			if c == cols-1 {
				w = W - (W/cols)*(cols-1)
			}
			i := r*cols + c
			if i < len(ss) {
				colsOut = append(colsOut, m.r.zoneLines(zf("ag", i), m.sessionPane(ss[i], w, h, i == sel)))
			} else {
				colsOut = append(colsOut, m.r.zoneLines("key:n", m.freeSlotPane(len(ss), w, h)))
			}
		}
		out = append(out, hjoin(colsOut...)...)
	}
	return out
}

func (m *Model) agentSummary(ss []*Session) Row {
	var running, waiting, errored, idle int
	var idleNames []string
	y, mo, d := time.Now().Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
	var tok int64
	var cost float64
	tools := 0
	for _, s := range ss {
		switch {
		case s.State == stWait:
			waiting++
		case s.State == stRunning:
			running++
		case s.State == stError:
			errored++
		default:
			idle++
			if w := m.wtByPath(s.Worktree); w != nil {
				idleNames = append(idleNames, w.Branch)
			}
		}
	}
	for _, s := range m.sessions {
		if s.LastEvent.Before(midnight) {
			continue
		}
		tok += s.In + s.Out
		cost += s.Cost
		for _, t := range s.tool {
			if t.After(midnight) {
				tools++
			}
		}
	}
	prs, commits := 0, 0
	for _, p := range m.allPRs() {
		if p.Created.After(midnight) {
			prs++
		}
	}
	for _, r := range m.repos {
		commits += r.git.Commits
	}
	segs := []Seg{sb(fmt.Sprintf(" %s", strings.ToUpper(plural(len(ss), "session"))), theme.FG), s("   ", theme.FG),
		s(fmt.Sprintf("● %d working", running), theme.OK), s("   ", theme.FG),
		s(fmt.Sprintf("◈ %d waiting on you", waiting), theme.Err), s("   ", theme.FG),
		s(fmt.Sprintf("■ %d errored", errored), theme.Err), s("   ", theme.FG)}
	idleT := fmt.Sprintf("○ %d idle", idle)
	if len(idleNames) > 0 && len(idleNames) <= 2 {
		idleT += " (" + strings.Join(idleNames, ", ") + ")"
	}
	segs = append(segs, s(idleT, theme.Dim))
	right := []Seg{s("today ", theme.Dim), s(tokens(tok), theme.FG), s(" tokens · ", theme.Dim), s(money(cost), theme.FG),
		s(" · ", theme.Dim), s(fmt.Sprint(tools), theme.FG), s(" tool calls · ", theme.Dim), s(fmt.Sprint(commits), theme.FG),
		s(" commits · ", theme.Dim), s(fmt.Sprint(prs), theme.FG), s(" PRs opened ", theme.Dim)}
	return Row{S: segs, BG: theme.None, Right: right}
}

func (m *Model) sessionPane(sess *Session, w, h int, selected bool) []string {
	wt := m.wtByPath(sess.Worktree)
	branch := "?"
	if wt != nil {
		branch = wt.Branch
	}
	inner := w - 4
	border := theme.BAgent
	state := "running"
	switch {
	case sess.State == stError:
		border, state = theme.Err, "error"
	case sess.State == stWait:
		border, state = theme.Err, "wait"
	case sess.State == stIdle:
		state = sessionLaneState(sess) // idle, or script while a background job runs
	case sess.State == stExited:
		state = "done"
	}
	var title []Seg
	if selected {
		title = append(title, sb("▶ ", theme.WT))
	}
	if wt != nil && len(m.repos) > 1 {
		title = append(title, sb(wt.R.repo.Name, m.repoTok(wt.R)), s(" · ", theme.Dim))
		title = append(title, m.swatch(wt.Path)...)
	}
	title = append(title, sb(branch, theme.WT))
	var meta string
	switch {
	case sess.State == stError || sess.State == stExited:
		meta = fmt.Sprintf("%s · %s · %s at %s · ran %s", sess.Provider, firstNonEmpty(sess.shortModel(), "—"), firstNonEmpty(sess.Reason, sess.State),
			firstTime(sess.Ended, sess.LastEvent).Local().Format("15:04"), dur(firstTime(sess.Ended, sess.LastEvent).Sub(sess.Started)))
	case sess.Provider == "codex":
		meta = fmt.Sprintf("codex · %s · thread %s · %s", firstNonEmpty(sess.Model, "—"), sess.shortID(), clock(time.Since(sess.Started)))
	default:
		pid := sess.Pid
		if p, ok := m.paneFor(sess.Worktree); ok && pid == 0 {
			pid = p.Pid
		}
		meta = fmt.Sprintf("%s · %s", sess.Provider, firstNonEmpty(sess.shortModel(), "—"))
		if pid > 0 {
			meta += fmt.Sprintf(" · pid %d", pid)
		}
		meta += " · " + clock(time.Since(sess.Started))
	}
	rows := []Row{row(s(meta, theme.Dim)).right(m.badge(state)...)}
	cost := "—"
	if sess.CostKnown {
		cost = money(sess.Cost)
	}
	met := []Seg{s("tokens ", theme.Dim), s(tokens(sess.In)+" / "+tokens(sess.Out)+"  ", theme.FG), s("cost ", theme.Dim), s(cost+"  ", theme.FG),
		s("tools ", theme.Dim), s(fmt.Sprintf("%d  ", sess.Tools), theme.FG), s("files ", theme.Dim), s(fmt.Sprintf("%d  ", len(sess.Files)), theme.FG), s("ctx ", theme.Dim)}
	rows = append(rows, row(append(met, ctxBar(sess.ctxPct())...)...))
	if w := m.wtByPath(sess.Worktree); w != nil {
		// Where the agent is now, and the branches it made on the way.
		on := []Seg{s("on ", theme.Dim), s(firstNonEmpty(w.Branch, "(detached)"), theme.FG)}
		if side := m.sideSummary(w, inner-segsWidth(on)-3); side != nil {
			on = append(append(on, s(" · ", theme.Dim)), side...)
		}
		rows = append(rows, row(on...))
	}
	rows = append(rows, jobRows(sess, inner)...)
	rows = append(rows, rule(inner, theme.Line))
	logH := h - 2 - len(rows) - 1
	start := max(0, len(sess.Log)-logH)
	for _, ev := range sess.Log[start:] {
		rows = append(rows, logRow(ev))
	}
	for len(rows) < h-3 {
		rows = append(rows, blank())
	}
	rows = rows[:h-3]
	idx := -1
	for i, x := range m.agentSessions() {
		if x == sess {
			idx = i
		}
	}
	btn := func(k, key, label string, tok theme.Tok) []Seg {
		id := "agkey:" + strconv.Itoa(idx) + ":" + key
		return []Seg{sb(k, tok).z(id), s(label, tok).z(id)}
	}
	switch state {
	case "wait":
		segs := []Seg{s(fmt.Sprintf("◈ waiting on you %s · %s · ", waitFor(time.Since(sess.NowSince)), firstNonEmpty(sess.Now, "needs input")), theme.Err)}
		segs = append(segs, btn("⏎", "enter", " then a attaches to answer", theme.Err)...)
		rows = append(rows, rowBG(theme.Sel, segs...))
	case "error":
		segs := btn("r", "r", " resume with summary", theme.Err)
		segs = append(segs, s(" · ", theme.Err))
		segs = append(segs, btn("c", "c", " compact & restart", theme.Err)...)
		segs = append(segs, s(" · ", theme.Err))
		segs = append(segs, btn("x", "x", " discard worktree", theme.Err)...)
		rows = append(rows, rowBG(theme.Sel, segs...))
	default:
		now := firstNonEmpty(sess.Now, sess.State)
		if sess.State == stRunning && strings.HasPrefix(now, "running ") {
			now += fmt.Sprintf(" (%s)", dur(time.Since(sess.NowSince)))
		}
		segs := []Seg{s("now: ", theme.Dim), s(now, theme.FG)}
		if wt != nil {
			segs = append(segs, s(fmt.Sprintf(" · ↑%d ↓%d", wt.Ahead, wt.Behind), theme.Dim))
			if p := m.prFor(wt); p != nil {
				t := fmt.Sprintf(" · PR #%d", p.Number)
				if p.ReviewDecision == "APPROVED" {
					t += " ✓ approved"
				}
				segs = append(segs, s(t, theme.Dim))
			} else {
				segs = append(segs, s(" · no PR yet", theme.Dim))
			}
		}
		rows = append(rows, rowBG(theme.Panel, segs...))
	}
	if selected && border == theme.BAgent {
		border = theme.Agent
	}
	return m.r.pane(w, h, border, title, rows, theme.BG)
}

// sessionLogText is the full log for the l overlay.
func sessionLogText(s *Session) string {
	var b strings.Builder
	for _, ev := range s.Log {
		tag, _, _ := tagFor(ev)
		d := ev.Detail
		switch ev.Kind {
		case event.Edit:
			d += fmt.Sprintf(" +%d −%d", ev.Added, ev.Removed)
		case event.Write:
			d += fmt.Sprintf(" +%d", ev.Added)
		}
		fmt.Fprintf(&b, "%s  %-6s %s\n", ev.TS.Local().Format("15:04:05"), tag, d)
	}
	if b.Len() == 0 {
		return "(no activity)"
	}
	return b.String()
}

// freeSlotPane fills an unused grid cell, so an empty spot reads as room for
// another agent rather than a rendering gap.
func (m *Model) freeSlotPane(n, w, h int) []string {
	live := len(m.liveSessions())
	max := m.cfg.Agents.MaxLive
	rows := []Row{blank(),
		row(s("○ ", theme.Dim), s("free slot", theme.Dim)),
		blank(),
		row(sb("n", theme.Hi), s(" new worktree with an agent", theme.Dim)),
		row(s(fmt.Sprintf("%d of %d live agents · extra ones queue", live, max), theme.Dim)),
	}
	return m.r.pane(w, h, theme.Line2, []Seg{s("—", theme.Dim)}, rows, theme.BG)
}
