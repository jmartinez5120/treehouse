package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// lanes returns the worktrees in display order (filtered and sorted).
func (m *Model) lanes() []*WT {
	var out []*WT
	for _, w := range m.allWTs() {
		if m.filter != "" && !strings.Contains(strings.ToLower(w.R.label()+" "+w.Branch+" "+w.Path), strings.ToLower(m.filter)) {
			continue
		}
		out = append(out, w)
	}
	rank1 := func(w *WT) int {
		switch st := m.laneState(w); {
		case st == "wait":
			return 0
		case st == "error":
			return 1
		case m.hasConflict(w):
			return 2 // still sorted up, without hiding the agent's state
		case st == "running", st == "script":
			return 3
		}
		return 4
	}
	// A sub-worktree is listed under its parent, so a family sorts by its
	// most urgent member: a waiting child still brings it to the top.
	kids := map[string][]*WT{}
	for _, w := range out {
		if w.Parent != "" {
			kids[w.Parent] = append(kids[w.Parent], w)
		}
	}
	rank := func(w *WT) int {
		r := rank1(w)
		for _, c := range kids[w.Path] {
			r = min(r, rank1(c))
		}
		return r
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if m.sortBy == "repo" && a.R != b.R {
			// Grouped by repository, each with its base checkout last.
			return strings.ToLower(a.R.repo.Name) < strings.ToLower(b.R.repo.Name)
		}
		if a.IsMain != b.IsMain {
			return !a.IsMain
		}
		if m.sortBy == "name" {
			if a.Branch != b.Branch {
				return a.Branch < b.Branch
			}
			return a.R.repo.Name < b.R.repo.Name
		}
		// Anything waiting on you stays on top, whatever else is moving.
		if wa, wb := rank(a) == 0, rank(b) == 0; wa != wb {
			return wa
		}
		switch m.sortBy {
		case "state":
			if rank(a) != rank(b) {
				return rank(a) < rank(b)
			}
		}
		return m.lastActivity(a).After(m.lastActivity(b))
	})
	return orderWithChildren(out)
}

func (m *Model) lastActivity(w *WT) time.Time {
	if s := m.sessionFor(w.Path); s != nil {
		return s.LastEvent
	}
	if l := m.st.Launches[w.Path]; l != nil {
		return l.Created
	}
	return time.Time{}
}

func (m *Model) selectedWT() *WT {
	ls := m.lanes()
	if len(ls) == 0 {
		return nil
	}
	return ls[clamp(m.sel, 0, len(ls)-1)]
}

// laneState: wait | error | conflict | running | idle | queued | base | none
func (m *Model) laneState(w *WT) string {
	s := m.sessionFor(w.Path)
	if w.IsMain {
		// The base checkout reports its agent like any lane; with none, BASE.
		if s == nil {
			return "base"
		}
		return sessionLaneState(s)
	}
	// The corner is the agent's state only. A conflict is about the branch:
	// it shows on the lane's PR line and in the GIT ─ GITHUB pane.
	if s != nil && s.State == stError {
		return "error"
	}
	if l := m.st.Launches[w.Path]; l != nil && l.Queued {
		return "queued"
	}
	if s != nil {
		return sessionLaneState(s)
	}
	return "none"
}

// hasConflict says whether the worktree's branch conflicts with its base,
// locally or as GitHub reports it for the PR.
func (m *Model) hasConflict(w *WT) bool {
	if w.IsMain {
		return false
	}
	if w.Conflict != nil {
		return true
	}
	p := m.prFor(w)
	return p != nil && p.State == "OPEN" && p.Mergeable == "CONFLICTING"
}

func sessionLaneState(s *Session) string {
	switch s.State {
	case stRunning:
		return "running"
	case stWait:
		return "wait"
	case stIdle:
		if len(s.Jobs) > 0 {
			return "script" // its turn is over, but it waits on a background job
		}
		return "idle"
	case stError:
		return "error"
	}
	return "done"
}

func (m *Model) badge(state string) []Seg {
	switch state {
	case "error":
		return []Seg{sb("■ ERROR", theme.Err)}
	case "running":
		return []Seg{sb("● WORKING", theme.OK)}
	case "wait":
		return []Seg{sb("◈ WAITING", theme.Err)}
	case "idle":
		return []Seg{sb("○ IDLE", theme.Dim)}
	case "script":
		return []Seg{sb("◷ SCRIPT", theme.Info)}
	case "queued":
		return []Seg{sb("○ QUEUED", theme.Dim)}
	case "done":
		return []Seg{sb("○ DONE", theme.Dim)}
	case "base":
		return []Seg{sb("BASE", theme.Dim)}
	}
	return []Seg{s("○ no agent", theme.Dim)}
}

func (m *Model) viewBridge(W, H int) []string {
	switch {
	case W >= 140:
		lw := clamp(W*30/100, 44, 56)
		rw := clamp(W*28/100, 40, 52)
		cw := W - lw - rw
		return hjoin(m.paneWorktrees(lw, H), m.paneAgent(cw, H), m.paneGit(rw, H))
	case W >= 96:
		lw := clamp(W*40/100, 40, 52)
		cw := W - lw
		ah := H * 58 / 100
		right := append(m.paneAgent(cw, ah), m.paneGit(cw, H-ah)...)
		return hjoin(m.paneWorktrees(lw, H), right)
	}
	th := H * 45 / 100
	return append(m.paneWorktrees(W, th), m.paneAgent(W, H-th)...)
}

func (m *Model) paneWorktrees(w, h int) []string {
	ls := m.lanes()
	inner := w - 4
	sel := clamp(m.sel, 0, max(0, len(ls)-1))
	room := max(1, h-3) // rows above the hint
	guides := treeGuides(ls)
	draw := func(i int) []Row {
		g := guides[i]
		bar, hasBar := m.laneBar(ls[i])
		lane := m.laneRows(ls[i], i == sel, inner-btoi(hasBar)-width(g.first), g.nested)
		for k := range lane {
			lane[k].Z = zf("wt", i)
			if hasBar {
				lane[k].S = append([]Seg{bar}, lane[k].S...)
			}
			if g.first != "" {
				pre := g.rest
				if k == 0 {
					pre = g.first
				}
				lane[k].S = append([]Seg{s(pre, theme.Dim)}, lane[k].S...)
			}
		}
		if len(lane) > room {
			cut := lane[room-1]
			cut.S = []Seg{s(fmt.Sprintf("… +%d more lines", len(lane)-room+1), theme.Dim)}
			lane = append(lane[:room-1], cut)
		}
		return lane
	}
	// Lanes differ in height (one line per branch). Start as far up as keeps
	// the selected lane whole, and fill what is left below it.
	first := sel
	var above [][]Row // lanes first..sel
	if len(ls) > 0 {
		above = [][]Row{draw(sel)}
		for used := len(above[0]); first > 0; first-- {
			l := draw(first - 1)
			if used += len(l) + 1; used > room {
				break
			}
			above = append([][]Row{l}, above...)
		}
	}
	var rows []Row
	hidden := len(ls)
	for i := first; i < len(ls) && len(rows) < room; i++ {
		g := guides[i]
		var lane []Row
		if i <= sel {
			lane = above[i-first]
		} else {
			lane = draw(i)
		}
		if g.above != "" && len(rows) > 0 {
			// The gap over a sub-worktree carries its parent's line down to it.
			rows[len(rows)-1] = row(s(g.above, theme.Dim))
		}
		rows = append(rows, lane...)
		if len(rows) <= room {
			hidden-- // all of it is shown
		}
		rows = append(rows, blank())
	}
	switch {
	case len(m.repos) == 0:
		rows = append(rows, row(s("No repositories yet.", theme.FG)), blank(),
			row(sb("a", theme.Hi).z("onboard"), s(" add repositories", theme.FG).z("onboard")),
			row(s("or run th inside one · th add <dir>", theme.Dim)), blank(),
			row(s("Agents in any repository show up here once", theme.Dim)),
			row(s("their hooks report (th install-hooks --global).", theme.Dim)))
	case len(ls) == 0 && m.filter != "":
		rows = append(rows, row(s("no worktree matches "+m.filter+" · / then ⏎ clears", theme.Dim)))
	case len(ls) == 0:
		rows = append(rows, row(s("no worktrees", theme.Dim)))
	}
	for len(rows) < room {
		rows = append(rows, blank())
	}
	rows = rows[:room]
	hint := "/ filter · s sort: " + m.sortBy + " · ⏎ actions"
	if m.filter != "" {
		hint = "/ filter: " + m.filter + " · s sort: " + m.sortBy + " · ⏎ actions"
	}
	if hidden > 0 {
		hint += fmt.Sprintf(" · %d more ↓", hidden)
	}
	rows = append(rows, row(s(hint, theme.Dim)))
	title := []Seg{sb("WORKTREES", theme.WT), s(fmt.Sprintf(" (%d)", len(m.allWTs())), theme.Dim)}
	if len(m.repos) > 1 {
		title = append(title, s(" · "+plural(len(m.repos), "repo"), theme.Dim))
	}
	return m.r.pane(w, h, theme.BWT, title, rows, theme.BG)
}

func (m *Model) laneRowsBase(wt *WT, selected bool, inner int, nested bool) []Row {
	bg := theme.None
	if selected {
		bg = theme.Sel
	}
	mark, nameTok := "  ", theme.FG
	if selected {
		mark, nameTok = "▶ ", theme.WT
	}
	name := wt.Branch
	if name == "" {
		name = "(detached " + wt.HeadShort + ")"
	}
	sess := m.sessionFor(wt.Path)
	title := []Seg{sb(mark, nameTok)}
	if len(m.repos) > 1 {
		// Several repositories: say which one, since branch names repeat.
		title = append(title, sb(wt.R.repo.Name, m.repoTok(wt.R)), s(" ", theme.FG))
	}
	if wt.Parent != "" && !nested {
		title = append(title, s("↳ ", theme.Agent)) // a sub-worktree whose parent is filtered out
	}
	title = append(title, sb(name, nameTok))
	r1 := Row{S: title, BG: bg, Right: m.badge(m.laneState(wt))}
	if wt.IsMain && sess != nil {
		r1.Right = append([]Seg{s("base · ", theme.Dim)}, r1.Right...)
	}
	if wt.IsMain {
		r2 := Row{S: []Seg{s(fmt.Sprintf("%s @ %s · fetched %s ago", wt.R.git.BaseRef, wt.R.git.BaseShort, ago(wt.R.git.Fetched)), theme.Dim)}, BG: bg}
		var prs []string
		for _, c := range wt.R.git.BaseToday {
			if mm := rePRRef.FindStringSubmatch(c.Subject); mm != nil {
				prs = append(prs, "#"+mm[1])
			}
		}
		t := fmt.Sprintf("+%s today", plural(len(wt.R.git.BaseToday), "commit"))
		if len(prs) > 0 {
			t += " (" + strings.Join(prs, ", ") + ")"
		}
		r3 := Row{S: []Seg{s(t, theme.FG)}, BG: bg}
		m1, u, _ := wt.Status.Counts()
		if sess != nil {
			// line 2 agent · line 3 base + dirty files · line 4 activity
			base := fmt.Sprintf("%s @ %s · %s", wt.R.git.BaseRef, wt.R.git.BaseShort, t)
			if m1+u > 0 {
				base += fmt.Sprintf(" · %d dirty", m1+u)
			}
			return []Row{r1, {S: []Seg{s(m.sessionLine(wt, sess), theme.Dim)}, BG: bg}, {S: []Seg{s(base, theme.FG)}, BG: bg}, m.activityRow(wt, sess, bg)}
		}
		r4 := Row{S: []Seg{s(config.Tilde(wt.Path), theme.Dim)}, BG: bg}
		if m1+u > 0 {
			r4 = Row{S: []Seg{s(fmt.Sprintf("%d files dirty · %s", m1+u, config.Tilde(wt.Path)), theme.Dim)}, BG: bg}
		}
		return []Row{r1, r2, r3, r4}
	}
	r2 := Row{S: []Seg{s(m.sessionLine(wt, sess), theme.Dim)}, BG: bg}
	// line 3: PR · checks · review · ahead/behind
	r3 := Row{S: m.prSummary(wt), BG: bg}
	return []Row{r1, r2, r3, m.activityRow(wt, sess, bg)}
}

// laneGuide is the tree drawing left of a lane listed under its parent:
// first goes on its title row, rest on its other rows, above on the blank
// row over it.
type laneGuide struct {
	first, rest, above string
	nested             bool
}

// treeGuides draws sub-worktrees as a tree under their parent lanes,
// which orderWithChildren has already put right after them:
//
//	main
//	│
//	├─ child
//	│  …
//	│
//	└─ last child
//	   └─ grandchild
func treeGuides(ls []*WT) []laneGuide {
	at := map[string]int{}
	for i, w := range ls {
		at[w.Path] = i
	}
	parent := func(i int) int {
		if p, ok := at[ls[i].Parent]; ok && ls[i].Parent != "" && p < i {
			return p
		}
		return -1
	}
	// last[i]: no later lane has the same parent, so no line goes on past it.
	last := make([]bool, len(ls))
	for i := range ls {
		last[i] = true
		for j := i + 1; j < len(ls); j++ {
			if parent(j) == parent(i) && parent(i) >= 0 {
				last[i] = false
				break
			}
		}
	}
	out := make([]laneGuide, len(ls))
	for i := range ls {
		if parent(i) < 0 {
			continue
		}
		// Columns for the ancestors above the parent level, outermost first.
		var outer string
		for a := parent(i); parent(a) >= 0; a = parent(a) {
			if last[a] {
				outer = "   " + outer
			} else {
				outer = "│  " + outer
			}
		}
		g := laneGuide{nested: true, above: outer + "│"}
		if last[i] {
			g.first, g.rest = outer+"└─ ", outer+"   "
		} else {
			g.first, g.rest = outer+"├─ ", outer+"│  "
		}
		out[i] = g
	}
	return out
}

// laneRows is a lane: its rows, plus a ⑂ line for each branch agents made in
// it and, for a sub-worktree, where it came from.
func (m *Model) laneRows(wt *WT, selected bool, inner int, nested bool) []Row {
	rows := m.laneRowsBase(wt, selected, inner, nested)
	bg := theme.None
	if selected {
		bg = theme.Sel
	}
	rows = append(rows, m.sideLines(wt, inner, bg)...)
	if wt.Orphan {
		rows = append(rows, Row{S: []Seg{s("⚠ its parent worktree was deleted · ⏎ then D removes it", theme.Warn)}, BG: bg})
	}
	if wt.Parent != "" && !nested { // nested lanes show it with tree lines
		if p := m.wtByPath(wt.Parent); p != nil {
			rows = append(rows, Row{S: []Seg{s("↳ sub-worktree of ", theme.Dim), s(firstNonEmpty(p.Branch, filepath.Base(p.Path)), theme.Agent)}, BG: bg})
		}
	}
	return rows
}

// sessionLine is a lane's line 2: provider · model · elapsed · tool calls.
func (m *Model) sessionLine(wt *WT, sess *Session) string {
	var l2 string
	switch {
	case sess == nil:
		if l := m.st.Launches[wt.Path]; l != nil && l.Queued {
			l2 = providerName(l.Provider) + " · queued · starts when a slot frees up"
		} else if l != nil && l.Provider == "shell" {
			l2 = "shell only · " + config.Tilde(wt.Path)
		} else {
			l2 = "no agent · ⏎ to start one or open a terminal"
		}
	case sess.State == stError:
		l2 = fmt.Sprintf("%s · %s · %s ago", sess.provModel(), firstNonEmpty(sess.Reason, "error"), ago(firstTime(sess.Ended, sess.LastEvent)))
	case sess.State == stExited:
		l2 = fmt.Sprintf("%s · %s %s ago · %s", sess.provModel(), firstNonEmpty(sess.Reason, "ended"), ago(firstTime(sess.Ended, sess.LastEvent)), plural(sess.Tools, "tool call"))
	case sess.State == stIdle && len(sess.Jobs) > 0:
		l2 = fmt.Sprintf("%s · waiting on %s · %s", sess.provModel(), plural(len(sess.Jobs), "background job"), dur(time.Since(sess.Jobs[0].Started)))
	case sess.State == stIdle:
		l2 = fmt.Sprintf("%s · done %s ago · idle", sess.provModel(), ago(sess.LastEvent))
	default:
		parts := []string{sess.provModel()}
		parts = append(parts, dur(time.Since(sess.Started)), plural(sess.Tools, "tool call"))
		l2 = strings.Join(parts, " · ")
	}
	return l2
}

// activityRow is a lane's line 4: sparkline + what the agent is doing now.
func (m *Model) activityRow(wt *WT, sess *Session, bg theme.Tok) Row {
	var r4 Row
	if sess != nil {
		sp := spark(sess.activity(13, time.Now()), theme.Agent)
		now := sess.Now
		if sess.State == stIdle || sess.State == stExited {
			now = firstNonEmpty(map[bool]string{true: sess.Reason}[sess.State == stExited], "idle")
		}
		if j := sess.oldestJob(); j != nil && sess.State == stIdle {
			now = "◷ " + j.Desc
		}
		if sess.State == stError {
			now = firstNonEmpty(sess.Reason, "error")
		}
		r4 = Row{S: append(sp, s("  "+now, theme.Dim)), BG: bg}
	} else {
		r4 = Row{S: []Seg{s(strings.Repeat("▁", 13), theme.Line), s("  "+config.Tilde(wt.Path), theme.Dim)}, BG: bg}
	}
	return r4
}

func providerName(p string) string {
	if p == "shell" {
		return "shell"
	}
	return p
}

func firstTime(ts ...time.Time) time.Time {
	for _, t := range ts {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// prLabel is a PR's number and state in the state's color.
func prLabel(p *gh.PR) Seg {
	t := fmt.Sprintf("PR #%d", p.Number)
	switch {
	case p.State == "MERGED":
		return sb(t+" MERGED", theme.Merged)
	case p.State != "OPEN":
		return s(t+" "+strings.ToLower(p.State), theme.FG)
	case p.Draft:
		return sb(t+" draft", theme.Approve)
	}
	return sb(t, theme.OK)
}

// prStatus is a PR's own state: "PR #412 draft · ● checks 2/3 · ✓ approved".
func prStatus(p *gh.PR) []Seg {
	segs := []Seg{prLabel(p)}
	add := func(x Seg) { segs = append(segs, s(" · ", theme.FG), x) }
	pass, fail, running, total := p.CheckCounts()
	switch {
	case total == 0:
	case fail > 0:
		add(s(fmt.Sprintf("✗ %d/%d", pass, total), theme.Err))
	case running > 0:
		add(s(fmt.Sprintf("● checks %d/%d", pass, total), theme.Info))
	default:
		add(s(fmt.Sprintf("✓ %d/%d", pass, total), theme.OK))
	}
	switch p.ReviewDecision {
	case "APPROVED":
		add(s("✓ approved", theme.OK))
	case "CHANGES_REQUESTED":
		add(s("✗ changes requested", theme.Err))
	}
	return segs
}

// prConflict says that GitHub reports an open PR in conflict with its base.
func prConflict(p *gh.PR, base string) []Seg {
	if p.State != "OPEN" || p.Mergeable != "CONFLICTING" {
		return nil
	}
	return []Seg{s("✗", theme.Err), s(" conflicts w/ "+firstNonEmpty(p.Base, base), theme.FG)}
}

// prSummary renders "PR #412 draft · ● checks 2/3 · ↑3 ↓0".
func (m *Model) prSummary(wt *WT) []Seg {
	var segs []Seg
	sep := func() { segs = append(segs, s(" · ", theme.FG)) }
	p := m.prFor(wt)
	if p != nil {
		segs = prStatus(p)
	} else if wt.R.ghc != nil {
		segs = append(segs, s("no PR", theme.FG))
	}
	if wt.Conflict != nil {
		if len(segs) > 0 {
			sep()
		}
		segs = append(segs, s("✗", theme.Err), s(fmt.Sprintf(" %s conflict w/ %s", plural(len(wt.Conflict.Files), "file"), wt.R.git.Base), theme.FG))
		return segs
	}
	if p != nil {
		// GitHub says so before the local check has run (or without it).
		if c := prConflict(p, wt.R.git.Base); c != nil {
			sep()
			return append(segs, c...)
		}
	}
	if len(segs) > 0 {
		sep()
	}
	segs = append(segs, s(fmt.Sprintf("↑%d ↓%d", wt.Ahead, wt.Behind), theme.FG))
	if mo, u, _ := wt.Status.Counts(); mo+u > 0 && p == nil {
		sep()
		segs = append(segs, s(fmt.Sprintf("%s dirty", plural(mo+u, "file")), theme.FG))
	}
	return segs
}

// --- agent pane -------------------------------------------------------------

func tagFor(ev event.Event) (string, theme.Tok, bool) {
	switch ev.Kind {
	case event.Read:
		return "READ", theme.Info, false
	case event.Think:
		return "THINK", theme.Agent, false
	case event.Edit:
		return "EDIT", theme.Edit, false
	case event.Write:
		return "WRITE", theme.Edit, false
	case event.Bash:
		return "BASH", theme.Approve, false
	case event.Hook:
		return "HOOK", theme.Warn, false
	case event.Wait:
		return "WAIT", theme.Err, true
	case event.Error:
		return "ERROR", theme.Err, true
	case event.Git:
		return "GIT", theme.Git, false
	case event.GH:
		return "GH", theme.GH, false
	case event.CI:
		return "CI", theme.GH, false
	case event.Job:
		return "JOB", theme.Info, false
	}
	return strings.ToUpper(ev.Kind), theme.Dim, false
}

// critical lines need the user now: an error, an agent waiting on input, a
// command that failed. They show red with a blinking tag, and a ✗ or ◈ glyph so
// the state never rests on color alone.
func critical(ev event.Event) bool {
	return ev.Kind == event.Error || ev.Kind == event.Wait || ev.Failed
}

// logDetail colors the detail part of a log line.
func logDetail(ev event.Event) []Seg {
	switch ev.Kind {
	case event.Think:
		if rest, ok := strings.CutPrefix(ev.Detail, "you: "); ok {
			return []Seg{sb("you ", theme.Hi), s("› ", theme.Agent), s(rest, theme.FG)}
		}
		return []Seg{si(ev.Detail, theme.Dim)}
	case event.Read:
		return pathSegs(ev.Detail)
	case event.Edit:
		return append(pathSegs(ev.Detail), s(" ", theme.FG), s(fmt.Sprintf("+%d", ev.Added), theme.OK), s(" ", theme.FG), s(fmt.Sprintf("−%d", ev.Removed), theme.Err))
	case event.Write:
		return append(pathSegs(ev.Detail), s(" ", theme.FG), s(fmt.Sprintf("+%d", ev.Added), theme.OK))
	case event.Bash:
		cmd, out, hasOut := strings.Cut(ev.Detail, " → ")
		segs := shellSegs(cmd)
		if hasOut {
			tok := theme.FG
			low := strings.ToLower(out)
			if strings.Contains(low, "pass") || strings.HasPrefix(low, "ok") || strings.Contains(out, "✓") {
				tok = theme.OK
			}
			segs = append(segs, s(" → ", theme.Dim), s(out, tok))
		}
		return segs
	case event.Git:
		return []Seg{s(ev.Detail, theme.Git)}
	case event.GH, event.CI:
		return []Seg{s(ev.Detail, theme.GH)}
	case event.Hook:
		return []Seg{s(ev.Detail, theme.Warn)}
	}
	return []Seg{s(ev.Detail, theme.FG)}
}

// pathSegs dims a path's folder so the file name stands out:
// "internal/ui/" dim, "view.go" bright. Text after the path keeps FG.
func pathSegs(d string) []Seg {
	p, rest, _ := strings.Cut(d, " ")
	var segs []Seg
	if i := strings.LastIndex(p, "/"); i >= 0 && i < len(p)-1 {
		segs = []Seg{s(p[:i+1], theme.Dim), s(p[i+1:], theme.Info)}
	} else {
		segs = []Seg{s(p, theme.Info)}
	}
	if rest != "" {
		segs = append(segs, s(" "+rest, theme.FG))
	}
	return segs
}

// shellSegs colors a shell command like an editor would: programs bright,
// flags, quoted strings, paths, variables and operators each in their own
// token, so a long `cd … && sed … | grep …` line reads at a glance.
func shellSegs(cmd string) []Seg {
	var segs []Seg
	head := true // the next word is a program name
	for i := 0; i < len(cmd); {
		c := cmd[i]
		switch {
		case c == ' ' || c == '\t':
			j := i
			for j < len(cmd) && (cmd[j] == ' ' || cmd[j] == '\t') {
				j++
			}
			segs = append(segs, s(cmd[i:j], theme.FG))
			i = j
		case c == '\'' || c == '"':
			j := strings.IndexByte(cmd[i+1:], c)
			if j < 0 {
				j = len(cmd)
			} else {
				j += i + 2
			}
			segs = append(segs, s(cmd[i:j], theme.OK))
			i, head = j, false
		case strings.ContainsRune("|&;<>()", rune(c)):
			j := i
			for j < len(cmd) && strings.ContainsRune("|&;<>()", rune(cmd[j])) {
				j++
			}
			op := cmd[i:j]
			segs = append(segs, sb(op, theme.Approve))
			i = j
			// A pipe or list operator starts a new command; a redirect's target does not.
			head = !strings.ContainsAny(op, "<>")
		default:
			j := i
			for j < len(cmd) && !strings.ContainsRune(" \t'\"|&;<>()", rune(cmd[j])) {
				j++
			}
			w := cmd[i:j]
			if j == i { // a lone quote char inside a word, e.g. it's
				j, w = i+1, cmd[i:i+1]
			}
			segs = append(segs, wordSeg(w, head))
			if head && !strings.Contains(w, "=") { // FOO=1 cmd: still waiting for cmd
				head = false
			}
			i = j
		}
	}
	return segs
}

func wordSeg(w string, head bool) Seg {
	switch {
	case head && strings.Contains(w, "="):
		return s(w, theme.Edit)
	case head:
		return sb(w, theme.Hi)
	case strings.HasPrefix(w, "-"):
		return s(w, theme.Agent)
	case strings.HasPrefix(w, "$"):
		return s(w, theme.Edit)
	case strings.ContainsAny(w, "/~") || strings.HasPrefix(w, "."):
		return s(w, theme.WT)
	}
	return s(w, theme.FG)
}

func logRow(ev event.Event) Row {
	ts := s(ev.TS.Local().Format("15:04:05")+"  ", theme.Dim)
	if critical(ev) {
		tag, _, _ := tagFor(ev)
		if ev.Failed && ev.Kind != event.Error && ev.Kind != event.Wait {
			tag = "FAIL"
		}
		glyph := "✗ "
		if ev.Kind == event.Wait {
			glyph = "◈ "
		}
		return row(ts,
			Seg{T: glyph + fmt.Sprintf("%-6s ", tag), FG: theme.Err, BG: theme.None, B: true, K: true},
			s(ev.Detail, theme.Err))
	}
	tag, tok, bold := tagFor(ev)
	t := Seg{T: fmt.Sprintf("  %-6s ", tag), FG: tok, BG: theme.None, B: bold}
	return row(append([]Seg{ts, t}, logDetail(ev)...)...)
}

func (m *Model) paneAgent(w, h int) []string {
	wt := m.selectedWT()
	title := []Seg{sb("AGENT", theme.Agent)}
	if wt == nil {
		return m.r.pane(w, h, theme.BAgent, title, []Row{row(s("no worktree selected · n creates one", theme.Dim))}, theme.BG)
	}
	title = append(title, sb(" ─ "+firstNonEmpty(wt.Branch, wt.HeadShort), theme.Agent))
	inner := w - 4
	sess := m.sessionFor(wt.Path)
	var top []Row
	if sess == nil {
		top = append(top, row(s("no agent session in "+config.Tilde(wt.Path), theme.Dim)))
		if l := m.st.Launches[wt.Path]; l != nil && l.Queued {
			top = append(top, row(s("queued: "+l.Command, theme.Dim)))
		} else {
			top = append(top, row(sb("⏎", theme.Hi).z("key:enter"), s(" start "+providerLabel(m.cfg.Agents.DefaultProvider)+" here", theme.Dim).z("key:enter"), s("  ·  ", theme.Dim),
				sb("i", theme.Hi).z("key:i"), s(" start it with a message", theme.Dim).z("key:i"), s("  ·  ", theme.Dim),
				sb("n", theme.Hi).z("key:n"), s(" new worktree", theme.Dim).z("key:n")))
		}
		if wt.IsMain {
			top = append(top, blank(), row(s("this is the base checkout; agents usually work in their own worktrees", theme.Dim)))
		}
	} else {
		meta := sess.Provider
		if sess.Model != "" {
			meta += " (" + firstNonEmpty(sess.shortModel(), sess.Model) + ")"
		}
		if id := sess.shortID(); id != "" {
			meta += " · session " + id
		} else {
			meta += " · started by Treehouse, waiting for its first hook"
		}
		if sess.Pid > 0 {
			meta += fmt.Sprintf(" · pid %d", sess.Pid)
		} else if p, ok := m.paneFor(wt.Path); ok {
			meta += fmt.Sprintf(" · pid %d", p.Pid)
		}
		meta += " · " + config.Tilde(wt.Path)
		top = append(top, row(s(meta, theme.Dim)))
		end := time.Now()
		if !sess.live() && !sess.Ended.IsZero() {
			end = sess.Ended
		}
		metrics := []Seg{s("elapsed ", theme.Dim), s(clock(end.Sub(sess.Started))+"   ", theme.FG),
			s("tokens ", theme.Dim), s(tokens(sess.In)+" in / "+tokens(sess.Out)+" out   ", theme.FG),
			s("cost ", theme.Dim)}
		if sess.CostKnown {
			metrics = append(metrics, s(money(sess.Cost)+"   ", theme.FG))
		} else {
			metrics = append(metrics, s("—   ", theme.FG))
		}
		metrics = append(metrics, s("ctx ", theme.Dim))
		metrics = append(metrics, ctxBar(sess.ctxPct())...)
		top = append(top, row(metrics...))
		if len(sess.Jobs) > 0 {
			top = append(top, rule(inner, theme.Line))
			top = append(top, jobRows(sess, inner)...)
		}
	}
	top = append(top, rule(inner, theme.Line))

	var bottom []Row
	if sess != nil && sess.State == stWait {
		bottom = append(bottom, subBox(inner, theme.Err, nil, []Row{
			{S: []Seg{sb("◈ WAITING ON YOU", theme.Err), s(" · "+waitFor(time.Since(sess.NowSince)), theme.Dim)}, BG: theme.Sel},
			{S: []Seg{s(firstNonEmpty(sess.Now, "the agent needs input"), theme.FG)}, BG: theme.Sel},
			{S: []Seg{s("answer it in the agent's own terminal · ", theme.Dim), sb("⏎", theme.Hi).z("key:enter"), s(" then a attaches", theme.FG).z("key:enter")}, BG: theme.Sel},
		}, theme.Sel, false)...)
	}
	bottom = append(bottom, rule(inner, theme.Line))
	if m.msgFocus {
		m.msgIn.Width = inner - 3
		bottom = append(bottom, row(s("› ", theme.Hi), raw(m.msgIn.View())))
	} else {
		bottom = append(bottom, Row{S: []Seg{s("› ", theme.Hi), s("message agent… (i)", theme.Dim)}, BG: theme.None, Z: "msg"})
	}
	logH := h - 2 - len(top) - len(bottom)
	var logRows []Row
	if sess != nil {
		start := max(0, len(sess.Log)-logH)
		for _, ev := range sess.Log[start:] {
			logRows = append(logRows, logRow(ev))
		}
		if len(sess.Log) == 0 {
			logRows = append(logRows, row(s("no activity yet · hooks report tool calls here as they happen", theme.Dim)))
		}
	}
	for len(logRows) < logH {
		logRows = append(logRows, blank())
	}
	rows := append(append(top, logRows...), bottom...)
	border := theme.BAgent
	if sess != nil && sess.State == stWait {
		border = theme.Err
	}
	return m.r.pane(w, h, border, title, rows, theme.BG)
}

// --- git pane -----------------------------------------------------------------

func kv(k string, v ...Seg) Row {
	return row(append([]Seg{s(fmt.Sprintf("%-8s", k), theme.Dim)}, v...)...)
}

func (m *Model) paneGit(w, h int) []string {
	title := []Seg{sb("GIT ─ GITHUB", theme.Git)}
	wt := m.selectedWT()
	inner := w - 4
	var rows []Row
	if wt == nil {
		return m.r.pane(w, h, theme.BGit, title, nil, theme.BG)
	}
	rows = append(rows, kv("branch", s(firstNonEmpty(wt.Branch, "(detached)"), theme.FG)))
	if wt.IsMain {
		rows = append(rows, kv("base", s(fmt.Sprintf("%s @ %s", wt.R.git.BaseRef, wt.R.git.BaseShort), theme.FG)))
		rows = append(rows, kv("fetch", s("fetched "+ago(wt.R.git.Fetched)+" ago", theme.FG)))
		if wt.R.git.FetchError != "" {
			rows = append(rows, row(s("⚠ ", theme.Warn), s(wt.R.git.FetchError, theme.Dim)))
		}
	} else {
		rows = append(rows, kv("base", s(fmt.Sprintf("%s @ %s", wt.R.git.Base, wt.R.git.BaseShort), theme.FG)))
		push := "not pushed"
		if wt.Status.Upstream != "" {
			push = "pushed " + ago(wt.LastPush) + " ago"
			if wt.LastPush.IsZero() {
				push = "tracking " + wt.Status.Upstream
			}
			if wt.Status.Ahead > 0 {
				push += fmt.Sprintf(" · %d unpushed", wt.Status.Ahead)
			}
		}
		rows = append(rows, kv("sync", s(fmt.Sprintf("↑%d ahead · ↓%d behind · %s", wt.Ahead, wt.Behind, push), theme.FG)))
	}
	mo, un, cf := wt.Status.Counts()
	tree := fmt.Sprintf("%d modified · %d untracked", mo, un)
	if cf > 0 {
		tree += fmt.Sprintf(" · %d conflicted", cf)
	}
	if mo+un+cf == 0 {
		tree = "clean"
	}
	rows = append(rows, kv("tree", s(tree, theme.FG)))
	for i, f := range wt.Status.Files {
		if i >= 6 {
			rows = append(rows, row(s(fmt.Sprintf("  +%d more", len(wt.Status.Files)-6), theme.Dim)))
			break
		}
		tok := theme.Git
		switch f.Code {
		case "?":
			tok = theme.Info
		case "U", "D":
			tok = theme.Err
		}
		rows = append(rows, row(s(f.Code, tok), s(" "+f.Path, theme.FG)))
	}
	rows = append(rows, rule(inner, theme.Line))
	if side := m.sideRows(wt, inner, 5); side != nil {
		rows = append(rows, side...)
		rows = append(rows, rule(inner, theme.Line))
	}
	if !wt.IsMain {
		rows = append(rows, m.prBlock(wt)...)
		rows = append(rows, rule(inner, theme.Line))
		rows = append(rows, m.radar(wt)...)
		rows = append(rows, rule(inner, theme.Line))
	} else {
		rows = append(rows, row(sb(strings.ToUpper(wt.R.git.Base)+" TODAY", theme.GH)))
		if len(wt.R.git.BaseToday) == 0 {
			rows = append(rows, row(s("no commits today", theme.Dim)))
		}
		for i, c := range wt.R.git.BaseToday {
			if i >= 5 {
				break
			}
			rows = append(rows, row(s(c.When.Format("15:04")+" ", theme.Dim), s(c.Hash+" ", theme.Git), s(c.Subject, theme.FG)))
		}
		rows = append(rows, rule(inner, theme.Line))
	}
	rows = append(rows, row(sb("GITHUB EVENTS", theme.GH)))
	if wt.R.ghc == nil {
		rows = append(rows, row(s("✗ ", theme.Err), s("not connected · "+firstNonEmpty(wt.R.ghErr, "connecting…"), theme.Dim)))
	} else if len(wt.R.gh.Feed) == 0 {
		rows = append(rows, row(s("no recent events", theme.Dim)))
	}
	for i, f := range wt.R.gh.Feed {
		if len(rows) >= h-2 || i >= 8 {
			break
		}
		tok := theme.FG
		if f.Bad {
			tok = theme.Err
		}
		rows = append(rows, row(s(f.When.Local().Format("15:04")+" ", theme.Dim), s(f.Text, tok)))
	}
	return m.r.pane(w, h, theme.BGit, title, rows, theme.BG)
}

func checkGlyph(c gh.Check) (string, theme.Tok) {
	switch {
	case c.Status != "COMPLETED":
		return "●", theme.Hi
	case c.Conclusion == "SUCCESS":
		return "✓", theme.OK
	case c.Conclusion == "SKIPPED" || c.Conclusion == "NEUTRAL":
		return "○", theme.Dim
	case c.Conclusion == "CANCELLED":
		return "■", theme.Dim
	}
	return "✗", theme.Err
}

func (m *Model) prBlock(wt *WT) []Row {
	p := m.prFor(wt)
	if p == nil {
		if wt.R.ghc == nil {
			return []Row{row(sb("PULL REQUEST", theme.GH)), row(s("GitHub not connected", theme.Dim))}
		}
		return []Row{row(sb("PULL REQUEST", theme.GH)), row(s("none yet · ", theme.Dim), sb("p", theme.Hi), s(" opens one", theme.Dim))}
	}
	state := ""
	switch {
	case p.State == "MERGED":
		state = " · merged"
	case p.Draft:
		state = " · draft"
	}
	rows := []Row{row(sb(fmt.Sprintf("PULL REQUEST #%d", p.Number), theme.GH), s(state, theme.Dim)), row(s(p.Title, theme.FG))}
	var cs []Seg
	for _, c := range p.Checks {
		g, tok := checkGlyph(c)
		cs = append(cs, s(g, tok), s(" "+c.Name, theme.FG))
		if c.Status != "COMPLETED" && !c.Started.IsZero() {
			cs = append(cs, s(" "+dur(time.Since(c.Started)), theme.FG))
		}
		cs = append(cs, s("  ", theme.FG))
	}
	if len(cs) == 0 {
		cs = []Seg{s("none reported", theme.Dim)}
	}
	rows = append(rows, kv("checks", cs...))
	switch {
	case p.ReviewDecision == "APPROVED":
		rows = append(rows, kv("review", s("✓", theme.OK), s(" approved by "+strings.Join(p.ApprovedBy, ", "), theme.FG)))
	case p.ReviewDecision == "CHANGES_REQUESTED":
		rows = append(rows, kv("review", s("✗", theme.Err), s(" changes requested", theme.FG)))
	case len(p.Requested) > 0:
		rows = append(rows, kv("review", s("◌", theme.Dim), s(" "+strings.Join(p.Requested, ", ")+" requested", theme.FG)))
	default:
		rows = append(rows, kv("review", s("none requested", theme.FG)))
	}
	switch {
	case p.State == "MERGED":
		rows = append(rows, kv("merge", s("⇄", theme.Info), s(" merged "+ago(p.Merged)+" ago", theme.FG)))
	case p.Mergeable == "CONFLICTING" || wt.Conflict != nil:
		rows = append(rows, kv("merge", s("✗", theme.Err), s(" conflicts with "+p.Base, theme.FG)))
	case p.MergeState == "BEHIND":
		rows = append(rows, kv("merge", s("⚠", theme.Warn), s(fmt.Sprintf(" ↓%d behind %s · r rebase", wt.Behind, p.Base), theme.FG)))
	case p.Mergeable == "MERGEABLE":
		rows = append(rows, kv("merge", s("✓", theme.OK), s(" mergeable · no conflicts", theme.FG)))
	default:
		rows = append(rows, kv("merge", s("○", theme.Dim), s(" GitHub is computing mergeability", theme.Dim)))
	}
	return rows
}

// radar lists files this worktree changed that another live worktree (or the
// base since the merge-base) also changed.
func (m *Model) radar(wt *WT) []Row {
	rows := []Row{row(sb("CONFLICT RADAR", theme.Warn))}
	mine := map[string]bool{}
	for _, f := range wt.Changed {
		mine[f] = true
	}
	type hit struct {
		file, where string
	}
	var hits []hit
	others, clean := 0, 0
	// Only worktrees of the same repository can collide.
	for i := range wt.R.git.WTs {
		o := &wt.R.git.WTs[i]
		if o.Path == wt.Path || o.IsMain {
			continue
		}
		others++
		overlap := false
		for _, f := range o.Changed {
			if mine[f] {
				overlap = true
				where := "also changed in " + o.Branch
				if p := m.prFor(o); p != nil && p.State == "OPEN" {
					where += fmt.Sprintf(" (#%d)", p.Number)
				}
				if t := m.lastEditOf(o.Path, f); !t.IsZero() {
					where += ", " + ago(t) + " ago"
				}
				hits = append(hits, hit{f, where})
			}
		}
		if !overlap {
			clean++
		}
	}
	for _, f := range wt.BaseChanged {
		if mine[f] {
			hits = append(hits, hit{f, "also changed on " + wt.R.git.Base + " since the branch point"})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].file < hits[j].file })
	for i, h := range hits {
		if i >= 4 {
			rows = append(rows, row(s(fmt.Sprintf("+%d more", len(hits)-4), theme.Dim)))
			break
		}
		rows = append(rows, row(s("⚠", theme.Warn), s(" "+h.file, theme.FG)), row(s("  "+h.where, theme.Dim)))
	}
	switch {
	case others == 0 && len(hits) == 0:
		rows = append(rows, row(s("✓", theme.OK), s(" no other worktrees to overlap with", theme.FG)))
	case len(hits) == 0:
		rows = append(rows, row(s("✓", theme.OK), s(fmt.Sprintf(" no overlap with the other %s", plural(others, "worktree")), theme.FG)))
	case clean > 0:
		rows = append(rows, row(s("✓", theme.OK), s(fmt.Sprintf(" no overlap with the other %s", plural(clean, "worktree")), theme.FG)))
	}
	return rows
}

func (m *Model) lastEditOf(path, file string) time.Time {
	s := m.sessionFor(path)
	if s == nil {
		return time.Time{}
	}
	for i := len(s.Log) - 1; i >= 0; i-- {
		ev := s.Log[i]
		if (ev.Kind == event.Edit || ev.Kind == event.Write) && (ev.File == file || ev.Detail == file) {
			return ev.TS
		}
	}
	return time.Time{}
}

// laneBar is the bar down a lane's left edge: in its terminal theme's accent
// (so a window can be matched to its lane), else in its repository's color.
// The repository's name keeps the repository's color either way.
func (m *Model) laneBar(wt *WT) (Seg, bool) {
	acc := m.accent(wt.Path)
	b := s("▎", m.repoTok(wt.R))
	b.Hex = acc
	return b, len(m.repos) > 1 || acc != ""
}
