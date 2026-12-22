package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/git"
)

// WT is a worktree with everything the Bridge shows about it.
type WT struct {
	git.Worktree
	R           *repoState // the repository it belongs to
	IsMain      bool
	Status      git.Status
	Ahead       int // vs base
	Behind      int
	Changed     []string // since merge-base, plus working tree
	BaseChanged []string // on the base since the merge-base
	BaseMoved   []git.Commit
	Conflict    *git.Conflict
	LastPush    time.Time
	HeadShort   string
	Err         string
	Moves       []git.Move   // branch switches inside this worktree (HEAD reflog)
	Side        []SideBranch // other branches made or used here (branches.go)
	Parent      string       // the worktree this one was made from ("" = none)
	Orphan      bool         // a subagent's worktree whose spawning worktree is gone
}

// GitSnap is one poll of all worktrees.
type GitSnap struct {
	At         time.Time
	Base       string
	BaseRef    string
	BaseShort  string
	Fetched    time.Time
	WTs        []WT
	BaseToday  []git.Commit
	Commits    int
	Branches   []string
	FetchError string
}

// Session is one agent session.
type Session struct {
	Key        string
	ID         string
	Provider   string
	Model      string
	Worktree   string // path
	Pid        int
	Started    time.Time
	LastEvent  time.Time
	Ended      time.Time
	State      string // running (working) | idle | wait (waiting on you) | error | exited; idle with Jobs shows as SCRIPT
	ExitCode   int
	Reason     string // why it ended / errored
	In, Out    int64
	CacheRead  int64
	CacheWrite int64
	Fresh      int64
	CtxTokens  int64
	CtxWindow  int64
	Cost       float64
	CostKnown  bool
	Tools      int
	Files      map[string]bool
	Log        []event.Event
	Now        string
	NowSince   time.Time
	Transcript string
	Jobs       []*Job      // background jobs it started and is waiting on (jobs.go)
	tool       []time.Time // tool call times, for the sparkline
}

const (
	stRunning = "running"
	stIdle    = "idle"
	stWait    = "wait"
	stError   = "error"
	stExited  = "exited"
)

// Launch is what Treehouse started in a worktree (persisted).
type Launch struct {
	Provider    string    `json:"provider"`
	Pane        string    `json:"pane,omitempty"`
	Command     string    `json:"command"`
	Task        string    `json:"task,omitempty"`
	DraftOnPush bool      `json:"draft_on_push,omitempty"`
	Created     time.Time `json:"created"`
	Queued      bool      `json:"queued,omitempty"`
	Branch      string    `json:"branch"`
	Resume      string    `json:"resume,omitempty"` // a session id to resume instead of starting fresh
}

// persisted is ~/.th/state.json.
type persisted struct {
	Launches   map[string]*Launch `json:"launches"`
	DraftsMade map[string]bool    `json:"drafts_made"` // key: prKey(root, branch)
	// MergeSeen holds merged PRs already handled, key prKey(root, "#n"):
	// PR numbers repeat across repositories.
	MergeSeen map[string]bool  `json:"merged_prs"`
	Handed    map[int64]string `json:"handed"` // run id → when handed to an agent
	// Made: branches and worktrees agents created, by the worktree they ran in.
	Made map[string][]MadeRec `json:"made"`
	// Themes: each worktree's terminal theme, by path (termthemes.go).
	Themes map[string]string `json:"terminal_themes"`
}

// prKey names a branch or PR ("#12") within one repository.
func prKey(root, name string) string { return root + " " + name }

func statePath() string { return filepath.Join(event.Dir(), "state.json") }

func loadPersisted() persisted {
	p := persisted{}
	if b, err := os.ReadFile(statePath()); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	if p.Launches == nil {
		p.Launches = map[string]*Launch{}
	}
	if p.DraftsMade == nil {
		p.DraftsMade = map[string]bool{}
	}
	if p.Themes == nil {
		p.Themes = map[string]string{}
	}
	if p.Made == nil {
		p.Made = map[string][]MadeRec{}
	}
	if p.MergeSeen == nil {
		p.MergeSeen = map[string]bool{}
	}
	if p.Handed == nil {
		p.Handed = map[int64]string{}
	}
	return p
}

func (p persisted) save() {
	_ = os.MkdirAll(event.Dir(), 0o700)
	b, _ := json.MarshalIndent(p, "", "  ")
	tmp := statePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, statePath())
	}
}

// eventLog appends every event to ~/.th/events.ndjson.
type eventLog struct {
	mu sync.Mutex
	f  *os.File
}

func openEventLog() *eventLog {
	_ = os.MkdirAll(event.Dir(), 0o700)
	p := filepath.Join(event.Dir(), "events.ndjson")
	if st, err := os.Stat(p); err == nil && st.Size() > 20<<20 {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return &eventLog{}
	}
	return &eventLog{f: f}
}

func (l *eventLog) write(ev event.Event) {
	if l == nil || l.f == nil {
		return
	}
	ev.Input = nil
	l.mu.Lock()
	_, _ = l.f.Write(ev.Marshal())
	l.mu.Unlock()
}

// --- session helpers -------------------------------------------------------

func (s *Session) live() bool {
	return s.State != stExited && s.State != stError
}

func (s *Session) shortModel() string {
	m := strings.ToLower(s.Model)
	for _, f := range []string{"fable", "mythos", "opus", "sonnet", "haiku"} {
		if strings.Contains(m, f) {
			return f
		}
	}
	return s.Model
}

// provModel is "claude-code · opus" (just the provider when the model is unknown).
func (s *Session) provModel() string {
	if m := s.shortModel(); m != "" {
		return s.Provider + " · " + m
	}
	return s.Provider
}

func (s *Session) ctxPct() int {
	if s.CtxTokens == 0 || s.CtxWindow == 0 {
		return -1
	}
	return int(s.CtxTokens * 100 / s.CtxWindow)
}

func (s *Session) shortID() string {
	id := strings.TrimPrefix(s.ID, "rollout-")
	if id == "" && strings.HasPrefix(s.Key, launchKey) {
		return ""
	}
	if len(id) > 7 {
		return id[:7]
	}
	return id
}

// activity buckets the last n minutes of tool calls.
func (s *Session) activity(n int, now time.Time) []int {
	out := make([]int, n)
	for _, t := range s.tool {
		age := int(now.Sub(t).Minutes())
		if age >= 0 && age < n {
			out[n-1-age]++
		}
	}
	return out
}

func (s *Session) addLog(ev event.Event) {
	s.Log = append(s.Log, ev)
	if len(s.Log) > 600 {
		s.Log = s.Log[len(s.Log)-500:]
	}
	if ev.TS.After(s.LastEvent) {
		s.LastEvent = ev.TS
	}
	switch ev.Kind {
	case event.Read, event.Edit, event.Write, event.Bash:
		s.Tools++
		s.tool = append(s.tool, ev.TS)
		if len(s.tool) > 2000 {
			s.tool = s.tool[len(s.tool)-1000:]
		}
	}
	if ev.Kind == event.Edit || ev.Kind == event.Write {
		f := ev.File
		if f == "" {
			f = ev.Detail
		}
		s.Files[f] = true
	}
}

func (s *Session) applyPrice(cfg config.Config) {
	window := int64(0)
	if p, ok := cfg.PriceFor(s.Model); ok {
		s.Cost = (float64(s.Fresh)*p.Input + float64(s.CacheRead)*p.CacheRead + float64(s.CacheWrite)*p.CacheWrite + float64(s.Out)*p.Output) / 1e6
		s.CostKnown = true
		window = int64(p.Context)
	}
	if s.CtxWindow == 0 && window > 0 {
		s.CtxWindow = window
	}
}

// nowText is the one-line "what is it doing" description.
func nowText(ev event.Event) string {
	switch ev.Kind {
	case event.Read:
		return "read " + ev.Detail
	case event.Edit:
		return "edit " + ev.Detail
	case event.Write:
		return "write " + ev.Detail
	case event.Bash:
		d := ev.Detail
		if i := strings.Index(d, " → "); i >= 0 {
			d = d[:i]
		}
		return "bash " + d
	case event.Think:
		return "thinking"
	}
	return ev.Detail
}

// --- lookups ---------------------------------------------------------------

func (m *Model) wtByPath(p string) *WT {
	p = filepath.Clean(p)
	var best *WT
	for _, w := range m.allWTs() {
		if p == w.Path || strings.HasPrefix(p, w.Path+"/") {
			if best == nil || len(w.Path) > len(best.Path) {
				best = w
			}
		}
	}
	return best
}

// wtByBranch finds a worktree by branch in any repository (the first match:
// prefer wtIn when the repository is known).
func (m *Model) wtByBranch(b string) *WT {
	for _, w := range m.allWTs() {
		if w.Branch == b {
			return w
		}
	}
	return nil
}

// sessionFor returns the most relevant session of a worktree (live first,
// then the most recent).
func (m *Model) sessionFor(path string) *Session {
	var best *Session
	for _, s := range m.sessions {
		if s.Worktree != path {
			continue
		}
		switch {
		case best == nil:
			best = s
		case s.live() && !best.live():
			best = s
		case s.live() == best.live() && s.LastEvent.After(best.LastEvent):
			best = s
		}
	}
	return best
}

func (m *Model) liveSessions() []*Session {
	var out []*Session
	for _, s := range m.sessions {
		if s.live() {
			out = append(out, s)
		}
	}
	return out
}

// agentSessions: one session per worktree (the relevant one), for the Agents screen.
func (m *Model) agentSessions() []*Session {
	var out []*Session
	for _, w := range m.allWTs() {
		if s := m.sessionFor(w.Path); s != nil {
			out = append(out, s)
		}
	}
	return out
}

var rePRRef = regexp.MustCompile(`\(#(\d+)\)`)

// waitingCount is how many agents are waiting on the user right now.
func (m *Model) waitingCount() int {
	n := 0
	for _, s := range m.sessions {
		if s.State == stWait {
			n++
		}
	}
	return n
}
