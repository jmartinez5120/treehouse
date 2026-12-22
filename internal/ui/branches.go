package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jmartinez5120/treehouse/internal/agent"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// Agents create branches on the fly inside a worktree: a dynamic workflow
// splits work onto feat/x-tests, a subagent gets its own worktree, a fix
// lands on a side branch and gets its own PR. Treehouse tracks them from
//
//   - the worktree's HEAD reflog: every checkout/switch made in it, even
//     while Treehouse was closed;
//   - the agents' own commands (hooks and transcripts): git checkout -b,
//     switch -c, branch <name>, worktree add — attributed to the session;
//   - Claude Code's subagent records (subagents/*.meta.json): a worktree made
//     for a subagent is the child of the worktree whose session spawned it;
//   - nesting: a worktree inside another (.claude/worktrees/…) is its child.
//
// and shows them with the worktree they came from on the Bridge, the Agents
// panes and the PRs screen.

const trailDays = 14

// MadeRec is a branch or worktree an agent created (persisted).
type MadeRec struct {
	Branch   string    `json:"branch,omitempty"`
	Worktree string    `json:"worktree,omitempty"` // a worktree path it added
	When     time.Time `json:"when"`
	By       string    `json:"by,omitempty"` // provider, e.g. claude-code
	Session  string    `json:"session,omitempty"`
}

// SideBranch is a branch other than the one checked out, made or used in a
// worktree.
type SideBranch struct {
	Name          string
	When          time.Time // created or last switched to
	By            string    // the agent that made it ("" = seen in the reflog)
	Ahead, Behind int       // vs the base
	Upstream      string    // "" = never pushed
	Gone          bool      // upstream deleted (usually: merged and cleaned up)
	Last          time.Time // last commit
	In            string    // a worktree that has it checked out ("" = none)
}

// subagentParents resolves agent.SubagentWorktrees (child path → escaped cwd
// of the spawning session) to parent worktree paths. The session may have run
// in a folder inside its worktree, so the longest worktree whose key is the
// cwd's key or a prefix of it wins.
//
// A subagent worktree whose spawning worktree is gone maps to "": it is an
// orphan, and must not be filed under the checkout its folder sits in.
func subagentParents(wts []WT, spawned map[string]string) map[string]string {
	out := map[string]string{}
	if len(spawned) == 0 {
		return out
	}
	for _, w := range wts {
		cwdKey, ok := spawned[w.Path]
		if !ok {
			continue
		}
		best := ""
		for _, o := range wts {
			if o.Path == w.Path {
				continue
			}
			var in bool
			if filepath.IsAbs(cwdKey) { // the session's own folder: exact
				in = cwdKey == o.Path || strings.HasPrefix(cwdKey, o.Path+string(filepath.Separator))
			} else {
				k := agent.ClaudeProjectKey(o.Path)
				in = cwdKey == k || strings.HasPrefix(cwdKey, k+"-")
			}
			if in && len(o.Path) > len(best) {
				best = o.Path
			}
		}
		out[w.Path] = best
	}
	return out
}

// attachBranches fills each worktree's side branches and parent. It runs in
// the git poller, after every worktree's status and moves are read.
func attachBranches(repo git.Repo, s *GitSnap, made map[string][]MadeRec) {
	infos := git.BranchInfos(repo.Root)
	checkedOut := map[string]string{}
	for _, w := range s.WTs {
		if w.Branch != "" {
			checkedOut[w.Branch] = w.Path
		}
	}
	// Parents, most certain first: the worktree whose Claude Code session
	// spawned this one for a subagent (its folder is always under the main
	// checkout, so nesting would lie); a worktree inside another worktree's
	// folder; one an agent added with git worktree add.
	spawned := subagentParents(s.WTs, agent.SubagentWorktrees())
	for i := range s.WTs {
		w := &s.WTs[i]
		best, isSub := spawned[w.Path]
		w.Orphan = isSub && best == ""
		if w.Orphan {
			w.Parent = ""
			continue
		}
		if best == "" {
			for _, o := range s.WTs {
				if o.Path != w.Path && strings.HasPrefix(w.Path, o.Path+"/") && len(o.Path) > len(best) {
					best = o.Path
				}
			}
		}
		if best == "" {
			for parent, recs := range made {
				for _, r := range recs {
					if r.Worktree != "" && filepath.Clean(r.Worktree) == w.Path && parent != w.Path {
						best = parent
					}
				}
			}
		}
		w.Parent = best
	}
	childOf := map[string]string{} // checked-out branch → its worktree's parent
	for _, w := range s.WTs {
		if w.Parent != "" && w.Branch != "" {
			childOf[w.Branch] = w.Parent
		}
	}
	for i := range s.WTs {
		w := &s.WTs[i]
		type cand struct {
			when      time.Time
			by, short string
		}
		cands := map[string]cand{}
		note := func(b string, t time.Time, by string) {
			if b == "" || b == w.Branch || b == s.Base {
				return
			}
			c, ok := cands[b]
			if !ok || t.After(c.when) {
				c.when = t
			}
			if by != "" {
				c.by = by // the agent's record names the author; the reflog never does
			}
			cands[b] = c
		}
		// The reflog: on the base checkout only agent-made branches count
		// (people switch there all day); elsewhere every switch does.
		if !w.IsMain {
			for _, mv := range w.Moves {
				note(mv.From, mv.When, "")
				note(mv.To, mv.When, "")
			}
		}
		for _, r := range made[w.Path] {
			note(r.Branch, r.When, r.By)
		}
		names := make([]string, 0, len(cands))
		for b := range cands {
			names = append(names, b)
		}
		// Newest first, at most 12: each costs a rev-list per poll.
		sort.Slice(names, func(a, b int) bool { return cands[names[a]].when.After(cands[names[b]].when) })
		if len(names) > 12 {
			names = names[:12]
		}
		for _, b := range names {
			c := cands[b]
			info, ok := infos[b]
			if !ok || childOf[b] == w.Path {
				continue // deleted, or it is a sub-worktree lane of its own
			}
			sb := SideBranch{Name: b, When: c.when, By: c.by, Upstream: info.Upstream, Gone: info.Gone, Last: info.Last}
			if p := checkedOut[b]; p != "" && p != w.Path {
				sb.In = p
			}
			sb.Ahead, sb.Behind = git.AheadBehind(repo.Root, s.BaseRef, b)
			w.Side = append(w.Side, sb)
		}
		sort.SliceStable(w.Side, func(a, b int) bool {
			if w.Side[a].Gone != w.Side[b].Gone {
				return !w.Side[a].Gone // still in play before done-and-deleted
			}
			return w.Side[a].When.After(w.Side[b].When)
		})
	}
}

// recordMade notes what an agent's shell command created.
func (m *Model) recordMade(s *Session, cmd string, ts time.Time, live bool) {
	if s == nil || s.Worktree == "" {
		return
	}
	if i := strings.Index(cmd, " → "); i >= 0 {
		cmd = cmd[:i]
	}
	for _, c := range git.ParseCreates(cmd) {
		rec := MadeRec{Branch: c.Branch, When: ts, By: s.Provider, Session: s.ID}
		if c.Worktree != "" {
			p := c.Worktree
			if !filepath.IsAbs(p) {
				p = filepath.Join(s.Worktree, p)
			}
			rec.Worktree = filepath.Clean(p)
		}
		if m.addMade(s.Worktree, rec) && live {
			what := "new branch " + rec.Branch
			if rec.Worktree != "" {
				what = "new worktree " + filepath.Base(rec.Worktree)
				if rec.Branch != "" {
					what += " on " + rec.Branch
				}
			}
			s.addLog(event.Event{TS: ts, Kind: event.Git, Detail: "⑂ " + what})
			m.pushTicker(tickerItem{TS: ts, Text: m.wtName(s.Worktree) + " ⑂ " + what})
		}
	}
}

// addMade stores a record once; it reports whether it was new.
func (m *Model) addMade(path string, rec MadeRec) bool {
	for _, r := range m.st.Made[path] {
		if r.Branch == rec.Branch && r.Worktree == rec.Worktree {
			return false
		}
	}
	recs := append(m.st.Made[path], rec)
	// Keep a month, at most 60 per worktree.
	var kept []MadeRec
	for _, r := range recs {
		if time.Since(r.When) < 30*24*time.Hour {
			kept = append(kept, r)
		}
	}
	if len(kept) > 60 {
		kept = kept[len(kept)-60:]
	}
	m.st.Made[path] = kept
	m.st.save()
	m.shareMade()
	return true
}

// shareMade hands the records to the git pollers.
func (m *Model) shareMade() {
	cp := make(map[string][]MadeRec, len(m.st.Made))
	for k, v := range m.st.Made {
		cp[k] = append([]MadeRec(nil), v...)
	}
	for _, r := range m.repos {
		r.sh.mu.Lock()
		r.sh.made = cp
		r.sh.mu.Unlock()
		r.sh.kickGit()
	}
}

// noticeSwitches logs branch switches between two snapshots of a repository.
func (m *Model) noticeSwitches(prev, cur []WT) {
	was := map[string]string{}
	for _, w := range prev {
		was[w.Path] = w.Branch
	}
	for _, w := range cur {
		old, ok := was[w.Path]
		if !ok || old == w.Branch || old == "" || w.Branch == "" {
			continue
		}
		// Not credited to the agent: a person may have switched. The agent's
		// own commands (recordMade) are what say who made a branch.
		now := time.Now()
		// Named by its folder: the branch is the thing that just changed.
		where := filepath.Base(w.Path)
		if len(m.repos) > 1 && w.R != nil {
			where = w.R.repo.Name + " " + where
		}
		m.pushTicker(tickerItem{TS: now, Text: where + fmt.Sprintf(" ⑂ switched %s → %s", old, w.Branch)})
	}
}

func (m *Model) wtName(path string) string {
	w := m.wtByPath(path)
	if w == nil {
		return filepath.Base(path)
	}
	if len(m.repos) > 1 && w.R != nil {
		return w.R.repo.Name + " " + w.Branch
	}
	return w.Branch
}

// branchOrigin is the worktree a branch was made or used in, when it is not
// checked out anywhere itself.
func (m *Model) branchOrigin(root, branch string) (*WT, *SideBranch) {
	r := m.repoByRoot(root)
	if r == nil {
		return nil, nil
	}
	for i := range r.git.WTs {
		w := &r.git.WTs[i]
		for k := range w.Side {
			if w.Side[k].Name == branch {
				return w, &w.Side[k]
			}
		}
	}
	return nil, nil
}

// sideState is a side branch's short state: its PR, else push/ahead.
func (m *Model) sideState(r *repoState, b SideBranch) []Seg {
	if p := r.prFor(b.Name); p != nil {
		segs := []Seg{s(fmt.Sprintf("#%d", p.Number), theme.FG)}
		switch {
		case p.State == "MERGED":
			segs = append(segs, s(" merged", theme.Info))
		case p.State == "CLOSED":
			segs = append(segs, s(" closed", theme.Dim))
		default:
			pass, fail, running, total := p.CheckCounts()
			switch {
			case total == 0:
			case fail > 0:
				segs = append(segs, s(" ✗", theme.Err))
			case running > 0:
				segs = append(segs, s(" ●", theme.Hi))
			case pass == total:
				segs = append(segs, s(" ✓", theme.OK))
			}
		}
		return segs
	}
	switch {
	case b.Gone:
		return []Seg{s("upstream gone", theme.Dim)}
	case b.Upstream == "":
		return []Seg{s(fmt.Sprintf("↑%d local", b.Ahead), theme.Dim)}
	}
	return []Seg{s(fmt.Sprintf("↑%d pushed", b.Ahead), theme.Dim)}
}

// sideSummary is a lane's branches line: "⑂ feat/a #91 ✓ · feat/b ↑2 local · +1".
func (m *Model) sideSummary(w *WT, room int) []Seg {
	if len(w.Side) == 0 {
		return nil
	}
	segs := []Seg{s("⑂ ", theme.Agent)}
	for i, b := range w.Side {
		item := append([]Seg{s(b.Name+" ", theme.Agent)}, m.sideState(w.R, b)...)
		rest := len(w.Side) - i - 1
		if i > 0 && segsWidth(segs)+segsWidth(item)+8 > room {
			segs = append(segs, s(fmt.Sprintf(" · +%d", rest+1), theme.Dim))
			break
		}
		if i > 0 {
			segs = append(segs, s(" · ", theme.Dim))
		}
		segs = append(segs, item...)
	}
	return segs
}

// sideRows is the Bridge's "branches from this worktree" block.
func (m *Model) sideRows(w *WT, inner, limit int) []Row {
	if len(w.Side) == 0 && len(w.Moves) == 0 {
		return nil
	}
	title := fmt.Sprintf("BRANCHES FROM THIS WORKTREE (%d)", len(w.Side))
	rows := []Row{row(sb(title, theme.Agent))}
	if len(w.Moves) > 0 && w.Moves[0].From != w.Branch && !w.IsMain {
		rows = append(rows, row(s("started on ", theme.Dim), s(w.Moves[0].From, theme.FG), s(fmt.Sprintf(" · %s since", plural(len(w.Moves), "switch")), theme.Dim)))
	}
	nw := 0
	for _, b := range w.Side {
		nw = max(nw, width(b.Name)+1)
	}
	nw = min(nw, inner/2)
	for i, b := range w.Side {
		if i >= limit {
			rows = append(rows, row(s(fmt.Sprintf("+%d more · ⏎ lists them", len(w.Side)-limit), theme.Dim)))
			break
		}
		segs := []Seg{s("⑂ ", theme.Agent), sb(padTo(b.Name, nw), theme.Agent)}
		segs = append(segs, m.sideState(w.R, b)...)
		who := "seen"
		if b.By != "" {
			who = strings.TrimSuffix(b.By, "-code") // claude-code → claude
		}
		meta := fmt.Sprintf(" · %s %s", who, ago(b.When))
		if b.Behind > 0 {
			meta = fmt.Sprintf(" · ↓%d", b.Behind) + meta
		}
		if b.In != "" {
			meta += " · checked out in " + filepath.Base(b.In)
		}
		segs = append(segs, s(meta, theme.Dim))
		rows = append(rows, row(segs...))
	}
	return rows
}

// orderWithChildren puts each sub-worktree right after its parent lane.
func orderWithChildren(ls []*WT) []*WT {
	idx := map[string]bool{}
	for _, w := range ls {
		idx[w.Path] = true
	}
	children := map[string][]*WT{}
	var roots []*WT
	for _, w := range ls {
		if w.Parent != "" && idx[w.Parent] {
			children[w.Parent] = append(children[w.Parent], w)
		} else {
			roots = append(roots, w)
		}
	}
	out := make([]*WT, 0, len(ls))
	var walk func(w *WT, depth int)
	walk = func(w *WT, depth int) {
		out = append(out, w)
		if depth > 4 {
			return
		}
		for _, c := range children[w.Path] {
			walk(c, depth+1)
		}
	}
	for _, w := range roots {
		walk(w, 0)
	}
	return out
}

// prOrigin describes where an agent's PR branch came from, for the PRs screen.
func (m *Model) prOrigin(p *gh.PR) (*WT, *SideBranch) {
	if p == nil || m.wtIn(p.Root, p.Branch) != nil {
		return nil, nil
	}
	return m.branchOrigin(p.Root, p.Branch)
}
