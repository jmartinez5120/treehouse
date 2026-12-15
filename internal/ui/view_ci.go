package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// ciRuns: the latest run per (branch, workflow) for worktree branches and the base.
func (m *Model) ciRuns() []*gh.Run {
	seen := map[string]bool{}
	var out []*gh.Run
	for _, rs := range m.repos {
		tracked := map[string]bool{rs.git.Base: true}
		for _, w := range rs.git.WTs {
			if w.Branch != "" {
				tracked[w.Branch] = true
			}
		}
		for i := range rs.gh.Runs {
			r := &rs.gh.Runs[i]
			key := rs.root() + "\x00" + r.Branch + "\x00" + r.File
			if !tracked[r.Branch] || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, r)
		}
	}
	rank := func(r *gh.Run) int {
		switch {
		case r.Status != "completed":
			return 0
		case r.Conclusion == "failure":
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].Created.After(out[j].Created)
	})
	return out
}

func (m *Model) selectedRun() *gh.Run {
	l := m.ciRuns()
	if len(l) == 0 {
		return nil
	}
	return l[clamp(m.ciSel, 0, len(l)-1)]
}

// failureRun is the run the failure pane shows: the selection if it failed,
// else the most recent failed run in the table.
func (m *Model) failureRun() *gh.Run {
	if r := m.selectedRun(); r != nil && r.Conclusion == "failure" {
		return r
	}
	var best *gh.Run
	for _, r := range m.ciRuns() {
		if r.Conclusion == "failure" && (best == nil || r.Created.After(best.Created)) {
			best = r
		}
	}
	return best
}

// ensureCILogs fetches the logs the CI screen needs.
func (m *Model) ensureCILogs() tea.Cmd {
	var cmds []tea.Cmd
	if r := m.failureRun(); r != nil {
		if j := m.failedJob(r.ID); j != nil {
			cmds = append(cmds, m.fetchJobLog(*j))
		}
	}
	if r := m.selectedRun(); r != nil {
		sh := m.runRepo(r).sh
		sh.mu.Lock()
		sh.selRun = r.ID
		sh.mu.Unlock()
		if r.Status == "completed" {
			if jobs := m.jobs[r.ID]; len(jobs) > 0 {
				cmds = append(cmds, m.fetchJobLog(jobs[len(jobs)-1]))
			}
		}
	}
	return tea.Batch(cmds...)
}

func runStatus(r *gh.Run) Seg {
	switch {
	case r.Status == "queued" || r.Status == "waiting" || r.Status == "pending" || r.Status == "requested":
		return s("○ queued", theme.Dim)
	case r.Status != "completed":
		return sb("● running", theme.Hi)
	case r.Conclusion == "success":
		return sb("✓ passed", theme.OK)
	case r.Conclusion == "failure" || r.Conclusion == "timed_out" || r.Conclusion == "startup_failure":
		return sb("✗ failed", theme.Err)
	case r.Conclusion == "cancelled":
		return s("■ cancelled", theme.Dim)
	case r.Conclusion == "skipped":
		return s("○ skipped", theme.Dim)
	}
	return s("○ "+r.Conclusion, theme.Dim)
}

func jobGlyphs(jobs []gh.Job) []Seg {
	var out []Seg
	for _, j := range jobs {
		switch {
		case j.Status == "queued" || j.Status == "waiting" || j.Status == "pending":
			out = appendSeg(out, "○", theme.Dim)
		case j.Status != "completed":
			out = appendSeg(out, "●", theme.Hi)
		case j.Conclusion == "success":
			out = appendSeg(out, "✓", theme.OK)
		case j.Conclusion == "skipped" || j.Conclusion == "cancelled":
			out = appendSeg(out, "○", theme.Dim)
		default:
			out = appendSeg(out, "✗", theme.Err)
		}
	}
	if len(out) == 0 {
		return []Seg{s("…", theme.Dim)}
	}
	return out
}

func runDuration(r *gh.Run) time.Duration {
	start := firstTime(r.Started, r.Created)
	if r.Status == "completed" {
		return r.Updated.Sub(start)
	}
	return time.Since(start)
}

func (m *Model) trigger(r *gh.Run) string {
	ev := r.Event
	switch ev {
	case "pull_request":
		ev = "pr"
	case "workflow_dispatch":
		ev = "manual"
	}
	if r.Event == "schedule" {
		return "schedule"
	}
	who := ""
	rs := m.runRepo(r)
	if w := m.wtIn(r.Root, r.Branch); w != nil && !w.IsMain {
		if s := m.sessionFor(w.Path); s != nil && s.Provider != "agent" {
			who = s.Provider
		}
	}
	if who == "" && r.Actor != "" {
		who = "@" + r.Actor
		if r.Actor == rs.gh.Viewer {
			who = "you"
		}
	}
	if r.Branch == rs.git.Base && r.Event == "push" {
		ev = "merge"
	}
	if who == "" {
		return ev
	}
	return ev + " · " + who
}

func (m *Model) viewCI(W, H int) []string {
	if ok, _, errText := m.ghStatus(); !ok {
		rows := []Row{row(s("✗ ", theme.Err), s("GitHub is not connected: "+firstNonEmpty(errText, "connecting…"), theme.FG)), blank(),
			row(s("Run ", theme.Dim), sb("gh auth login", theme.Hi), s(" and Treehouse picks it up within a minute.", theme.Dim))}
		return m.r.pane(W, H, theme.BGH, []Seg{sb("CI · GitHub Actions", theme.GH)}, rows, theme.BG)
	}
	runs := m.ciRuns()
	out := []string{m.r.line(m.ciSummary(runs), W, theme.BG), m.r.line(rule(W, theme.Line), W, theme.BG)}
	H -= 2
	sel := clamp(m.ciSel, 0, max(0, len(runs)-1))
	inner := W - 4
	cols := []int{9, 15, 18, 6, 14, 8, 8, 11, 11}
	widths := make([]int, len(cols))
	used := 0
	for i, c := range cols {
		widths[i] = inner * c / 100
		used += widths[i]
	}
	widths[2] += inner - used
	cell := func(i int, segs ...Seg) []Seg {
		segs = truncSegs(segs, widths[i]-1)
		pad := widths[i] - segsWidth(segs)
		return append(segs, s(strings.Repeat(" ", max(0, pad)), theme.FG))
	}
	var rows []Row
	var hs []Seg
	for i, h := range []string{"Status", "Workflow", "Worktree", "PR", "Trigger", "Commit", "Jobs", "Duration", "Started"} {
		hs = append(hs, cell(i, sb(h, theme.Dim))...)
	}
	rows = append(rows, row(hs...))
	tableH := clamp(len(runs)+3, 5, H*45/100)
	visible := tableH - 3
	first := 0
	if sel >= visible {
		first = sel - visible + 1
	}
	for i := first; i < len(runs) && i < first+visible; i++ {
		r := runs[i]
		st := runStatus(r)
		bg := theme.None
		if i == sel {
			st.T = "▶ " + st.T
			bg = theme.Sel
		} else {
			st.T = "  " + st.T
		}
		pr := s("—", theme.Dim)
		if len(r.PRs) > 0 {
			pr = s(fmt.Sprintf("#%d", r.PRs[0]), theme.FG)
		} else if p := m.runRepo(r).prFor(r.Branch); p != nil && p.State == "OPEN" {
			pr = s(fmt.Sprintf("#%d", p.Number), theme.FG)
		}
		wtTok := theme.Dim
		if m.wtIn(r.Root, r.Branch) != nil {
			wtTok = theme.WT
		}
		wtSegs := []Seg{s(r.Branch, wtTok)}
		if len(m.repos) > 1 {
			rr := m.runRepo(r)
			wtSegs = append([]Seg{s(rr.repo.Name, m.repoTok(rr)), s(" · ", theme.Dim)}, wtSegs...)
		}
		var segs []Seg
		segs = append(segs, cell(0, st)...)
		segs = append(segs, cell(1, s(r.File, theme.FG))...)
		segs = append(segs, cell(2, wtSegs...)...)
		segs = append(segs, cell(3, pr)...)
		segs = append(segs, cell(4, s(m.trigger(r), theme.Dim))...)
		segs = append(segs, cell(5, s(short(r.SHA), theme.Git))...)
		segs = append(segs, cell(6, jobGlyphs(m.jobs[r.ID])...)...)
		segs = append(segs, cell(7, s(clock(runDuration(r)), theme.FG))...)
		segs = append(segs, cell(8, s(r.Created.Local().Format("15:04"), theme.Dim))...)
		rows = append(rows, Row{S: segs, BG: bg, Z: zf("ci", i)})
	}
	if len(runs) == 0 {
		rows = append(rows, row(s("no workflow runs for your worktree branches or their bases", theme.Dim)))
	}
	scope := "all worktrees · latest per branch + base"
	if len(m.repos) > 1 {
		scope = "all worktrees in " + plural(len(m.repos), "repo") + " · latest per branch + base"
	}
	title := []Seg{sb("WORKFLOW RUNS", theme.GH), s(" ─ "+scope, theme.Dim)}
	out = append(out, m.r.pane(W, tableH, theme.BGH, title, rows, theme.BG)...)
	bh := H - tableH
	rw := clamp(W*38/100, 44, 72)
	return append(out, hjoin(m.paneRun(m.selectedRun(), W-rw, bh), m.paneFailure(m.failureRun(), rw, bh))...)
}

func (m *Model) ciSummary(runs []*gh.Run) Row {
	running, failing, queued := 0, 0, 0
	for _, r := range runs {
		switch {
		case r.Status == "queued" || r.Status == "waiting" || r.Status == "pending":
			queued++
		case r.Status != "completed":
			running++
		case r.Conclusion == "failure":
			failing++
		}
	}
	y, mo, d := time.Now().Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
	passed := 0
	var durs []time.Duration
	for _, r := range m.allRuns() {
		if r.Status == "completed" && r.Created.After(midnight) {
			if r.Conclusion == "success" {
				passed++
			}
			durs = append(durs, runDuration(r))
		}
	}
	median := "—"
	if len(durs) > 0 {
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		median = clock(durs[len(durs)/2])
	}
	// Actions minutes are billed per account: show the first repository
	// that reports them.
	mins := "—"
	for _, rs := range m.repos {
		if rs.gh.Minutes.OK {
			mins = thousands(rs.gh.Minutes.Used)
			if rs.gh.Minutes.Included > 0 {
				mins += " / " + thousands(rs.gh.Minutes.Included)
			}
			break
		}
	}
	segs := []Seg{sb(" CI · GitHub Actions", theme.GH), s("   ", theme.FG), s(fmt.Sprintf("● %d running", running), theme.Hi), s("   ", theme.FG),
		s(fmt.Sprintf("✗ %d failing", failing), theme.Err), s("   ", theme.FG), s(fmt.Sprintf("✓ %d passed today", passed), theme.OK), s("   ", theme.FG),
		s(fmt.Sprintf("%d queued", queued), theme.Dim)}
	if m.watch() {
		segs = append(segs, s("   ", theme.FG), sb("w watching (5s)", theme.Hi))
	}
	right := []Seg{s("median run ", theme.Dim), s(median, theme.FG), s(" · Actions minutes ", theme.Dim), s(mins, theme.FG), s(" this month ", theme.Dim)}
	return Row{S: segs, BG: theme.None, Right: right}
}

func (m *Model) watch() bool { return m.watchCI.Load() }

func stepGlyph(st gh.Step) (string, theme.Tok) {
	switch {
	case st.Status != "completed" && !st.Started.IsZero():
		return "●", theme.Hi
	case st.Status != "completed":
		return "○", theme.Dim
	case st.Conclusion == "success":
		return "✓", theme.OK
	case st.Conclusion == "skipped":
		return "○", theme.Dim
	}
	return "✗", theme.Err
}

func (m *Model) paneRun(r *gh.Run, w, h int) []string {
	if r == nil {
		return m.r.pane(w, h, theme.BGH, []Seg{sb("RUN", theme.GH)}, []Row{row(s("select a run", theme.Dim))}, theme.BG)
	}
	title := []Seg{sb(fmt.Sprintf("RUN ─ %s #%d · %s · %s", r.File, r.Number, r.Branch, short(r.SHA)), theme.GH)}
	inner := w - 4
	jobs := m.jobs[r.ID]
	var rows []Row
	if len(jobs) == 0 {
		rows = append(rows, row(s("loading jobs…", theme.Dim)))
		return m.r.pane(w, h, theme.BGH, title, rows, theme.BG)
	}
	// Pipeline of job boxes.
	n := len(jobs)
	maxBoxes := max(1, (inner+3)/17)
	if n > maxBoxes {
		n = maxBoxes
	}
	bw := (inner - 3*(n-1)) / n
	var focus *gh.Job
	boxes := make([][]Row, 0, n)
	for i := 0; i < n; i++ {
		j := jobs[i]
		g, tok := "○", theme.Dim
		sub := "waits"
		border := theme.Line
		dashed := false
		switch {
		case j.Status == "completed" && j.Conclusion == "success":
			g, tok, sub = "✓", theme.OK, mss(j.Completed.Sub(j.Started))
		case j.Status == "completed" && (j.Conclusion == "skipped" || j.Conclusion == "cancelled"):
			g, sub = "○", j.Conclusion
		case j.Status == "completed":
			g, tok, sub, border = "✗", theme.Err, mss(j.Completed.Sub(j.Started)), theme.Err
		case !j.Started.IsZero():
			done, total := 0, len(j.Steps)
			for _, st := range j.Steps {
				if st.Status == "completed" {
					done++
				}
			}
			g, tok, border = "●", theme.Hi, theme.Hi
			sub = mss(time.Since(j.Started))
			if total > 0 {
				sub += fmt.Sprintf(" · step %d of %d", min(done+1, total), total)
			}
			if focus == nil {
				jj := j
				focus = &jj
			}
		default:
			dashed = true
			if i > 0 {
				sub = "waits on " + jobs[i-1].Name
			}
		}
		bg := theme.BG
		if border == theme.Hi {
			bg = theme.Sel
		}
		boxes = append(boxes, subBox(bw, border, nil, []Row{row(s(g, tok), sb(" "+j.Name, theme.FG)), row(s(sub, theme.Dim))}, bg, dashed))
	}
	for k := 0; k < len(boxes[0]); k++ {
		var segs []Seg
		for i, b := range boxes {
			if i > 0 {
				if k == 2 {
					segs = append(segs, s(" → ", theme.Dim))
				} else {
					segs = append(segs, s("   ", theme.FG))
				}
			}
			segs = append(segs, wrapBG(b[k])...)
		}
		rows = append(rows, row(segs...))
	}
	if len(jobs) > n {
		rows = append(rows, row(s(fmt.Sprintf("+%d more jobs", len(jobs)-n), theme.Dim)))
	}
	if focus == nil {
		for i := range jobs {
			if jobs[i].Conclusion == "failure" {
				focus = &jobs[i]
				break
			}
		}
	}
	if focus == nil {
		focus = &jobs[len(jobs)-1]
	}
	rows = append(rows, blank(), row(s("steps · "+focus.Name, theme.Dim)))
	for _, st := range focus.Steps {
		g, tok := stepGlyph(st)
		d := "—"
		if !st.Started.IsZero() {
			end := st.Completed
			if end.IsZero() || st.Status != "completed" {
				end = time.Now()
			}
			d = mss(end.Sub(st.Started))
		}
		name := s(" "+st.Name, theme.FG)
		dt := s(d, theme.Dim)
		if g == "●" {
			name.B, dt.FG = true, theme.Hi
		} else if g == "○" {
			name.FG = theme.Dim
		}
		rows = append(rows, row(s(g, tok), name).right(dt))
	}
	logRows := []Row{}
	if focus.Status != "completed" {
		w := "off"
		if m.watch() {
			w = "on (5s)"
		}
		logRows = append(logRows, row(s("GitHub publishes job logs when the job finishes", theme.Dim)), row(s("▌ ", theme.Hi), s("w watch: "+w+" · o open live log on GitHub", theme.Dim)))
	} else if f := m.failures[focus.ID]; f != nil {
		lines := strings.Split(strings.TrimRight(f.Full, "\n"), "\n")
		for _, l := range lines[max(0, len(lines)-5):] {
			logRows = append(logRows, row(colorLogLine(l)))
		}
		logRows = append(logRows, row(s("▌ l full log", theme.Dim)))
	} else {
		logRows = append(logRows, row(s("loading log…", theme.Dim)))
	}
	left := h - 2 - len(rows) - 2
	if left >= len(logRows) {
		rows = append(rows, subBox(inner, theme.Line2, nil, logRows, theme.Panel, false)...)
	}
	return m.r.pane(w, h, theme.BGH, title, rows, theme.BG)
}

// wrapBG makes a sub-box row's background explicit so it survives joining.
func wrapBG(r Row) []Seg {
	out := make([]Seg, len(r.S))
	for i, x := range r.S {
		if x.BG == theme.None {
			x.BG = r.BG
		}
		out[i] = x
	}
	return out
}

func colorLogLine(l string) Seg {
	t := strings.TrimSpace(l)
	switch {
	case strings.HasPrefix(t, "PASS") || strings.HasPrefix(t, "ok ") || strings.HasPrefix(t, "✓"):
		return s(l, theme.OK)
	case strings.HasPrefix(t, "FAIL") || strings.HasPrefix(t, "✗") || strings.HasPrefix(t, "--- FAIL") || strings.Contains(t, "Error"):
		return s(l, theme.Err)
	case strings.HasPrefix(t, "RUNS"):
		return s(l, theme.Hi)
	case strings.HasPrefix(t, "##["):
		return s(l, theme.Dim)
	}
	return s(l, theme.Bash)
}

func (m *Model) paneFailure(r *gh.Run, w, h int) []string {
	if r == nil {
		return m.r.pane(w, h, theme.BGH, []Seg{sb("FAILURES", theme.GH)}, []Row{row(s("✓", theme.OK), s(" no failing runs on your worktrees or their bases", theme.FG))}, theme.BG)
	}
	title := []Seg{sb(fmt.Sprintf("FAILURE ─ #%d · %s", r.Number, r.Branch), theme.Err)}
	var rows []Row
	j := m.failedJob(r.ID)
	if j == nil {
		rows = append(rows, row(s("loading jobs…", theme.Dim)))
		return m.r.pane(w, h, theme.Err, title, rows, theme.BG)
	}
	f := m.failures[j.ID]
	step := ""
	for _, st := range j.Steps {
		if st.Conclusion == "failure" {
			step = st.Name
			break
		}
	}
	head := []Seg{s("job ", theme.FG), s(j.Name, theme.Hi)}
	if step != "" {
		head = append(head, s(" · step "+step, theme.FG))
	}
	if f != nil && f.ExitCode != "" {
		head = append(head, s(" · exit "+f.ExitCode, theme.FG))
	}
	rows = append(rows, row(head...))
	meta := ""
	if len(r.PRs) > 0 {
		meta = fmt.Sprintf("PR #%d · ", r.PRs[0])
	}
	meta += short(r.SHA) + " · " + clock(runDuration(r)) + " · "
	seen := []Seg{s("no agent has seen this yet", theme.Warn)}
	if at := m.st.Handed[r.ID]; at != "" {
		seen = []Seg{s("handed to the agent at "+at, theme.OK)}
	}
	rows = append(rows, row(append([]Seg{s(meta, theme.Dim)}, seen...)...))
	var logRows []Row
	switch {
	case f == nil:
		logRows = append(logRows, row(s("loading log…", theme.Dim)))
	default:
		for _, l := range f.Lines {
			logRows = append(logRows, row(colorLogLine(l)))
		}
		if f.Summary != "" && !contains(f.Lines, f.Summary) {
			logRows = append(logRows, row(s(f.Summary, theme.Dim)))
		}
	}
	room := h - 2 - len(rows) - 2 - 3
	if len(logRows) > room {
		logRows = logRows[:max(1, room)]
	}
	rows = append(rows, subBox(w-4, theme.Line2, nil, logRows, theme.Panel, false)...)
	if k, n := m.flaky(r); k > 0 && k < n {
		rows = append(rows, row(s(fmt.Sprintf("⚠ FLAKY? · %s failed %d of the last %d runs on %s", r.File, k, n, m.runRepo(r).git.Base), theme.Warn)))
	}
	hand := []Seg{fillb(" h hand log to agent ", theme.On, theme.Agent)}
	rest := []Seg{sb("R", theme.Hi), s(" re-run failed jobs  ", theme.FG), sb("l", theme.Hi), s(" full log  ", theme.FG), sb("o", theme.Hi), s(" open on GitHub", theme.FG)}
	if segsWidth(hand)+2+segsWidth(rest) <= w-4 {
		rows = append(rows, row(append(append(hand, s("  ", theme.FG)), rest...)...))
	} else {
		rows = append(rows, blank(), row(hand...), row(rest...))
	}
	return m.r.pane(w, h, theme.Err, title, rows, theme.BG)
}

// flaky counts failures of the same workflow among recent completed runs on the base.
func (m *Model) flaky(r *gh.Run) (fails, total int) {
	rs := m.runRepo(r)
	for i := range rs.gh.Runs {
		x := &rs.gh.Runs[i]
		if x.Branch != rs.git.Base || x.File != r.File || x.Status != "completed" {
			continue
		}
		if total >= 20 {
			break
		}
		total++
		if x.Conclusion == "failure" {
			fails++
		}
	}
	return
}

func (m *Model) openJobLog(jobID int64) {
	f := m.failures[jobID]
	if f == nil {
		return
	}
	m.ov = textOverlay("JOB LOG ─ "+f.Job, f.Full, false)
	m.ov.scroll = max(0, len(m.ov.lines)-(m.h-8))
}
