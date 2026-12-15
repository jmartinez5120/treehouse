package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// repoState is one watched repository: its worktrees, GitHub data and the
// pollers that keep them fresh. The Bridge shows the worktrees of every
// repoState together.
type repoState struct {
	repo git.Repo
	// cfg is the global config plus the repo's own .th.toml; it decides
	// the base branch and how new worktrees of this repo are laid out.
	cfg       config.Config
	onboarded bool // in config.Repos; false = found through an agent's hook
	color     int  // index into the theme's RepoColors
	git       GitSnap
	gh        gh.Snapshot
	ghc       *gh.Client
	ghErr     string
	ghSynced  bool
	slug      string // owner/name on GitHub, else the directory name
	sh        *shared
	stop      chan struct{}
}

// shared is per-repo state its pollers read from their goroutines.
type shared struct {
	mu       sync.Mutex
	branches []string
	base     string
	haveJobs map[int64]bool
	selRun   int64
	gitKick  chan struct{}
	ghKick   chan struct{}
	made     map[string][]MadeRec // what agents created, by worktree path
}

func (sh *shared) kickGit() {
	select {
	case sh.gitKick <- struct{}{}:
	default:
	}
}

func (sh *shared) kickGH() {
	select {
	case sh.ghKick <- struct{}{}:
	default:
	}
}

func (r *repoState) root() string { return r.repo.Root }

// freeColor picks the least used repository color (the lowest such index),
// so repositories differ as long as the theme has colors left.
func (m *Model) freeColor() int {
	n := len(m.th.RepoColors())
	use := make([]int, n)
	for _, r := range m.repos {
		use[r.color%n]++
	}
	best := 0
	for i := range use {
		if use[i] < use[best] {
			best = i
		}
	}
	return best
}

// repoTok is the repository's color in the current theme.
func (m *Model) repoTok(r *repoState) theme.Tok {
	if r == nil {
		return theme.Dim
	}
	cs := m.th.RepoColors()
	return cs[r.color%len(cs)]
}

// label is how the repo is named on screen.
func (r *repoState) label() string { return firstNonEmpty(r.slug, r.repo.Name) }

type (
	gitMsg struct {
		root string
		snap GitSnap
	}
	ghMsg struct {
		root string
		snap gh.Snapshot
	}
	ghClientMsg struct {
		root string
		c    *gh.Client
		err  string
	}
	// repoFoundMsg answers a lookup of the repository containing dir.
	repoFoundMsg struct {
		dir  string
		repo git.Repo
		err  error
	}
)

// addRepo starts watching a repository. It returns the existing state when
// the repo is already watched (marking it onboarded if asked).
func (m *Model) addRepo(repo git.Repo, onboarded bool) *repoState {
	if r := m.repoByRoot(repo.Root); r != nil {
		r.onboarded = r.onboarded || onboarded
		return r
	}
	delete(m.removed, repo.Root)
	cfg, err := config.Load(repo.Root)
	if err != nil {
		cfg = m.cfg
	}
	// Settings that are not about the repo always follow the global config.
	cfg.Theme, cfg.Repos, cfg.GitHub, cfg.Pricing = m.cfg.Theme, m.cfg.Repos, m.cfg.GitHub, m.cfg.Pricing
	base := cfg.Base
	if base == "" {
		base = repo.DefaultBase()
	}
	r := &repoState{
		repo: repo, cfg: cfg, onboarded: onboarded, slug: repo.Name,
		sh:   &shared{base: base, haveJobs: map[int64]bool{}, gitKick: make(chan struct{}, 1), ghKick: make(chan struct{}, 1)},
		stop: make(chan struct{}),
	}
	r.git.Base, r.git.BaseRef = base, repo.BaseRef(base)
	r.color = m.freeColor()
	m.repos = append(m.repos, r)
	sort.SliceStable(m.repos, func(i, j int) bool {
		return strings.ToLower(m.repos[i].repo.Name) < strings.ToLower(m.repos[j].repo.Name)
	})
	if m.running {
		m.startRepo(r)
	}
	return r
}

func (m *Model) startRepo(r *repoState) {
	go m.gitLoop(r)
	go m.ghLoop(r)
}

// removeRepo stops watching a repository.
// confirmRemoveRepo asks, then stops watching r and forgets it in the
// settings. Nothing on disk changes.
func (m *Model) confirmRemoveRepo(r *repoState) {
	root, name := r.root(), r.repo.Name
	q := fmt.Sprintf("Stop watching %s? Its %s leave the Bridge. Nothing on disk changes: no worktree, branch or file is touched, and you can onboard it again any time.",
		config.Tilde(root), plural(len(r.git.WTs), "worktree"))
	ov := confirmOverlay("REMOVE "+strings.ToUpper(name)+" FROM ONE TREE", q, func(m *Model) tea.Cmd {
		m.removeRepo(root)
		if m.cfg.RemoveRepo(root) {
			if err := config.Save(m.cfg); err != nil {
				m.setFlash("settings not saved: "+err.Error(), true)
				return nil
			}
		}
		m.setFlash("stopped watching "+name+" · a onboards it again", false)
		return nil
	})
	if n := len(m.liveIn(r)); n > 0 {
		ov.lines = append(ov.lines, fmt.Sprintf("⚠ %s running in it keep running; Treehouse just stops showing them.", plural(n, "agent")))
	}
	if cwd, err := os.Getwd(); err == nil && (cwd == root || strings.HasPrefix(cwd, root+"/")) {
		ov.lines = append(ov.lines, "Note: Treehouse was started inside it; starting th there again onboards it again.")
	}
	m.ov = ov
}

// liveIn lists the live agent sessions in r's worktrees.
func (m *Model) liveIn(r *repoState) []*Session {
	var out []*Session
	for _, s := range m.liveSessions() {
		if w := m.wtByPath(s.Worktree); w != nil && w.R == r {
			out = append(out, s)
		}
	}
	return out
}

func (m *Model) removeRepo(root string) {
	for i, r := range m.repos {
		if r.root() == filepath.Clean(root) {
			close(r.stop)
			m.removed[r.root()] = true
			m.repos = append(m.repos[:i:i], m.repos[i+1:]...)
			m.updateRoots()
			m.sel = clamp(m.sel, 0, max(0, len(m.lanes())-1))
			return
		}
	}
}

// onboard adds the repository containing dir to the saved list and starts
// watching it.
func (m *Model) onboard(dir string) (*repoState, error) {
	dir = config.ExpandHome(strings.TrimSpace(dir))
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, &onboardErr{"no such directory: " + config.Tilde(dir)}
	}
	repo, err := git.Discover(dir)
	if err != nil {
		return nil, &onboardErr{config.Tilde(dir) + " is not inside a git repository"}
	}
	r := m.addRepo(repo, true)
	if m.cfg.AddRepo(repo.Root) {
		if err := config.Save(m.cfg); err != nil {
			return r, err
		}
	}
	return r, nil
}

type onboardErr struct{ s string }

func (e *onboardErr) Error() string { return e.s }

// holdOrphan keeps an event from a worktree Treehouse does not know yet, to
// replay when its repository's first snapshot arrives.
func (m *Model) holdOrphan(ev event.Event) {
	m.orphans = append(m.orphans, ev)
	if len(m.orphans) > 200 {
		m.orphans = m.orphans[len(m.orphans)-100:]
	}
}

// replayOrphans feeds held events whose worktree is now known.
func (m *Model) replayOrphans() tea.Cmd {
	if len(m.orphans) == 0 {
		return nil
	}
	var keep []event.Event
	var cmds []tea.Cmd
	held := m.orphans
	m.orphans = nil
	for _, ev := range held {
		switch {
		case m.wtByPath(ev.Cwd) != nil:
			cmds = append(cmds, m.ingest(ev, nil))
		case time.Since(ev.TS) < 2*time.Minute:
			keep = append(keep, ev)
		}
	}
	m.orphans = append(keep, m.orphans...)
	return tea.Batch(cmds...)
}

// dismissed reports whether dir is in a repository the user took off the
// Bridge in this run (so its agents do not bring it straight back).
func (m *Model) dismissed(dir string) bool {
	dir = filepath.Clean(dir)
	for root := range m.removed {
		if dir == root || strings.HasPrefix(dir, root+"/") {
			return true
		}
	}
	return false
}

// discoverRepo looks up, off the UI goroutine, the repository an agent works
// in, so agents in repositories nobody onboarded still show up.
func (m *Model) discoverRepo(dir string) tea.Cmd {
	dir = filepath.Clean(dir)
	if t, ok := m.lookedUp[dir]; ok && time.Since(t) < 10*time.Minute {
		return nil
	}
	m.lookedUp[dir] = time.Now()
	return func() tea.Msg {
		repo, err := git.Discover(dir)
		return repoFoundMsg{dir: dir, repo: repo, err: err}
	}
}

func (m *Model) repoByRoot(root string) *repoState {
	root = filepath.Clean(root)
	for _, r := range m.repos {
		if r.root() == root {
			return r
		}
	}
	return nil
}

// allWTs is every worktree of every watched repository.
func (m *Model) allWTs() []*WT {
	var out []*WT
	for _, r := range m.repos {
		for i := range r.git.WTs {
			out = append(out, &r.git.WTs[i])
		}
	}
	return out
}

// curRepo is the repository the current screen points at: the selected
// worktree's, PR's or run's; else the first one.
func (m *Model) curRepo() *repoState {
	switch m.scr {
	case scrPRs:
		if p := m.selectedPR(); p != nil {
			if r := m.repoByRoot(p.Root); r != nil {
				return r
			}
		}
	case scrCI:
		if run := m.selectedRun(); run != nil {
			if r := m.repoByRoot(run.Root); r != nil {
				return r
			}
		}
	case scrAgents:
		if s := m.selectedAgent(); s != nil {
			if w := m.wtByPath(s.Worktree); w != nil {
				return w.R
			}
		}
	}
	if w := m.selectedWT(); w != nil {
		return w.R
	}
	if len(m.repos) > 0 {
		return m.repos[0]
	}
	return nil
}

func (m *Model) repoIndex(r *repoState) int {
	for i, x := range m.repos {
		if x == r {
			return i
		}
	}
	return 0
}

// reloadRepoConfigs re-reads each repository's settings after the global
// ones changed (a repository's .th.toml still wins).
func (m *Model) reloadRepoConfigs() {
	for _, r := range m.repos {
		cfg, err := config.Load(r.root())
		if err != nil {
			cfg = m.cfg
		}
		cfg.Theme, cfg.Repos, cfg.GitHub, cfg.Pricing = m.cfg.Theme, m.cfg.Repos, m.cfg.GitHub, m.cfg.Pricing
		r.cfg = cfg
	}
}

func (m *Model) exampleRepoName() string {
	if r := m.curRepo(); r != nil {
		return r.repo.Name
	}
	return "repo"
}

// ghClient is any connected GitHub client (they share one gh token).
func (m *Model) ghClient() *gh.Client {
	for _, r := range m.repos {
		if r.ghc != nil {
			return r.ghc
		}
	}
	return nil
}

// ghStatus summarizes GitHub access across repositories for the header.
func (m *Model) ghStatus() (ok bool, synced time.Time, errText string) {
	for _, r := range m.repos {
		if r.ghc != nil {
			ok = true
			if r.gh.At.After(synced) {
				synced = r.gh.At
			}
		} else if errText == "" && r.ghErr != "" {
			errText = r.ghErr
		}
	}
	return
}

// ghWarn reports a GitHub poll error in any connected repository.
func (m *Model) ghWarn() bool {
	for _, r := range m.repos {
		if r.ghc != nil && r.gh.Err != nil {
			return true
		}
	}
	return false
}

// scopeLabel names what Treehouse watches, for the header.
func (m *Model) scopeLabel() string {
	switch len(m.repos) {
	case 0:
		return "no repositories · a to add some"
	case 1:
		return m.repos[0].label()
	}
	return plural(len(m.repos), "repo")
}

// scopeSegs is the header's repository key: each name in its color.
func (m *Model) scopeSegs() []Seg {
	if len(m.repos) < 2 {
		return []Seg{s(" ▸ "+m.scopeLabel()+"  ", theme.Dim)}
	}
	segs := []Seg{s(" ▸ ", theme.Dim)}
	for i, r := range m.repos {
		if i == 5 {
			segs = append(segs, s(fmt.Sprintf(" +%d", len(m.repos)-5), theme.Dim))
			break
		}
		if i > 0 {
			segs = append(segs, s(" ", theme.Dim))
		}
		segs = append(segs, s("▎", m.repoTok(r)), sb(r.repo.Name, m.repoTok(r)))
	}
	return append(segs, s("  ", theme.Dim))
}

// allPRs is the PRs of every repository (each carries its Root).
func (m *Model) allPRs() []*gh.PR {
	var out []*gh.PR
	for _, r := range m.repos {
		for i := range r.gh.PRs {
			out = append(out, &r.gh.PRs[i])
		}
	}
	return out
}

// allRuns is the workflow runs of every repository, newest first.
func (m *Model) allRuns() []*gh.Run {
	var out []*gh.Run
	for _, r := range m.repos {
		for i := range r.gh.Runs {
			out = append(out, &r.gh.Runs[i])
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// updateRoots tells the transcript watcher which directories to follow.
func (m *Model) updateRoots() {
	var roots []string
	for _, w := range m.allWTs() {
		roots = append(roots, filepath.Clean(w.Path))
	}
	m.rootsMu.Lock()
	m.allRoots = roots
	m.rootsMu.Unlock()
}

// --- pollers --------------------------------------------------------------------

func (m *Model) gitLoop(r *repoState) {
	var lastFetch time.Time
	if st, err := os.Stat(filepath.Join(r.repo.Root, ".git", "FETCH_HEAD")); err == nil {
		lastFetch = st.ModTime()
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	fetchErr := ""
	for {
		if time.Since(lastFetch) > 90*time.Second {
			if err := r.repo.Fetch(); err != nil {
				fetchErr = err.Error()
			} else {
				fetchErr = ""
			}
			lastFetch = time.Now()
		}
		r.sh.mu.Lock()
		base, made := r.sh.base, r.sh.made
		r.sh.mu.Unlock()
		snap := gitSnapshot(r.repo, base, made)
		snap.Fetched, snap.FetchError = lastFetch, fetchErr
		select {
		case m.bus <- gitMsg{root: r.root(), snap: snap}:
		case <-r.stop:
			return
		case <-m.stop:
			return
		}
		select {
		case <-m.stop:
			return
		case <-r.stop:
			return
		case <-t.C:
		case <-r.sh.gitKick:
		}
	}
}

func (m *Model) ghLoop(r *repoState) {
	var c *gh.Client
	var prev *gh.Snapshot
	branchPR := map[string]int{}
	for {
		if c == nil {
			cl, err := gh.New(r.repo.RemoteURL())
			msg := ghClientMsg{root: r.root(), c: cl}
			if err != nil {
				msg = ghClientMsg{root: r.root(), err: err.Error()}
			} else {
				c = cl
			}
			select {
			case m.bus <- msg:
			case <-r.stop:
				return
			}
		}
		if c != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			snap := c.Poll(ctx, prev, branchPR, func(runs []gh.Run) []int64 { return r.jobsWanted(runs) })
			cancel()
			prev = &snap
			select {
			case m.bus <- ghMsg{root: r.root(), snap: snap}:
			case <-r.stop:
				return
			}
		}
		interval := m.pollEvery()
		if m.watchCI.Load() {
			interval = 5 * time.Second
		}
		if c == nil {
			interval = time.Minute
		}
		select {
		case <-m.stop:
			return
		case <-r.stop:
			return
		case <-time.After(interval):
		case <-r.sh.ghKick:
		}
	}
}

// pollEvery is the GitHub poll interval, readable from poller goroutines.
func (m *Model) pollEvery() time.Duration {
	if d := m.pollNS.Load(); d > 0 {
		return time.Duration(d)
	}
	return 15 * time.Second
}

// jobsWanted picks the runs whose jobs the CI screen and lanes need.
func (r *repoState) jobsWanted(runs []gh.Run) []int64 {
	r.sh.mu.Lock()
	defer r.sh.mu.Unlock()
	tracked := map[string]bool{r.sh.base: true}
	for _, b := range r.sh.branches {
		tracked[b] = true
	}
	latest := map[string]bool{}
	var ids []int64
	for _, run := range runs {
		key := run.Branch + "\x00" + run.File
		if !tracked[run.Branch] || latest[key] {
			continue
		}
		latest[key] = true
		if run.Status == "completed" && r.sh.haveJobs[run.ID] && run.ID != r.sh.selRun {
			continue
		}
		ids = append(ids, run.ID)
		if len(ids) >= 14 {
			break
		}
	}
	return ids
}

// kickAll refreshes git and GitHub for every repository.
func (m *Model) kickAll() {
	for _, r := range m.repos {
		r.sh.kickGit()
		r.sh.kickGH()
	}
}

// --- per-repo lookups ---------------------------------------------------------------

// wtByBranch finds a worktree of repository root by branch.
func (m *Model) wtIn(root, branch string) *WT {
	r := m.repoByRoot(root)
	if r == nil {
		return nil
	}
	for i := range r.git.WTs {
		if r.git.WTs[i].Branch == branch {
			return &r.git.WTs[i]
		}
	}
	return nil
}

// prFor is the PR of a worktree's branch in its repository.
func (m *Model) prFor(w *WT) *gh.PR {
	if w == nil || w.R == nil {
		return nil
	}
	return w.R.prFor(w.Branch)
}

func (r *repoState) prFor(branch string) *gh.PR {
	var best *gh.PR
	for i := range r.gh.PRs {
		p := &r.gh.PRs[i]
		if p.Branch != branch {
			continue
		}
		if best == nil || (p.State == "OPEN" && best.State != "OPEN") || (p.State == best.State && p.Updated.After(best.Updated)) {
			best = p
		}
	}
	return best
}

// repoOf is the repository of the worktree containing path.
func (m *Model) repoOf(path string) *repoState {
	if w := m.wtByPath(path); w != nil {
		return w.R
	}
	return nil
}

// repoOfJob finds the repository a CI job belongs to.
func (m *Model) repoOfJob(jobID int64) *repoState {
	for runID, jobs := range m.jobs {
		for _, j := range jobs {
			if j.ID == jobID {
				return m.repoOfRun(runID)
			}
		}
	}
	return nil
}

// repoOfRun finds the repository a CI run or job belongs to.
func (m *Model) repoOfRun(runID int64) *repoState {
	for _, r := range m.repos {
		for _, run := range r.gh.Runs {
			if run.ID == runID {
				return r
			}
		}
	}
	return nil
}

// --- onboarding UI -----------------------------------------------------------

// openAdd is "add repo" (a): the repositories in your repositories folder,
// to add with space. The first time, it asks where that folder is.
func (m *Model) openAdd() {
	if d := config.ExpandHome(m.cfg.ReposDir); d != "" {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			m.openBrowser(d)
			return
		}
	}
	m.askLocation(m.defaultReposDir())
}

// askLocation asks where the repositories are (first time, or c).
func (m *Model) askLocation(start string) {
	ov := m.promptOverlay("ADD REPOSITORIES", config.Tilde(start)+"/",
		"Where are your repositories? The folder that holds them: Treehouse lists every repository in it, ready to add with space. Or one repository's own path. · tab completes",
		func(m *Model, v string) tea.Cmd {
			m.setLocation(v)
			return nil
		})
	ov.paths, ov.action = true, "show repositories"
	m.ov = ov
}

// setLocation remembers the repositories folder and lists it. A single
// repository's path lists its folder instead, with it selected.
func (m *Model) setLocation(v string) {
	dir := config.ExpandHome(strings.TrimSpace(v))
	if dir == "" {
		return
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		m.setFlash("no such folder: "+config.Tilde(dir), true)
		m.askLocation(filepath.Dir(dir))
		return
	}
	if r, err := git.Discover(dir); err == nil && r.Root == dir && countRepos(dir) == 0 {
		// One repository, not a folder of them: show it among its neighbours.
		m.openBrowser(filepath.Dir(dir))
		m.browseTo(filepath.Dir(dir), filepath.Base(dir))
		m.setFlash("space adds "+filepath.Base(dir), false)
		return
	}
	m.cfg.ReposDir = config.Tilde(dir)
	if err := config.Save(m.cfg); err != nil {
		m.setFlash("settings not saved: "+err.Error(), true)
	}
	m.openBrowser(dir)
}

// openRepos shows the watched repositories (O).
func (m *Model) openRepos() {
	m.ov = &overlay{kind: ovRepos, title: "REPOSITORIES", border: theme.Hi}
}

func (m *Model) reposRows(inner int) []Row {
	o := m.ov
	var rows []Row
	if len(m.repos) == 0 {
		rows = append(rows, row(s("No repositories yet. Press ", theme.Dim), sb("a", theme.Hi), s(" to add repositories, or run th inside one.", theme.Dim)))
	}
	o.sel = clamp(o.sel, 0, max(0, len(m.repos)-1))
	for i, r := range m.repos {
		bg := theme.None
		mark := "  "
		if i == o.sel {
			bg, mark = theme.Sel, "▶ "
		}
		glyph, gtok, how := "✓", theme.OK, "onboarded"
		if !r.onboarded {
			glyph, gtok, how = "◌", theme.Warn, "found through an agent · k keeps it"
		}
		live, wait := 0, 0
		for _, w := range r.git.WTs {
			if s := m.sessionFor(w.Path); s != nil && s.live() {
				live++
				if s.State == stWait {
					wait++
				}
			}
		}
		stat := fmt.Sprintf("%s · %d live", plural(len(r.git.WTs), "worktree"), live)
		segs := []Seg{s(mark, theme.Hi), s(glyph+" ", gtok), sb(padTo(r.label(), 34), m.repoTok(r)), s(padTo(tailPath(config.Tilde(r.root()), 29), 30), theme.Dim), s(stat, theme.FG)}
		if wait > 0 {
			segs = append(segs, s(fmt.Sprintf(" · ◈ %d waiting", wait), theme.Err))
		}
		rows = append(rows, Row{S: segs, BG: bg, Z: zf("ovrepo", i)})
		rows = append(rows, Row{S: []Seg{s("    "+how, theme.Dim)}, BG: bg, Z: zf("ovrepo", i)})
	}
	rows = append(rows, blank())
	rows = append(rows, row(sb("a", theme.Hi).z("ovkey:a"), s(" add repositories   ", theme.Dim).z("ovkey:a"),
		sb("d", theme.Hi).z("ovkey:d"), s(" remove   ", theme.Dim).z("ovkey:d"),
		sb("k", theme.Hi).z("ovkey:k"), s(" keep   ", theme.Dim).z("ovkey:k"),
		sb("⏎", theme.Hi).z("ovkey:enter"), s(" show its worktrees   ", theme.Dim).z("ovkey:enter"),
		sb("esc", theme.Hi).z("ovkey:esc"), s(" close", theme.Dim).z("ovkey:esc")))
	rows = append(rows, row(s("removing only stops watching: worktrees, branches and files stay as they are", theme.Dim)))
	return rows
}

func (m *Model) reposKey(k tea.KeyMsg) tea.Cmd {
	o := m.ov
	var sel *repoState
	if o.sel >= 0 && o.sel < len(m.repos) {
		sel = m.repos[o.sel]
	}
	switch k.String() {
	case "esc", "q", "O":
		m.ov = nil
	case "up":
		o.sel--
	case "down":
		o.sel++
	case "a":
		m.openAdd()
	case "k":
		if sel != nil && !sel.onboarded {
			sel.onboarded = true
			if m.cfg.AddRepo(sel.root()) {
				if err := config.Save(m.cfg); err != nil {
					m.setFlash("settings not saved: "+err.Error(), true)
					return nil
				}
			}
			m.setFlash("added "+sel.repo.Name, false)
		}
	case "d", "x", "delete", "backspace":
		if sel == nil {
			return nil
		}
		m.confirmRemoveRepo(sel)
	case "enter":
		if sel != nil {
			m.ov = nil
			m.scr = scrBridge
			m.filter = sel.repo.Name
			m.sel = 0
			m.setFlash("showing "+sel.repo.Name+" · / then ⏎ on an empty filter shows every repository", false)
		}
	}
	o.sel = clamp(o.sel, 0, max(0, len(m.repos)-1))
	return nil
}

// tailPath shortens a path from the left, keeping its last elements.
func tailPath(p string, n int) string {
	r := []rune(p)
	if len(r) <= n {
		return p
	}
	return "…" + string(r[len(r)-n+1:])
}

// completeDir completes the last path element to a directory, like a shell:
// one match is filled in; several fill their common prefix and are listed.
func completeDir(v string) (string, string) {
	exp := config.ExpandHome(v)
	dir, part := filepath.Split(exp)
	if dir == "" {
		dir = "."
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return v, ""
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, part) || (strings.HasPrefix(n, ".") && !strings.HasPrefix(part, ".")) {
			continue
		}
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.IsDir() {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return v, "no folder matches"
	}
	prefix := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(n, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	base := v[:len(v)-len(part)]
	if len(names) == 1 {
		return base + names[0] + "/", ""
	}
	sort.Strings(names)
	list := names
	if len(list) > 12 {
		list = append(list[:12:12], fmt.Sprintf("+%d more", len(names)-12))
	}
	return base + prefix, strings.Join(list, "  ")
}

// noRepo stands in when a PR or run's repository was just removed.
var noRepo = &repoState{sh: &shared{haveJobs: map[int64]bool{}}}

// prRepo is the repository a PR belongs to (never nil).
func (m *Model) prRepo(p *gh.PR) *repoState {
	if p != nil {
		if r := m.repoByRoot(p.Root); r != nil {
			return r
		}
	}
	return noRepo
}

// runRepo is the repository a workflow run belongs to (never nil).
func (m *Model) runRepo(run *gh.Run) *repoState {
	if run != nil {
		if r := m.repoByRoot(run.Root); r != nil {
			return r
		}
	}
	return noRepo
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
