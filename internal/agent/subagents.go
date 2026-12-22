package agent

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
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
	cwdCache = map[string]string{}      // session transcript → its cwd
)

// sessionCwd reads the folder a session ran in from the start of its
// transcript (the "cwd" of its first lines). "" if unknown.
func sessionCwd(transcript string) string {
	if c, ok := cwdCache[transcript]; ok {
		return c
	}
	f, err := os.Open(transcript)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 256<<10)
	n, _ := io.ReadFull(f, buf)
	c := ""
	if m := cwdRe.FindSubmatch(buf[:n]); m != nil {
		var s string
		if json.Unmarshal(append(append([]byte{'"'}, m[1]...), '"'), &s) == nil {
			c = filepath.Clean(s)
			if r, err := filepath.EvalSymlinks(c); err == nil {
				c = r
			}
		}
	}
	if c != "" {
		cwdCache[transcript] = c
	}
	return c
}

var cwdRe = regexp.MustCompile(`"cwd":"((?:[^"\\]|\\.)*)"`)

// SubagentWorktrees maps each worktree Claude Code made for a subagent to the
// session that spawned it: the session's folder (an absolute path) when its
// transcript says, else its escaped cwd (compare that with ClaudeProjectKey
// of a worktree's path; the escaping is lossy: "a-b" and "a/b" look the
// same). A record read once is kept until its file changes, so this is cheap
// to call on every git poll.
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
			// f = projects/<key>/<session>/subagents/x.meta.json, next to
			// the session's transcript projects/<key>/<session>.jsonl
			sess := filepath.Dir(filepath.Dir(f))
			if cwd := sessionCwd(sess + ".jsonl"); cwd != "" {
				out[e.path] = cwd
			} else {
				out[e.path] = filepath.Base(filepath.Dir(sess))
			}
		}
	}
	for f := range subCache {
		if !seen[f] {
			delete(subCache, f)
		}
	}
	return out
}
