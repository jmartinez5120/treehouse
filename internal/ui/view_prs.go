package ui

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// prList: open PRs plus PRs merged today, filtered to agent worktrees + mine
// unless showAll.
func (m *Model) prList() []*gh.PR {
	y, mo, d := time.Now().Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
	var out []*gh.PR
	for _, p := range m.allPRs() {
		if p.State != "OPEN" && !(p.State == "MERGED" && p.Merged.After(midnight)) {
			continue
		}
		if o, _ := m.prOrigin(p); !m.prShowAll && m.wtIn(p.Root, p.Branch) == nil && o == nil && p.Author != m.prRepo(p).gh.Viewer {
			continue
		}
		out = append(out, p)
	}
	many := len(m.repos) > 1
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].State == "OPEN") != (out[j].State == "OPEN") {
			return out[i].State == "OPEN"
		}
		if many { // numbers of different repositories do not compare
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].Number > out[j].Number
	})
	return out
}

func (m *Model) selectedPR() *gh.PR {
	l := m.prList()
	if len(l) == 0 {
		return nil
	}
	return l[clamp(m.prSel, 0, len(l)-1)]
}

func (m *Model) prBy(p *gh.PR) string {
	if w := m.wtIn(p.Root, p.Branch); w != nil {
		if s := m.sessionFor(w.Path); s != nil && s.Provider != "agent" {
			return s.Provider
		}
	}
	if _, sb := m.prOrigin(p); sb != nil && sb.By != "" {
		return sb.By
	}
	if p.Author == m.prRepo(p).gh.Viewer && p.Author != "" {
		return "you"
	}
	return "@" + p.Author
}

func checksCell(p *gh.PR) Seg {
	pass, fail, running, total := p.CheckCounts()
	switch {
	case total == 0:
		return s("—", theme.Dim)
	case fail > 0:
		return s(fmt.Sprintf("✗ %d/%d", pass, total), theme.Err)
	case running > 0:
		return s(fmt.Sprintf("● %d/%d", pass, total), theme.Hi)
	}
	return s(fmt.Sprintf("✓ %d/%d", pass, total), theme.OK)
}

func reviewCell(p *gh.PR) Seg {
	switch {
	case p.ReviewDecision == "APPROVED" && p.Approvals > 1:
		return s(fmt.Sprintf("✓ %d approvals", p.Approvals), theme.OK)
	case p.ReviewDecision == "APPROVED":
		return s("✓ approved", theme.OK)
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return s("✗ changes", theme.Err)
	case len(p.Requested) > 0:
		return s("◌ requested", theme.Dim)
	}
	return s("—", theme.Dim)
}

func (m *Model) mergeCell(p *gh.PR) Seg {
	w := m.wtIn(p.Root, p.Branch)
	switch {
	case p.State == "MERGED":
		return s("⇄ merged", theme.Info)
	case p.Mergeable == "CONFLICTING" || (w != nil && w.Conflict != nil):
		return sb("✗ conflict", theme.Err)
	case p.MergeState == "BEHIND" || (w != nil && w.Behind > 0):
		n := 0
		if w != nil {
			n = w.Behind
		}
		if n > 0 {
			return s(fmt.Sprintf("↓%d behind", n), theme.Warn)
		}
		return s("↓ behind", theme.Warn)
	case p.Mergeable == "MERGEABLE":
		return s("✓ clean", theme.OK)
	}
	return s("○ checking", theme.Dim)
}

func (m *Model) viewPRs(W, H int) []string {
	if ok, _, errText := m.ghStatus(); !ok {
		rows := []Row{row(s("✗ ", theme.Err), s("GitHub is not connected: "+firstNonEmpty(errText, "connecting…"), theme.FG)), blank(),
			row(s("Treehouse uses the token from the gh CLI. Run ", theme.Dim), sb("gh auth login", theme.Hi), s(" and it connects within a minute.", theme.Dim))}
		return m.r.pane(W, H, theme.BGH, []Seg{sb("PULL REQUESTS", theme.GH)}, rows, theme.BG)
	}
	list := m.prList()
	sel := clamp(m.prSel, 0, max(0, len(list)-1))
	open, merged := 0, 0
	for _, p := range list {
		if p.State == "OPEN" {
			open++
		} else {
			merged++
		}
	}
	filter := "agents + mine"
	if m.prShowAll {
		filter = "all"
	}
	title := []Seg{sb("PULL REQUESTS", theme.GH), s(fmt.Sprintf(" ─ %d open · %d merged today · filter: %s (f)", open, merged, filter), theme.Dim)}
	inner := W - 4
	cols := []int{6, 30, 17, 10, 9, 12, 10, 6}
	widths := make([]int, len(cols))
	used := 0
	for i, c := range cols {
		widths[i] = inner * c / 100
		used += widths[i]
	}
	widths[1] += inner - used
	cell := func(i int, sg Seg) Seg {
		t := sg.T
		if width(t) > widths[i]-1 {
			t = truncSegs([]Seg{sg}, widths[i]-1)[0].T
			if !strings.HasSuffix(t, "…") {
				t += "…"
			}
		}
		sg.T = t + strings.Repeat(" ", max(0, widths[i]-width(t)))
		return sg
	}
	var rows []Row
	hdr := []string{"PR", "Title", "Worktree", "By", "Checks", "Review", "Merge", "Updated"}
	var hs []Seg
	for i, h := range hdr {
		hs = append(hs, cell(i, sb(h, theme.Dim)))
	}
	rows = append(rows, row(hs...))
	tableH := clamp(len(list)+3, 5, H*45/100)
	visible := tableH - 3
	first := 0
	if sel >= visible {
		first = sel - visible + 1
	}
	for i := first; i < len(list) && i < first+visible; i++ {
		p := list[i]
		dim := p.State != "OPEN"
		num := fmt.Sprintf("#%d", p.Number)
		numSeg := sb("  "+num, theme.FG)
		bg := theme.None
		if i == sel {
			numSeg, bg = sb("▶ "+num, theme.Hi), theme.Sel
		}
		titleSeg := s(p.Title, theme.FG)
		if i == sel {
			titleSeg.FG = theme.Hi
		}
		if p.Draft {
			titleSeg.T += " (draft)"
		}
		if len(m.repos) > 1 {
			// The number carries the repository's color; the title names it.
			titleSeg.T = m.prRepo(p).repo.Name + " · " + titleSeg.T
			if i != sel {
				numSeg.FG = m.repoTok(m.prRepo(p))
			}
		}
		wtSeg := s(p.Branch, theme.Dim)
		if m.wtIn(p.Root, p.Branch) != nil {
			wtSeg.FG = theme.WT
		} else if o, _ := m.prOrigin(p); o != nil {
			// A branch an agent made inside another worktree: ⑂ and its origin.
			wtSeg = s("⑂ "+p.Branch+" ← "+firstNonEmpty(o.Branch, filepath.Base(o.Path)), theme.Agent)
		}
		segs := []Seg{cell(0, numSeg), cell(1, titleSeg), cell(2, wtSeg), cell(3, s(m.prBy(p), theme.Dim)),
			cell(4, checksCell(p)), cell(5, reviewCell(p)), cell(6, m.mergeCell(p)), cell(7, s(ago(p.Updated), theme.Dim))}
		if dim {
			for k := range segs {
				if k != 6 {
					segs[k].FG = theme.Dim
				}
			}
		}
		rows = append(rows, Row{S: segs, BG: bg, Z: zf("pr", i)})
	}
	if len(list) == 0 {
		rows = append(rows, row(s("no pull requests from your worktrees · f shows all", theme.Dim)))
	}
	out := m.r.pane(W, tableH, theme.BGH, title, rows, theme.BG)
	bh := H - tableH
	rw := clamp(W*35/100, 40, 64)
	lw := W - rw
	p := m.selectedPR()
	return append(out, hjoin(m.paneConflict(p, lw, bh), m.paneChecks(p, rw, bh))...)
}

func (m *Model) paneConflict(p *gh.PR, w, h int) []string {
	if p == nil {
		return m.r.pane(w, h, theme.BGH, []Seg{sb("MERGE", theme.GH)}, []Row{row(s("select a pull request", theme.Dim))}, theme.BG)
	}
	wt := m.wtIn(p.Root, p.Branch)
	base := firstNonEmpty(p.Base, m.prRepo(p).git.Base)
	conflict := wt != nil && wt.Conflict != nil
	border, tt := theme.BGH, theme.GH
	label := "MERGE"
	if conflict || p.Mergeable == "CONFLICTING" {
		border, tt, label = theme.Err, theme.Err, "CONFLICT"
	}
	title := []Seg{sb(fmt.Sprintf("%s ─ #%d %s ⇄ %s", label, p.Number, p.Branch, base), tt)}
	var rows []Row
	if p.State == "MERGED" {
		rows = append(rows, row(s("⇄", theme.Info), s(fmt.Sprintf(" merged into %s %s ago", base, ago(p.Merged)), theme.FG)))
		return m.r.pane(w, h, theme.BGH, title, rows, theme.BG)
	}
	if wt == nil {
		if o, sb2 := m.prOrigin(p); o != nil {
			who := "made"
			if sb2.By != "" {
				who = "made by " + sb2.By
			}
			rows = append(rows, row(s("⑂ ", theme.Agent), s(fmt.Sprintf("%s in worktree ", who), theme.FG), sb(firstNonEmpty(o.Branch, filepath.Base(o.Path)), theme.Agent),
				s(fmt.Sprintf(" %s ago", ago(sb2.When)), theme.Dim)))
		}
		rows = append(rows, row(s("no local worktree for "+p.Branch+" · ", theme.Dim), sb("c", theme.Hi), s(" checks it out", theme.Dim)))
		if p.Mergeable == "CONFLICTING" {
			rows = append(rows, row(s("✗", theme.Err), s(" GitHub reports conflicts with "+base, theme.FG)))
		}
		return m.r.pane(w, h, border, title, rows, theme.BG)
	}
	if len(wt.BaseMoved) > 0 {
		segs := []Seg{s(fmt.Sprintf("%s moved %s since the branch point: ", base, plural(len(wt.BaseMoved), "commit")), theme.Dim)}
		for i, c := range wt.BaseMoved {
			if i >= 3 {
				segs = append(segs, s(", …", theme.Dim))
				break
			}
			if i > 0 {
				segs = append(segs, s(", ", theme.Dim))
			}
			ref := c.Hash
			subj := c.Subject
			if mm := rePRRef.FindStringSubmatch(c.Subject); mm != nil {
				ref = "#" + mm[1]
				subj = strings.TrimSpace(rePRRef.ReplaceAllString(subj, ""))
			}
			segs = append(segs, s(ref, theme.FG), s(" "+subj, theme.Dim))
		}
		rows = append(rows, row(segs...))
	} else {
		rows = append(rows, row(s(base+" has not moved since the branch point", theme.Dim)))
	}
	rows = append(rows, blank())
	if !conflict {
		if p.Mergeable == "CONFLICTING" {
			rows = append(rows, row(s("✗", theme.Err), s(" GitHub reports conflicts; the local prediction is clean (fetch pending?)", theme.FG)))
		} else {
			rows = append(rows, row(s("✓", theme.OK), s(" merges cleanly into "+base+" (git merge-tree, nothing checked out)", theme.FG)))
		}
		rows = append(rows, blank(), m.mergeActions(base, false))
		return m.r.pane(w, h, border, title, rows, theme.BG)
	}
	var preview *struct {
		path  string
		lines []string
	}
	for _, f := range wt.Conflict.Files {
		note := "both modified · " + plural(max(f.Hunks, 1), "hunk")
		if isLockfile(f.Path) {
			note += " · regenerate, don't hand-merge"
		} else if preview == nil && len(f.Preview) > 0 {
			preview = &struct {
				path  string
				lines []string
			}{f.Path, f.Preview}
		}
		name := f.Path
		rows = append(rows, row(s("✗", theme.Err), s(" "+padTo(name, 30), theme.FG), s(note, theme.Dim)))
	}
	if preview != nil {
		rows = append(rows, blank(), row(s("preview · "+preview.path, theme.Dim)))
		var pr []Row
		for _, l := range preview.lines {
			tok := theme.Bash
			switch {
			case strings.HasPrefix(l, "<<<<<<<"):
				tok = theme.Err
			case strings.HasPrefix(l, "======="):
				tok = theme.Dim
			case strings.HasPrefix(l, ">>>>>>>"):
				tok = theme.Info
			}
			pr = append(pr, row(s(strings.ReplaceAll(l, "\t", "  "), tok)))
		}
		rows = append(rows, subBox(w-4, theme.Line2, nil, pr, theme.Panel, false)...)
	}
	rows = append(rows, blank(), m.mergeActions(base, true))
	prov := "agent"
	if s := m.sessionFor(wt.Path); s != nil {
		prov = s.Provider
	}
	rows = append(rows, row(s("› to "+prov+": ", theme.Dim), s("“"+conflictPrompt(m.prRepo(p).git.BaseRef, wt.Conflict)+"”", theme.FG)))
	return m.r.pane(w, h, border, title, rows, theme.BG)
}

func padTo(t string, n int) string {
	if width(t) >= n {
		return t + " "
	}
	return t + strings.Repeat(" ", n-width(t))
}

func (m *Model) mergeActions(base string, withHand bool) Row {
	var segs []Seg
	if withHand {
		segs = append(segs, fillb(" h hand to agent ", theme.On, theme.Agent).z("key:h"), s("   ", theme.FG))
	}
	segs = append(segs, sb("r", theme.Hi).z("key:r"), s(" rebase onto "+base, theme.FG).z("key:r"), s("   ", theme.FG),
		sb("m", theme.Hi).z("key:m"), s(" merge "+base+" in", theme.FG).z("key:m"), s("   ", theme.FG),
		sb("o", theme.Hi).z("key:o"), s(" open in $EDITOR", theme.FG).z("key:o"))
	return row(segs...)
}

func (m *Model) paneChecks(p *gh.PR, w, h int) []string {
	rs := m.prRepo(p)
	title := []Seg{sb("CHECKS", theme.GH)}
	var rows []Row
	if p != nil {
		title = []Seg{sb(fmt.Sprintf("CHECKS ─ #%d", p.Number), theme.GH)}
		inner := w - 4
		for _, c := range p.Checks {
			g, tok := checkGlyph(c)
			d := "—"
			switch {
			case c.Status == "COMPLETED" && !c.Started.IsZero() && !c.Completed.IsZero():
				d = mss(c.Completed.Sub(c.Started))
			case !c.Started.IsZero():
				d = mss(time.Since(c.Started))
			}
			rows = append(rows, row(s(g, tok), s(" "+c.Name, theme.FG)).right(s(d, theme.Dim)))
		}
		if len(p.Checks) == 0 {
			rows = append(rows, row(s("no checks reported", theme.Dim)))
		}
		if wt := m.wtByBranch(p.Branch); wt != nil && p.State == "OPEN" && len(p.Checks) > 0 {
			switch {
			case wt.Status.OID != "" && p.HeadSHA != "" && wt.Status.OID != p.HeadSHA:
				rows = append(rows, row(s(fmt.Sprintf("⚠ ran on %s · local branch has moved, push to re-run", short(p.HeadSHA)), theme.Warn)))
			case wt.Behind > 0:
				rows = append(rows, row(s(fmt.Sprintf("⚠ ran on %s · goes stale after the rebase", short(p.HeadSHA)), theme.Warn)))
			}
		}
		rows = append(rows, rule(inner, theme.Line), row(sb("REVIEW", theme.GH)))
		for _, r := range p.Requested {
			t := " " + r + " requested"
			if !p.RequestedAt.IsZero() {
				t += " " + ago(p.RequestedAt) + " ago"
			}
			rows = append(rows, row(s("◌", theme.Dim), s(t, theme.FG)))
		}
		for _, a := range p.ApprovedBy {
			rows = append(rows, row(s("✓", theme.OK), s(" "+a+" approved", theme.FG)))
		}
		if owners := m.codeowners(p); len(owners) > 0 {
			rows = append(rows, row(s("◌", theme.Dim), s(" CODEOWNERS: "+strings.Join(owners, ", "), theme.FG)))
		}
		if len(p.Requested) == 0 && len(p.ApprovedBy) == 0 {
			rows = append(rows, row(s("none requested · ", theme.Dim), sb("R", theme.Hi), s(" requests one", theme.Dim)))
		}
		rows = append(rows, rule(inner, theme.Line))
	}
	rows = append(rows, row(sb("GITHUB SYNC", theme.GH)))
	kw := func(k string, v string) Row { return row(s(padTo(k, 11), theme.Dim), s(v, theme.FG)) }
	rows = append(rows, kw("source", "gh api · poll "+m.cfg.PollInterval().String()+" · ETag cache"))
	if r := rs.gh.Rate; r.Limit > 0 {
		rows = append(rows, kw("rate limit", fmt.Sprintf("%s / %s · resets %s", thousands(r.Remaining), thousands(r.Limit), r.Reset.Local().Format("15:04"))))
	}
	open := 0
	for _, pr := range rs.gh.PRs {
		if pr.State == "OPEN" {
			open++
		}
	}
	rows = append(rows, kw("watching", fmt.Sprintf("%s · %s", plural(len(rs.git.WTs), "branch"), plural(open, "PR"))))
	if len(rs.gh.Feed) > 0 {
		f := rs.gh.Feed[0]
		rows = append(rows, kw("last event", f.When.Local().Format("15:04:05")+" "+f.Text))
	}
	if rs.gh.Err != nil {
		rows = append(rows, row(s("⚠ ", theme.Warn), s(rs.gh.Err.Error(), theme.Dim)))
	}
	return m.r.pane(w, h, theme.BGH, title, rows, theme.BG)
}

// codeowners returns owners for files the PR's worktree changed (last match wins).
func (m *Model) codeowners(p *gh.PR) []string {
	wt := m.wtIn(p.Root, p.Branch)
	if wt == nil {
		return nil
	}
	rules := loadCodeowners(p.Root)
	if len(rules) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range wt.Changed {
		var owners []string
		for _, r := range rules {
			if r.match(f) {
				owners = r.owners
			}
		}
		for _, o := range owners {
			if !seen[o] {
				seen[o] = true
				out = append(out, o)
			}
		}
	}
	return out
}

type ownerRule struct {
	pattern string
	owners  []string
}

func (r ownerRule) match(f string) bool {
	p := r.pattern
	anchored := strings.HasPrefix(p, "/")
	p = strings.TrimPrefix(p, "/")
	if strings.HasSuffix(p, "/") {
		if anchored {
			return strings.HasPrefix(f, p)
		}
		return strings.HasPrefix(f, p) || strings.Contains(f, "/"+p)
	}
	if p == "*" {
		return true
	}
	if ok, _ := path.Match(p, f); ok {
		return true
	}
	if !anchored && !strings.Contains(p, "/") {
		if ok, _ := path.Match(p, path.Base(f)); ok {
			return true
		}
	}
	return strings.HasPrefix(f, strings.TrimSuffix(p, "/**")+"/")
}

func loadCodeowners(root string) []ownerRule {
	for _, p := range []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"} {
		f, err := os.Open(filepath.Join(root, p))
		if err != nil {
			continue
		}
		defer f.Close()
		var rules []ownerRule
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			fs := strings.Fields(l)
			if len(fs) >= 2 {
				rules = append(rules, ownerRule{fs[0], fs[1:]})
			}
		}
		return rules
	}
	return nil
}
