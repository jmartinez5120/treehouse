package agent

import (
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Watcher tails transcripts and rollouts and reports updates.
type Watcher struct {
	mu        sync.Mutex
	claude    map[string]*claudeTail
	codex     map[string]*codexTail
	skipCodex map[string]bool
	start     time.Time
	roots     func() []string
	emit      func(Update)
	kick      chan struct{}
}

// NewWatcher starts nothing yet; call Run in a goroutine.
func NewWatcher(roots func() []string, emit func(Update)) *Watcher {
	return &Watcher{
		claude: map[string]*claudeTail{}, codex: map[string]*codexTail{}, skipCodex: map[string]bool{},
		start: time.Now(), roots: roots, emit: emit, kick: make(chan struct{}, 1),
	}
}

// Register follows a Claude transcript announced by a hook event.
func (w *Watcher) Register(path string) {
	if path == "" {
		return
	}
	w.mu.Lock()
	if _, ok := w.claude[path]; !ok {
		w.claude[path] = &claudeTail{path: path, seen: map[string]usageSeen{}, toolsTil: w.start}
	}
	w.mu.Unlock()
	w.Kick()
}

// Kick asks for an immediate read.
func (w *Watcher) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Run polls until stop closes.
func (w *Watcher) Run(stop <-chan struct{}) {
	w.discover()
	w.readAll()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		case <-w.kick:
		}
		n++
		if n%5 == 0 {
			w.discover()
		}
		w.readAll()
	}
}

func under(roots []string, p string) bool {
	p = filepath.Clean(p)
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

func (w *Watcher) discover() {
	roots := w.roots()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range roots {
		if p := LatestClaudeTranscript(r, 24*time.Hour); p != "" {
			if _, ok := w.claude[p]; !ok {
				w.claude[p] = &claudeTail{path: p, seen: map[string]usageSeen{}, toolsTil: w.start}
			}
		}
	}
	for _, p := range codexRollouts(24 * time.Hour) {
		if _, ok := w.codex[p]; ok || w.skipCodex[p] {
			continue
		}
		id, cwd, started, ok := peekCodexMeta(p)
		if !ok || !under(roots, cwd) {
			w.skipCodex[p] = true
			continue
		}
		w.codex[p] = &codexTail{path: p, session: id, cwd: cwd, started: started}
	}
}

func (w *Watcher) readAll() {
	w.mu.Lock()
	var cl []*claudeTail
	for _, t := range w.claude {
		cl = append(cl, t)
	}
	var cx []*codexTail
	for _, t := range w.codex {
		cx = append(cx, t)
	}
	w.mu.Unlock()
	for _, t := range cl {
		if u := t.read(); u != nil && u.Session != "" {
			w.emit(*u)
		}
	}
	for _, t := range cx {
		if u := t.read(w.start); u != nil && u.Session != "" {
			w.emit(*u)
		}
	}
}
