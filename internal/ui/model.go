// Package ui is the Treehouse TUI (Bubble Tea).
package ui

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/agent"
	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/server"
	"github.com/jmartinez5120/treehouse/internal/term"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

type screen int

const (
	scrBridge screen = iota
	scrAgents
	scrPRs
	scrCI
	scrSettings
)

// tickerItem is one entry of the events ticker / GitHub feed.
type tickerItem struct {
	TS   time.Time
	Text string
	Bad  bool
}

// Model is the whole TUI.
type Model struct {
	cfg     config.Config // global settings; each repoState has its own merged copy
	th      theme.Theme
	r       *R
	srv     *server.Server
	watcher *agent.Watcher
	bus     chan tea.Msg
	stop    chan struct{}
	running bool // Init has run: new repos start their pollers at once

	repos    []*repoState // every watched repository, by name
	lookedUp map[string]time.Time
	removed  map[string]bool // repos taken off the Bridge in this run
	clis     []cliTool       // AI CLIs on PATH (menu.go), looked up once
	selectOn bool            // select mode: the mouse goes to the terminal, for copying
	orphans  []event.Event   // agent events from repos still being looked up
	rootsMu  sync.Mutex
	allRoots []string     // worktree paths, for the transcript watcher
	watchCI  atomic.Bool  // CI "w watch": poll GitHub every 5s
	pollNS   atomic.Int64 // GitHub poll interval, for poller goroutines

	sessions map[string]*Session
	st       persisted
	elog     *eventLog
	ticker   []tickerItem
	panes    map[string]term.Pane
	jobs     map[int64][]gh.Job
	failures map[int64]*gh.Failure // by job id
	logBusy  map[int64]bool
	lastRun  map[int64]string // run id → last seen conclusion (for notifications)
	notified map[string]bool

	w, h       int
	scr        screen
	prevScr    screen
	sel        int // Bridge lane
	agSel      int
	prSel      int
	ciSel      int
	sortBy     string // activity | name | state | repo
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

	version  string              // this build's version ("dev" or "" = not a release)
	upd      *updState           // a newer release, once one is found (update.go)
	termTurn map[string]termTurn // F presses per worktree: which of its agents' terminals is next (focus.go)

	flash    string
	flashBad bool
	flashAt  time.Time
	started  time.Time
	exec     *tea.ExecCommand
}

// Options configure the TUI.
type Options struct {
	// Repo is the repository Treehouse was started in, if any; it is
	// onboarded. Config.Repos lists the others.
	Repo   *git.Repo
	Config config.Config
	Server *server.Server
	// Version is this build's version; a release version turns on the
	// update check.
	Version string
}

// New builds the model. Background work starts in Init.
func New(o Options) *Model {
	m := &Model{
		cfg: o.Config, srv: o.Server, version: o.Version,
		lookedUp: map[string]time.Time{},
		removed:  map[string]bool{},
		bus:      make(chan tea.Msg, 512),
		stop:     make(chan struct{}),
		sessions: map[string]*Session{},
		st:       loadPersisted(),
		elog:     openEventLog(),
		panes:    map[string]term.Pane{},
		jobs:     map[int64][]gh.Job{},
		failures: map[int64]*gh.Failure{},
		logBusy:  map[int64]bool{},
		lastRun:  map[int64]string{},
		notified: map[string]bool{},
		sortBy:   "activity",
		started:  time.Now(),
	}
	m.setTheme(m.cfg.Theme)
	m.pollNS.Store(int64(m.cfg.PollInterval()))
	m.msgIn = textinput.New()
	m.msgIn.Placeholder = "message agent… (i)"
	m.msgIn.Prompt = ""
	m.msgIn.CharLimit = 4000
	// Saved order first: a repository keeps its color from run to run.
	for _, root := range m.cfg.RepoRoots() {
		if o.Repo != nil && filepath.Clean(o.Repo.Root) == root {
			m.addRepo(*o.Repo, true)
			continue
		}
		if repo, err := git.Discover(root); err == nil {
			m.addRepo(repo, true)
		}
	}
	if o.Repo != nil {
		m.addRepo(*o.Repo, true)
	}
	m.shareMade()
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
	transcriptMsg agent.Update
	panesMsg      map[string]term.Pane
	tickMsg       time.Time
	flashMsg      struct {
		text string
		bad  bool
	}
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
	m.running = true
	for _, r := range m.repos {
		m.startRepo(r)
	}
	if term.Available() {
		go m.paneLoop()
	}
	return tea.Batch(m.listen(), tick(), textinput.Blink, updateTick(3*time.Second))
}

func (m *Model) roots() []string {
	m.rootsMu.Lock()
	defer m.rootsMu.Unlock()
	return append([]string(nil), m.allRoots...)
}

func (m *Model) listen() tea.Cmd {
	return func() tea.Msg { return <-m.bus }
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Shutdown stops background work.
func (m *Model) Shutdown() {
	select {
	case <-m.stop:
	default:
		close(m.stop)
	}
	m.st.save()
}

func gitSnapshot(repo git.Repo, base string, made map[string][]MadeRec) GitSnap {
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
			wt.Moves = git.HeadMoves(w.Path, time.Now().Add(-trailDays*24*time.Hour), 300)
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
	attachBranches(repo, &s, made)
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
		m.pollJobs()
		return m, tick()
	case evMsg:
		cmds = append(cmds, m.ingest(msg.ev, msg.p))
	case gitMsg:
		if r := m.repoByRoot(msg.root); r != nil {
			cmds = append(cmds, m.onGit(r, msg.snap))
		}
	case ghClientMsg:
		if r := m.repoByRoot(msg.root); r != nil {
			if msg.c != nil {
				r.ghc, r.ghErr = msg.c, ""
				r.slug = msg.c.Slug()
			} else {
				r.ghErr = msg.err
			}
		}
	case ghMsg:
		if r := m.repoByRoot(msg.root); r != nil {
			cmds = append(cmds, m.onGH(r, msg.snap))
		}
	case repoFoundMsg:
		if msg.err == nil && m.repoByRoot(msg.repo.Root) == nil {
			m.addRepo(msg.repo, m.cfg.HasRepo(msg.repo.Root))
		}
	case transcriptMsg:
		m.onTranscript(agent.Update(msg))
	case panesMsg:
		cmds = append(cmds, m.onPanes(map[string]term.Pane(msg)))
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
	case updCheckMsg, updFoundMsg, updDoneMsg:
		cmds = append(cmds, m.onUpdateMsg(msg))
	case flashMsg:
		m.setFlash(msg.text, msg.bad)
	case noTermMsg:
		m.onNoTerm(msg)
	case doneMsg:
		if msg.err != nil {
			m.setFlash(msg.err.Error(), true)
		} else if msg.text != "" {
			m.setFlash(msg.text, false)
		}
		if msg.refresh {
			m.kickAll()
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
	case evMsg, gitMsg, ghMsg, ghClientMsg, transcriptMsg, panesMsg:
		return m.listen()
	}
	return nil
}

// send posts a message from a goroutine.
func (m *Model) send(msg tea.Msg) { m.bus <- msg }

// --- snapshot handlers ------------------------------------------------------

func (m *Model) onGit(r *repoState, s GitSnap) tea.Cmd {
	prev := map[string]*git.Conflict{}
	for _, w := range r.git.WTs {
		prev[w.Path] = w.Conflict
	}
	for i := range s.WTs {
		s.WTs[i].R = r
	}
	if !r.git.At.IsZero() {
		m.noticeSwitches(r.git.WTs, s.WTs)
	}
	r.git = s
	m.assignThemes(r)
	var branches []string
	for _, w := range s.WTs {
		if w.Branch != "" {
			branches = append(branches, w.Branch)
		}
		if w.Conflict != nil && prev[w.Path] == nil && r.ghSynced && m.cfg.GitHub.NotifyConflict {
			m.notifyOnce("conflict:"+r.root()+":"+w.Branch+":"+s.BaseShort, "new conflict", r.label()+" "+w.Branch+" now conflicts with "+s.Base)
			m.pushTicker(tickerItem{TS: time.Now(), Text: r.label() + " " + w.Branch + " conflicts with " + s.Base, Bad: true})
		}
	}
	r.sh.mu.Lock()
	r.sh.branches = branches
	r.sh.mu.Unlock()
	m.updateRoots()
	replay := m.replayOrphans()
	if m.pendingSel != "" {
		m.selectPath(m.pendingSel)
	}
	m.sel = clamp(m.sel, 0, max(0, len(m.lanes())-1))
	return tea.Batch(replay, m.afterSync(r))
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

// launchKey prefixes placeholder sessions for agents Treehouse started that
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

func shortHash(r *repoState, ref string) string { return git.ShortHash(r.root(), ref) }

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
