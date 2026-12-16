package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Claude Code gives a subagent started with isolation "worktree" its own
// worktree under the MAIN checkout's .claude/worktrees, whichever worktree the
// spawning session ran in. So the folder says nothing about who made it. The
// subagent's record does:
//
//	~/.claude/projects/<session cwd, escaped>/<session id>/subagents/agent-<id>.meta.json
//
// holds the child's worktreePath, and the folder it sits under is the
// spawning session's cwd, escaped the way ClaudeProjectDir escapes it.

type subMeta struct {
	WorktreePath        string `json:"worktreePath"`
	SpawnedWithWorktree bool   `json:"spawnedWithWorktree"`
}

type subCacheEnt struct {
	mod  time.Time
	path string // worktreePath, "" = not a worktree subagent
}

var (
	subMu    sync.Mutex
	subCache = map[string]subCacheEnt{} // meta.json path → what it says
)

// SubagentWorktrees maps each worktree Claude Code made for a subagent to the
// escaped cwd of the session that spawned it: compare it with
// ClaudeProjectKey of a worktree's path. A record read once is kept until its
// file changes, so this is cheap to call on every git poll.
func SubagentWorktrees() map[string]string {
	h, _ := os.UserHomeDir()
	files, _ := filepath.Glob(filepath.Join(h, ".claude", "projects", "*", "*", "subagents", "*.meta.json"))
	out := map[string]string{}
	subMu.Lock()
	defer subMu.Unlock()
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f] = true
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		e, ok := subCache[f]
		if !ok || !e.mod.Equal(st.ModTime()) {
			e = subCacheEnt{mod: st.ModTime()}
			if b, err := os.ReadFile(f); err == nil {
				var m subMeta
				if json.Unmarshal(b, &m) == nil && m.SpawnedWithWorktree && m.WorktreePath != "" {
					e.path = filepath.Clean(m.WorktreePath)
					if r, err := filepath.EvalSymlinks(e.path); err == nil {
						e.path = r // git lists worktrees by their real path
					}
				}
			}
			subCache[f] = e
		}
		if e.path != "" {
			// f = projects/<key>/<session>/subagents/x.meta.json
			out[e.path] = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(f))))
		}
	}
	for f := range subCache {
		if !seen[f] {
			delete(subCache, f)
		}
	}
	return out
}
