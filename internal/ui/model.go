// Package ui is the deckhand TUI (Bubble Tea).
package ui

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"deckhand/internal/agent"
	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/gh"
	"deckhand/internal/git"
	"deckhand/internal/server"
	"deckhand/internal/term"
	"deckhand/internal/theme"
)

type screen int

const (
	scrBridge screen = iota
	scrAgents
	scrPRs
	scrCI
	scrSettings
)

// shared is state the background pollers read.
type shared struct {
	mu       sync.Mutex
	roots    []string
	branches []string
	base     string
	haveJobs map[int64]bool
	selRun   int64
	watch    bool
	gitKick  chan struct{}
	ghKick   chan struct{}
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

// tickerItem is one entry of the events ticker / GitHub feed.
type tickerItem struct {
	TS   time.Time
	Text string
	Bad  bool
}

// Model is the whole TUI.
type Model struct {
	cfg     config.Config
	th      theme.Theme
	r       *R
	repo    git.Repo
	slug    string
	ghc     *gh.Client
	ghErr   string
	srv     *server.Server
	watcher *agent.Watcher
	bus     chan tea.Msg
	sh      *shared
	stop    chan struct{}

	git       GitSnap
	gh        gh.Snapshot
	ghSynced  bool
	sessions  map[string]*Session
	approvals map[string]*Approval
	st        persisted
	elog      *eventLog
	ticker    []tickerItem
	panes     map[string]term.Pane
	jobs      map[int64][]gh.Job
	failures  map[int64]*gh.Failure // by job id
	logBusy   map[int64]bool
	lastRun   map[int64]string // run id → last seen conclusion (for notifications)
	notified  map[string]bool

	w, h       int
	scr        screen
	prevScr    screen
	sel        int // Bridge lane
	agSel      int
	prSel      int
	ciSel      int
	sortBy     string // activity | name | state
	filter     string
	zoom       bool
	prShowAll  bool
	pendingSel string

	msgIn    textinput.Model
	msgFocus bool

	ov  *overlay
	nw  *newWT
	set *settingsForm

	zones []zone // clickable regions of the last frame (mouse.go)

	flash    string
	flashBad bool
	flashAt  time.Time
	started  time.Time
	exec     *tea.ExecCommand
}

// Options configure the TUI.
type Options struct {
	Repo   git.Repo
	Config config.Config
	Server *server.Server
}

// New builds the model. Background work starts in Init.
func New(o Options) *Model {
	m := &Model{
		cfg: o.Config, repo: o.Repo, srv: o.Server,
		bus:       make(chan tea.Msg, 512),
		stop:      make(chan struct{}),
		sessions:  map[string]*Session{},
		approvals: map[string]*Approval{},
		st:        loadPersisted(),
		elog:      openEventLog(),
		panes:     map[string]term.Pane{},
		jobs:      map[int64][]gh.Job{},
		failures:  map[int64]*gh.Failure{},
		logBusy:   map[int64]bool{},
		lastRun:   map[int64]string{},
		notified:  map[string]bool{},
		sortBy:    "activity",
		started:   time.Now(),
		sh:        &shared{haveJobs: map[int64]bool{}, gitKick: make(chan struct{}, 1), ghKick: make(chan struct{}, 1)},
	}
	m.setTheme(m.cfg.Theme)
	m.slug = o.Repo.Name
	m.msgIn = textinput.New()
	m.msgIn.Placeholder = "message agent… (i)"
	m.msgIn.Prompt = ""
	m.msgIn.CharLimit = 4000
	base := m.cfg.Base
	if base == "" {
		base = o.Repo.DefaultBase()
	}
	m.sh.base = base
	m.git.Base = base
	m.git.BaseRef = o.Repo.BaseRef(base)
	return m
}

func (m *Model) setTheme(name string) {
	m.th = theme.Get(name)
	m.cfg.Theme = m.th.Name
	m.r = newR(m.th)
	m.msgIn.PlaceholderStyle = m.r.style(theme.Dim, theme.BG, false, false)
	m.msgIn.TextStyle = m.r.style(theme.FG, theme.BG, false, false)
	m.msgIn.Cursor.Style = m.r.style(theme.BG, theme.FG, false, false)
	m.msgIn.Cursor.TextStyle = m.r.style(theme.FG, theme.BG, false, false)
}

// --- messages --------------------------------------------------------------

type (
	evMsg struct {
		ev event.Event
		p  *server.Pending
	}
	gitMsg      GitSnap
	ghMsg       gh.Snapshot
	ghClientMsg struct {
		c   *gh.Client
		err string
	}
	transcriptMsg agent.Update
	panesMsg      map[string]term.Pane
	tickMsg       time.Time
	flashMsg      struct {
		text string
		bad  bool
	}
	goneMsg   string // approval id whose sender hung up
	jobLogMsg struct {
		job gh.Job
		log string
		err error
	}
	doneMsg struct {
		text    string
		err     error
		refresh bool
		after   func(m *Model) tea.Cmd
	}
	sizeMsg struct {
		path string
		size int64
		n    int
	}
)

// Init starts the socket server and pollers.
func (m *Model) Init() tea.Cmd {
	if m.srv != nil {
		go m.srv.Serve(func(ev event.Event, p *server.Pending) { m.bus <- evMsg{ev, p} })
	}
	m.watcher = agent.NewWatcher(m.roots, func(u agent.Update) { m.bus <- transcriptMsg(u) })
	go m.watcher.Run(m.stop)
	go m.gitLoop()
	go m.ghLoop()
	if term.Available() {
		go m.paneLoop()
	}
	return tea.Batch(m.listen(), tick(), textinput.Blink)
}

func (m *Model) roots() []string {
	m.sh.mu.Lock()
	defer m.sh.mu.Unlock()
	return append([]string(nil), m.sh.roots...)
}

func (m *Model) listen() tea.Cmd {
	return func() tea.Msg { return <-m.bus }
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Shutdown releases held calls and stops background work.
func (m *Model) Shutdown() {
	for _, a := range m.approvals {
		a.P.Reply(event.Decision{Decision: "pass"})
	}
	select {
	case <-m.stop:
	default:
		close(m.stop)
	}
	m.st.save()
}

// --- background loops --------------------------------------------------------

func (m *Model) gitLoop() {
	var lastFetch time.Time
	if st, err := os.Stat(filepath.Join(m.repo.Root, ".git", "FETCH_HEAD")); err == nil {
		lastFetch = st.ModTime()
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	fetchErr := ""
	for {
		if time.Since(lastFetch) > 90*time.Second {
			if err := m.repo.Fetch(); err != nil {
				fetchErr = err.Error()
			} else {
				fetchErr = ""
			}
			lastFetch = time.Now()
		}
		snap := gitSnapshot(m.repo, m.sh.base)
		snap.Fetched, snap.FetchError = lastFetch, fetchErr
		m.bus <- gitMsg(snap)
		select {
		case <-m.stop:
			return
		case <-t.C:
		case <-m.sh.gitKick:
		}
	}
}

func gitSnapshot(repo git.Repo, base string) GitSnap {
	s := GitSnap{At: time.Now(), Base: base, BaseRef: repo.BaseRef(base)}
	s.BaseShort = git.ShortHash(repo.Root, s.BaseRef)
	list, err := repo.Worktrees()
	if err != nil {
		return s
	}
	wts := make([]WT, 0, len(list))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, w := range list {
		if w.Bare || w.Prunable {
			continue
		}
		wg.Add(1)
		go func(w git.Worktree) {
			defer wg.Done()
			wt := WT{Worktree: w, IsMain: filepath.Clean(w.Path) == filepath.Clean(repo.Root) || w.Branch == base}
			st, err := git.GetStatus(w.Path)
			if err != nil {
				wt.Err = err.Error()
			}
			wt.Status = st
			wt.HeadShort = git.ShortHash(w.Path, "HEAD")
			if !wt.IsMain {
				wt.Ahead, wt.Behind = git.AheadBehind(w.Path, s.BaseRef, "HEAD")
				changed := git.ChangedSince(w.Path, s.BaseRef, "HEAD")
				for _, f := range st.Files {
					changed = append(changed, f.Path)
				}
				wt.Changed = uniq(changed)
				if wt.Behind > 0 {
					wt.BaseChanged = git.ChangedSince(w.Path, "HEAD", s.BaseRef)
					mb := git.MergeBase(w.Path, s.BaseRef, "HEAD")
					if mb != "" {
						wt.BaseMoved = git.Log(w.Path, mb+".."+s.BaseRef, 12)
					}
					if wt.Ahead > 0 {
						wt.Conflict, _ = git.PredictConflict(w.Path, s.BaseRef, "HEAD")
					}
				}
				if w.Branch != "" {
					wt.LastPush = git.RefTime(repo.Root, "refs/remotes/"+repo.Remote+"/"+w.Branch)
				}
			}
			mu.Lock()
			wts = append(wts, wt)
			mu.Unlock()
		}(w)
	}
	wg.Wait()
	sort.Slice(wts, func(i, j int) bool { return wts[i].Path < wts[j].Path })
	s.WTs = wts
	y, mo, d := time.Now().Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
	for _, c := range git.Log(repo.Root, s.BaseRef, 30) {
		if c.When.After(midnight) {
			s.BaseToday = append(s.BaseToday, c)
		}
	}
	s.Commits = repo.CommitsToday()
	s.Branches = repo.Branches()
	return s
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func (m *Model) ghLoop() {
	var c *gh.Client
	var prev *gh.Snapshot
	branchPR := map[string]int{}
	for {
		if c == nil {
			cl, err := gh.New(m.repo.RemoteURL())
			if err != nil {
				m.bus <- ghClientMsg{err: err.Error()}
			} else {
				c = cl
				m.bus <- ghClientMsg{c: cl}
			}
		}
		if c != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			snap := c.Poll(ctx, prev, branchPR, m.jobsWanted)
			cancel()
			prev = &snap
			m.bus <- ghMsg(snap)
		}
		interval := m.cfg.PollInterval()
		m.sh.mu.Lock()
		if m.sh.watch {
			interval = 5 * time.Second
		}
		m.sh.mu.Unlock()
		if c == nil {
			interval = time.Minute
		}
		select {
		case <-m.stop:
			return
		case <-time.After(interval):
		case <-m.sh.ghKick:
		}
	}
}

// jobsWanted picks the runs whose jobs the CI screen and lanes need.
func (m *Model) jobsWanted(runs []gh.Run) []int64 {
	m.sh.mu.Lock()
	defer m.sh.mu.Unlock()
	tracked := map[string]bool{m.sh.base: true}
	for _, b := range m.sh.branches {
		tracked[b] = true
	}
	latest := map[string]bool{}
	var ids []int64
	for _, r := range runs {
		key := r.Branch + "\x00" + r.File
		if !tracked[r.Branch] || latest[key] {
			continue
		}
		latest[key] = true
		if r.Status == "completed" && m.sh.haveJobs[r.ID] && r.ID != m.sh.selRun {
			continue
		}
		ids = append(ids, r.ID)
		if len(ids) >= 14 {
			break
		}
	}
	return ids
}

func (m *Model) paneLoop() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		m.bus <- panesMsg(term.Panes())
		select {
		case <-m.stop:
			return
		case <-t.C:
		}
	}
}

// --- update ------------------------------------------------------------------

func (m *Model) setFlash(text string, bad bool) {
	m.flash, m.flashBad, m.flashAt = text, bad, time.Now()
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		// Bubble Tea delivers runes read together (key repeat, fast typing,
		// a remote terminal batching input) as one KeyMsg whose String() is
		// "jjj", which matches no binding. Handle each rune as its own key;
		// pastes stay whole so text fields get them in one piece.
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
			var keyCmds []tea.Cmd
			for _, r := range msg.Runes {
				keyCmds = append(keyCmds, m.onKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: msg.Alt}))
			}
			return m, tea.Batch(keyCmds...)
		}
		return m, m.onKey(msg)
	case tea.MouseMsg:
		return m, m.onMouse(msg)
	case tickMsg:
		if m.flash != "" && time.Since(m.flashAt) > 6*time.Second {
			m.flash = ""
		}
		return m, tick()
	case evMsg:
		cmds = append(cmds, m.ingest(msg.ev, msg.p))
	case gitMsg:
		cmds = append(cmds, m.onGit(GitSnap(msg)))
	case ghClientMsg:
		if msg.c != nil {
			m.ghc, m.ghErr = msg.c, ""
			m.slug = msg.c.Slug()
		} else {
			m.ghErr = msg.err
		}
	case ghMsg:
		cmds = append(cmds, m.onGH(gh.Snapshot(msg)))
	case transcriptMsg:
		m.onTranscript(agent.Update(msg))
	case panesMsg:
		cmds = append(cmds, m.onPanes(map[string]term.Pane(msg)))
	case goneMsg:
		if a, ok := m.approvals[string(msg)]; ok {
			delete(m.approvals, a.ID)
			if s := m.sessions[a.Session]; s != nil {
				s.addLog(event.Event{TS: time.Now(), Kind: event.Hook, Detail: "held call withdrawn (agent interrupted)"})
				// An interrupted turn leaves the agent waiting for input.
				s.Now = ""
				if s.State == stRunning || s.State == stWait {
					s.State = stIdle
				}
				m.refreshSessionState(s)
			}
		}
	case jobLogMsg:
		delete(m.logBusy, msg.job.ID)
		if msg.err == nil {
			f := gh.ExtractFailure(msg.job, msg.log)
			m.failures[msg.job.ID] = &f
		} else {
			m.failures[msg.job.ID] = &gh.Failure{Job: msg.job.Name, Lines: []string{"log unavailable: " + msg.err.Error()}}
		}
		if m.ov != nil && m.ov.waitJob == msg.job.ID {
			m.openJobLog(msg.job.ID)
		}
	case flashMsg:
		m.setFlash(msg.text, msg.bad)
	case doneMsg:
		if msg.err != nil {
			m.setFlash(msg.err.Error(), true)
		} else if msg.text != "" {
			m.setFlash(msg.text, false)
		}
		if msg.refresh {
			m.sh.kickGit()
			m.sh.kickGH()
		}
		if msg.after != nil {
			cmds = append(cmds, msg.after(m))
		}
	case sizeMsg:
		if m.set != nil {
			m.set.rootInfo = msg
		}
	default:
		// textinput blink etc.
		var cmd tea.Cmd
		if m.msgFocus {
			m.msgIn, cmd = m.msgIn.Update(msg)
			cmds = append(cmds, cmd)
		}
		if m.nw != nil {
			cmds = append(cmds, m.nw.updateOther(msg))
		}
		if m.ov != nil && m.ov.input != nil {
			var c tea.Cmd
			*m.ov.input, c = m.ov.input.Update(msg)
			cmds = append(cmds, c)
		}
		if m.set != nil {
			cmds = append(cmds, m.set.updateOther(msg))
		}
		return m, tea.Batch(cmds...)
	}
	cmds = append(cmds, m.listenIfBus(msg))
	return m, tea.Batch(cmds...)
}

// listenIfBus re-arms the bus reader after a bus message.
func (m *Model) listenIfBus(msg tea.Msg) tea.Cmd {
	switch msg.(type) {
	case evMsg, gitMsg, ghMsg, ghClientMsg, transcriptMsg, panesMsg, goneMsg:
		return m.listen()
	}
	return nil
}

// send posts a message from a goroutine.
func (m *Model) send(msg tea.Msg) { m.bus <- msg }

// --- snapshot handlers ------------------------------------------------------

func (m *Model) onGit(s GitSnap) tea.Cmd {
	prev := map[string]*git.Conflict{}
	for _, w := range m.git.WTs {
		prev[w.Path] = w.Conflict
	}
	m.git = s
	var roots, branches []string
	for _, w := range s.WTs {
		roots = append(roots, filepath.Clean(w.Path))
		if w.Branch != "" {
			branches = append(branches, w.Branch)
		}
		if w.Conflict != nil && prev[w.Path] == nil && m.ghSynced && m.cfg.GitHub.NotifyConflict {
			m.notifyOnce("conflict:"+w.Branch+":"+s.BaseShort, "new conflict", w.Branch+" now conflicts with "+s.Base)
			m.pushTicker(tickerItem{TS: time.Now(), Text: w.Branch + " conflicts with " + s.Base, Bad: true})
		}
	}
	m.sh.mu.Lock()
	m.sh.roots, m.sh.branches = roots, branches
	m.sh.mu.Unlock()
	if m.pendingSel != "" {
		m.selectPath(m.pendingSel)
	}
	m.sel = clamp(m.sel, 0, max(0, len(m.lanes())-1))
	return m.afterSync()
}

func (m *Model) pushTicker(it tickerItem) {
	m.ticker = append(m.ticker, it)
	if len(m.ticker) > 200 {
		m.ticker = m.ticker[len(m.ticker)-100:]
	}
}

func (m *Model) onTranscript(u agent.Update) {
	key := u.Provider + ":" + u.Session
	s := m.sessions[key]
	if s == nil {
		w := m.wtByPath(u.Cwd)
		if w == nil {
			return
		}
		s = m.newSession(key, u.Session, u.Provider, w.Path, u.Started)
		s.State = stIdle
		if time.Since(u.LastSeen) > 30*time.Minute {
			s.State = stExited
			s.Ended = u.LastSeen
		}
	}
	if u.Path != "" {
		s.Transcript = u.Path
	}
	if u.Usage.Model != "" {
		s.Model = u.Usage.Model
	}
	us := u.Usage
	if us.Absolute {
		s.In, s.Out, s.CacheRead, s.Fresh = us.In, us.Out, us.CacheRead, us.Fresh
	} else {
		s.In += us.In
		s.Out += us.Out
		s.CacheRead += us.CacheRead
		s.CacheWrite += us.CacheWrite
		s.Fresh += us.Fresh
	}
	if us.CtxTokens > 0 {
		s.CtxTokens = us.CtxTokens
	}
	if us.CtxWindow > 0 {
		s.CtxWindow = us.CtxWindow
	}
	s.applyPrice(m.cfg)
	for _, ev := range u.Events {
		if ev.Worktree == "" {
			if w := m.wtByPath(s.Worktree); w != nil {
				ev.Worktree = w.Branch
			}
		}
		m.applyEvent(s, ev, false)
	}
	if !u.LastSeen.IsZero() && u.LastSeen.After(s.LastEvent) {
		s.LastEvent = u.LastSeen
	}
	if u.Started.Before(s.Started) && !u.Started.IsZero() {
		s.Started = u.Started
	}
}

func (m *Model) newSession(key, id, provider, wt string, started time.Time) *Session {
	if started.IsZero() {
		started = time.Now()
	}
	s := &Session{Key: key, ID: id, Provider: provider, Worktree: wt, Started: started, LastEvent: started, State: stIdle, Files: map[string]bool{}, NowSince: started}
	if !strings.HasPrefix(key, launchKey) {
		// The agent has reported in: drop the placeholder shown since launch.
		if ph := m.sessions[launchKey+wt]; ph != nil {
			s.Pid = ph.Pid
			delete(m.sessions, launchKey+wt)
		}
	}
	m.sessions[key] = s
	return s
}

// launchKey prefixes placeholder sessions for agents deckhand started that
// have not reported through a hook or transcript yet.
const launchKey = "launch:"

func (m *Model) onPanes(p map[string]term.Pane) tea.Cmd {
	m.panes = p
	var cmds []tea.Cmd
	for path, l := range m.st.Launches {
		if l.Pane == "" || l.Queued {
			continue
		}
		s := m.sessionFor(path)
		pane, ok := p[l.Pane]
		switch {
		case !ok:
			if s != nil && s.live() && s.Provider == l.Provider {
				s.State, s.Ended, s.Reason = stExited, time.Now(), "terminal closed"
			}
			l.Pane = ""
			m.st.save()
		case pane.Dead:
			if s != nil && s.live() {
				s.Ended = time.Now()
				s.ExitCode = pane.ExitStatus
				if pane.ExitStatus != 0 {
					s.State, s.Reason = stError, "exited "+itoa(pane.ExitStatus)
				} else {
					s.State, s.Reason = stExited, "done"
				}
			}
		default:
			if s == nil || !s.live() {
				ph := m.newSession(launchKey+path, "", l.Provider, path, l.Created)
				ph.Pid = pane.Pid
				if l.Task != "" {
					ph.State, ph.Now = stRunning, "starting · task sent"
				} else {
					ph.Now = "started · waiting for you"
				}
			} else if s.Pid == 0 {
				s.Pid = pane.Pid
			}
		}
	}
	cmds = append(cmds, m.startQueued())
	return tea.Batch(cmds...)
}

func itoa(n int) string { return strconv.Itoa(n) }

func shortHash(m *Model, ref string) string { return git.ShortHash(m.repo.Root, ref) }

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
