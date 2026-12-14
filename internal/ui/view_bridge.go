package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/gh"
	"deckhand/internal/theme"
)

// lanes returns the worktrees in display order (filtered and sorted).
func (m *Model) lanes() []*WT {
	var out []*WT
	for i := range m.git.WTs {
		w := &m.git.WTs[i]
		if m.filter != "" && !strings.Contains(strings.ToLower(w.Branch+" "+w.Path), strings.ToLower(m.filter)) {
			continue
		}
		out = append(out, w)
	}
	rank := func(w *WT) int {
		switch m.laneState(w) {
		case "approve":
			return 0
		case "error":
			return 1
		case "conflict":
			return 2
		case "running":
			return 3
		}
		return 4
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.IsMain != b.IsMain {
			return !a.IsMain
		}
		if m.sortBy == "name" {
			return a.Branch < b.Branch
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
	return out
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

// laneState: approve | error | conflict | running | idle | queued | base | none
func (m *Model) laneState(w *WT) string {
	if w.IsMain {
		return "base"
	}
	if len(m.approvalsFor(w.Path)) > 0 {
		return "approve"
	}
	s := m.sessionFor(w.Path)
	if s != nil && s.State == stError {
		return "error"
	}
	if w.Conflict != nil {
		return "conflict"
	}
	if p := m.prFor(w.Branch); p != nil && p.State == "OPEN" && p.Mergeable == "CONFLICTING" {
		return "conflict"
	}
	if l := m.st.Launches[w.Path]; l != nil && l.Queued {
		return "queued"
	}
	if s != nil {
		switch s.State {
		case stRunning:
			return "running"
		case stWait:
			return "wait"
		case stIdle:
			return "idle"
		}
		return "done"
	}
	return "none"
}

func (m *Model) badge(state string) []Seg {
	switch state {
	case "approve":
		return []Seg{fillb(" ◈ APPROVE ", theme.On, theme.Approve)}
	case "error":
		return []Seg{sb("■ ERROR", theme.Err)}
	case "conflict":
		return []Seg{sb("✗ CONFLICT", theme.Err)}
	case "running":
		return []Seg{sb("● RUNNING", theme.OK)}
	case "wait":
		return []Seg{sb("◈ NEEDS YOU", theme.Approve)}
	case "idle":
		return []Seg{sb("○ IDLE", theme.Dim)}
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
	per := 5
	avail := h - 4
	visible := max(1, (avail+1)/per)
	first := 0
	if sel >= visible {
		first = sel - visible + 1
	}
	var rows []Row
	for i := first; i < len(ls) && i < first+visible; i++ {
		lane := m.laneRows(ls[i], i == sel, inner)
		for k := range lane {
			lane[k].Z = zf("wt", i)
		}
		rows = append(rows, lane...)
		rows = append(rows, blank())
	}
	if len(ls) == 0 {
		rows = append(rows, row(s("no worktrees", theme.Dim)))
		if m.filter != "" {
			rows = append(rows, row(s("filter: "+m.filter+" · / to change", theme.Dim)))
		}
	}
	for len(rows) < h-3 {
		rows = append(rows, blank())
	}
	rows = rows[:h-3]
	hint := "/ filter · s sort: " + m.sortBy + " · ⏎ attach"
	if m.filter != "" {
		hint = "/ filter: " + m.filter + " · s sort: " + m.sortBy + " · ⏎ attach"
	}
	if hidden := len(ls) - visible; hidden > 0 {
		hint += fmt.Sprintf(" · %d more ↓", hidden)
	}
	rows = append(rows, row(s(hint, theme.Dim)))
	title := []Seg{sb("WORKTREES", theme.WT), s(fmt.Sprintf(" (%d)", len(m.git.WTs)), theme.Dim)}
	return m.r.pane(w, h, theme.BWT, title, rows, theme.BG)
}

func (m *Model) laneRows(wt *WT, selected bool, inner int) []Row {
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
	r1 := Row{S: []Seg{sb(mark+name, nameTok)}, BG: bg, Right: m.badge(m.laneState(wt))}
	if wt.IsMain {
		r2 := Row{S: []Seg{s(fmt.Sprintf("%s @ %s · fetched %s ago", m.git.BaseRef, m.git.BaseShort, ago(m.git.Fetched)), theme.Dim)}, BG: bg}
		var prs []string
		for _, c := range m.git.BaseToday {
			if mm := rePRRef.FindStringSubmatch(c.Subject); mm != nil {
				prs = append(prs, "#"+mm[1])
			}
		}
		t := fmt.Sprintf("+%s today", plural(len(m.git.BaseToday), "commit"))
		if len(prs) > 0 {
			t += " (" + strings.Join(prs, ", ") + ")"
		}
		r3 := Row{S: []Seg{s(t, theme.FG)}, BG: bg}
		m1, u, _ := wt.Status.Counts()
		r4 := Row{S: []Seg{s(config.Tilde(wt.Path), theme.Dim)}, BG: bg}
		if m1+u > 0 {
			r4 = Row{S: []Seg{s(fmt.Sprintf("%d files dirty · %s", m1+u, config.Tilde(wt.Path)), theme.Dim)}, BG: bg}
		}
		return []Row{r1, r2, r3, r4}
	}
	sess := m.sessionFor(wt.Path)
	// line 2: provider · model · elapsed · tool calls
	var l2 string
	switch {
	case sess == nil:
		if l := m.st.Launches[wt.Path]; l != nil && l.Queued {
			l2 = providerName(l.Provider) + " · queued · starts when a slot frees up"
		} else if l != nil && l.Provider == "shell" {
			l2 = "shell only · " + config.Tilde(wt.Path)
		} else {
			l2 = "no agent · ⏎ starts " + providerLabel(m.cfg.Agents.DefaultProvider)
		}
	case sess.State == stError:
		l2 = fmt.Sprintf("%s · %s · %s ago", sess.Provider, firstNonEmpty(sess.Reason, "error"), ago(firstTime(sess.Ended, sess.LastEvent)))
	case sess.State == stExited:
		l2 = fmt.Sprintf("%s · %s %s ago · %s", sess.Provider, firstNonEmpty(sess.Reason, "ended"), ago(firstTime(sess.Ended, sess.LastEvent)), plural(sess.Tools, "tool call"))
	case sess.State == stIdle:
		l2 = fmt.Sprintf("%s · done %s ago · idle", sess.Provider, ago(sess.LastEvent))
	default:
		parts := []string{sess.Provider}
		if mdl := sess.shortModel(); mdl != "" && sess.Provider == "claude-code" {
			parts = append(parts, mdl)
		}
		parts = append(parts, dur(time.Since(sess.Started)), plural(sess.Tools, "tool call"))
		l2 = strings.Join(parts, " · ")
	}
	r2 := Row{S: []Seg{s(l2, theme.Dim)}, BG: bg}
	// line 3: PR · checks · review · ahead/behind
	r3 := Row{S: m.prSummary(wt), BG: bg}
	// line 4: sparkline + now
	var r4 Row
	if sess != nil {
		sp := spark(sess.activity(13, time.Now()), theme.Agent)
		now := sess.Now
		if sess.State == stIdle || sess.State == stExited {
			now = firstNonEmpty(map[bool]string{true: sess.Reason}[sess.State == stExited], "idle")
		}
		if sess.State == stError {
			now = firstNonEmpty(sess.Reason, "error")
		}
		r4 = Row{S: append(sp, s("  "+now, theme.Dim)), BG: bg}
	} else {
		r4 = Row{S: []Seg{s(strings.Repeat("▁", 13), theme.Line), s("  "+config.Tilde(wt.Path), theme.Dim)}, BG: bg}
	}
	return []Row{r1, r2, r3, r4}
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

// prSummary renders "PR #412 draft · ● checks 2/3 · ↑3 ↓0".
func (m *Model) prSummary(wt *WT) []Seg {
	var segs []Seg
	sep := func() { segs = append(segs, s(" · ", theme.FG)) }
	p := m.prFor(wt.Branch)
	if p != nil {
		t := fmt.Sprintf("PR #%d", p.Number)
		if p.Draft {
			t += " draft"
		}
		if p.State == "MERGED" {
			t += " merged"
		}
		segs = append(segs, s(t, theme.FG))
		pass, fail, running, total := p.CheckCounts()
		if total > 0 {
			sep()
			switch {
			case fail > 0:
				segs = append(segs, s("✗", theme.Err), s(fmt.Sprintf(" %d/%d", pass, total), theme.FG))
			case running > 0:
				segs = append(segs, s("●", theme.Hi), s(fmt.Sprintf(" checks %d/%d", pass, total), theme.FG))
			default:
				segs = append(segs, s("✓", theme.OK), s(fmt.Sprintf(" %d/%d", pass, total), theme.FG))
			}
		}
		switch p.ReviewDecision {
		case "APPROVED":
			sep()
			segs = append(segs, s("✓", theme.OK), s(" approved", theme.FG))
		case "CHANGES_REQUESTED":
			sep()
			segs = append(segs, s("✗", theme.Err), s(" changes requested", theme.FG))
		}
	} else if m.ghc != nil {
		segs = append(segs, s("no PR", theme.FG))
	}
	if wt.Conflict != nil {
		if len(segs) > 0 {
			sep()
		}
		segs = append(segs, s("✗", theme.Err), s(fmt.Sprintf(" %s conflict w/ %s", plural(len(wt.Conflict.Files), "file"), m.git.Base), theme.FG))
		return segs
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
		return "THINK", theme.Dim, false
	case event.Edit:
		return "EDIT", theme.Edit, false
	case event.Write:
		return "WRITE", theme.Edit, false
	case event.Bash:
		return "BASH", theme.Bash, false
	case event.Hook:
		return "HOOK", theme.Warn, false
	case event.Wait:
		return "WAIT", theme.Approve, true
	case event.Error:
		return "ERROR", theme.Err, false
	case event.Git:
		return "GIT", theme.Git, false
	case event.GH:
		return "GH", theme.GH, false
	case event.CI:
		return "CI", theme.GH, false
	}
	return strings.ToUpper(ev.Kind), theme.Dim, false
}

// logDetail colors the detail part of a log line.
func logDetail(ev event.Event) []Seg {
	switch ev.Kind {
	case event.Think:
		return []Seg{si(ev.Detail, theme.Dim)}
	case event.Edit:
		return []Seg{s(ev.Detail+" ", theme.FG), s(fmt.Sprintf("+%d", ev.Added), theme.OK), s(" ", theme.FG), s(fmt.Sprintf("−%d", ev.Removed), theme.Err)}
	case event.Write:
		return []Seg{s(ev.Detail+" ", theme.FG), s(fmt.Sprintf("+%d", ev.Added), theme.OK)}
	case event.Bash:
		if i := strings.Index(ev.Detail, " → "); i >= 0 {
			out := ev.Detail[i+len(" → "):]
			tok := theme.FG
			low := strings.ToLower(out)
			switch {
			case ev.Failed:
				tok = theme.Err
			case strings.Contains(low, "pass") || strings.HasPrefix(low, "ok") || strings.Contains(out, "✓"):
				tok = theme.OK
			}
			return []Seg{s(ev.Detail[:i]+" → ", theme.FG), s(out, tok)}
		}
		return []Seg{s(ev.Detail, theme.FG)}
	case event.Wait:
		return []Seg{s(ev.Detail, theme.Hi)}
	case event.Error:
		return []Seg{s(ev.Detail, theme.Err)}
	}
	if ev.Failed {
		return []Seg{s(ev.Detail, theme.Err)}
	}
	return []Seg{s(ev.Detail, theme.FG)}
}

func logRow(ev event.Event) Row {
	tag, tok, bold := tagFor(ev)
	t := Seg{T: fmt.Sprintf("%-6s ", tag), FG: tok, BG: theme.None, B: bold}
	segs := []Seg{s(ev.TS.Local().Format("15:04:05")+"  ", theme.Dim), t}
	return row(append(segs, logDetail(ev)...)...)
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
			meta += " · started by deckhand, waiting for its first hook"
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
	}
	top = append(top, rule(inner, theme.Line))

	var bottom []Row
	if as := m.approvalsFor(wt.Path); len(as) > 0 {
		bottom = append(bottom, m.approvalBox(as, inner)...)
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
	if len(m.approvalsFor(wt.Path)) > 0 {
		border = theme.Approve
	}
	return m.r.pane(w, h, border, title, rows, theme.BG)
}

func (m *Model) approvalBox(as []*Approval, w int) []Row {
	a := as[0]
	var rows []Row
	head := []Seg{sb("◈ APPROVAL REQUIRED · "+a.Ev.Tool, theme.Approve)}
	right := fmt.Sprintf("waiting %s · policy: %s", waitFor(time.Since(a.Since)), a.Policy)
	if len(as) > 1 {
		right = fmt.Sprintf("1 of %d · ", len(as)) + right
	}
	rows = append(rows, Row{S: head, BG: theme.Sel, Right: []Seg{s(right, theme.Dim)}})
	var pre []string
	switch a.Ev.Tool {
	case "Bash":
		cmd, _ := a.Ev.Input["command"].(string)
		for i, l := range strings.Split(strings.TrimSpace(cmd), "\n") {
			if i >= 4 {
				pre = append(pre, "  …")
				break
			}
			if i == 0 {
				l = "$ " + l
			} else {
				l = "  " + l
			}
			pre = append(pre, l)
		}
	case "Write":
		c, _ := a.Ev.Input["content"].(string)
		pre = append(pre, fmt.Sprintf("✎ write %s (+%d lines)", a.Ev.Detail, strings.Count(c, "\n")+1))
	case "Edit", "MultiEdit":
		pre = append(pre, "✎ edit "+a.Ev.Detail)
	default:
		pre = append(pre, a.Ev.Tool+" "+a.Ev.Detail)
	}
	var preRows []Row
	for _, l := range pre {
		preRows = append(preRows, rowBG(theme.BG, s(l, theme.Bash)))
	}
	rows = append(rows, preRows...)
	if a.Ev.Reason != "" {
		rows = append(rows, Row{S: []Seg{s("agent: “"+a.Ev.Reason+"”", theme.Dim)}, BG: theme.Sel})
	}
	btn := []Seg{fillb(" a approve ", theme.On, theme.Approve).z("key:a"), s("   ", theme.FG),
		sb("A", theme.Hi).z("key:A"), s(" always allow", theme.FG).z("key:A"), s("   ", theme.FG),
		sb("d", theme.Hi).z("key:d"), s(" deny", theme.FG).z("key:d"), s("   ", theme.FG)}
	if a.Ev.Tool == "Bash" {
		btn = append(btn, sb("e", theme.Hi).z("key:e"), s(" edit command", theme.FG).z("key:e"), s("   ", theme.FG))
	}
	btn = append(btn, sb("v", theme.Hi).z("key:v"), s(" view diff", theme.FG).z("key:v"))
	rows = append(rows, Row{S: btn, BG: theme.Sel})
	return subBox(w, theme.Approve, nil, rows, theme.Sel, false)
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
		rows = append(rows, kv("base", s(fmt.Sprintf("%s @ %s", m.git.BaseRef, m.git.BaseShort), theme.FG)))
		rows = append(rows, kv("fetch", s("fetched "+ago(m.git.Fetched)+" ago", theme.FG)))
		if m.git.FetchError != "" {
			rows = append(rows, row(s("⚠ ", theme.Warn), s(m.git.FetchError, theme.Dim)))
		}
	} else {
		rows = append(rows, kv("base", s(fmt.Sprintf("%s @ %s", m.git.Base, m.git.BaseShort), theme.FG)))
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
	if !wt.IsMain {
		rows = append(rows, m.prBlock(wt)...)
		rows = append(rows, rule(inner, theme.Line))
		rows = append(rows, m.radar(wt)...)
		rows = append(rows, rule(inner, theme.Line))
	} else {
		rows = append(rows, row(sb(strings.ToUpper(m.git.Base)+" TODAY", theme.GH)))
		if len(m.git.BaseToday) == 0 {
			rows = append(rows, row(s("no commits today", theme.Dim)))
		}
		for i, c := range m.git.BaseToday {
			if i >= 5 {
				break
			}
			rows = append(rows, row(s(c.When.Format("15:04")+" ", theme.Dim), s(c.Hash+" ", theme.Git), s(c.Subject, theme.FG)))
		}
		rows = append(rows, rule(inner, theme.Line))
	}
	rows = append(rows, row(sb("GITHUB EVENTS", theme.GH)))
	if m.ghc == nil {
		rows = append(rows, row(s("✗ ", theme.Err), s("not connected · "+firstNonEmpty(m.ghErr, "connecting…"), theme.Dim)))
	} else if len(m.gh.Feed) == 0 {
		rows = append(rows, row(s("no recent events", theme.Dim)))
	}
	for i, f := range m.gh.Feed {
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
	p := m.prFor(wt.Branch)
	if p == nil {
		if m.ghc == nil {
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
	for i := range m.git.WTs {
		o := &m.git.WTs[i]
		if o.Path == wt.Path || o.IsMain {
			continue
		}
		others++
		overlap := false
		for _, f := range o.Changed {
			if mine[f] {
				overlap = true
				where := "also changed in " + o.Branch
				if p := m.prFor(o.Branch); p != nil && p.State == "OPEN" {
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
			hits = append(hits, hit{f, "also changed on " + m.git.Base + " since the branch point"})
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
