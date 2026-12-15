package git

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Move is a branch switch inside one worktree, from its HEAD reflog.
type Move struct {
	When     time.Time
	From, To string
}

var reMove = regexp.MustCompile(`^checkout: moving from (\S+) to (\S+)$`)

// HeadMoves lists the branch switches in a worktree since since, oldest
// first. Each worktree has its own HEAD reflog, so switches made in one
// worktree never show up in another.
func HeadMoves(path string, since time.Time, n int) []Move {
	out, err := Run(path, "reflog", "show", "HEAD", "--date=unix", "--format=%gd%x09%gs", "-n", strconv.Itoa(n))
	if err != nil || out == "" {
		return nil
	}
	var moves []Move
	for _, l := range strings.Split(out, "\n") {
		sel, subj, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		mm := reMove.FindStringSubmatch(subj)
		if mm == nil {
			continue
		}
		t := reflogTime(sel)
		if t.Before(since) {
			break // newest first: the rest is older
		}
		moves = append(moves, Move{When: t, From: mm[1], To: mm[2]})
	}
	for i, j := 0, len(moves)-1; i < j; i, j = i+1, j-1 {
		moves[i], moves[j] = moves[j], moves[i]
	}
	return moves
}

// reflogTime reads HEAD@{1734170000}.
func reflogTime(sel string) time.Time {
	i, j := strings.IndexByte(sel, '{'), strings.IndexByte(sel, '}')
	if i < 0 || j < i {
		return time.Time{}
	}
	n, err := strconv.ParseInt(sel[i+1:j], 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

// BranchInfo is a local branch's state.
type BranchInfo struct {
	Name     string
	Upstream string // origin/feat-x; empty = never pushed
	Gone     bool   // the upstream was deleted
	Last     time.Time
	SHA      string
}

// BranchInfos reads every local branch in one call.
func BranchInfos(root string) map[string]BranchInfo {
	out, err := Run(root, "for-each-ref", "--format=%(refname:short)%09%(upstream:short)%09%(upstream:track)%09%(committerdate:unix)%09%(objectname:short)", "refs/heads")
	if err != nil {
		return nil
	}
	m := map[string]BranchInfo{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 5 {
			continue
		}
		n, _ := strconv.ParseInt(f[3], 10, 64)
		m[f[0]] = BranchInfo{Name: f[0], Upstream: f[1], Gone: strings.Contains(f[2], "gone"), Last: time.Unix(n, 0), SHA: f[4]}
	}
	return m
}

// Created is a branch or worktree an agent's command created.
type Created struct {
	Branch   string // new branch ("" when only a worktree was added)
	Worktree string // path given to git worktree add ("" otherwise)
	Checkout bool   // the command also switched to the branch
}

var (
	reCreateSwitch = regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?(?:checkout|switch)\s+(?:--\S+\s+)*(?:-b|-B|-c|-C|--create|--force-create)\s+(\S+)`)
	reBranchNew    = regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?branch\s+([^-\s]\S*)`)
	reWorktreeAdd  = regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?worktree\s+add\s+([^;&|]+)`)
)

// ParseCreates finds the branches and worktrees a shell command creates:
// git checkout -b / switch -c / branch <name> / worktree add [-b name] <path>.
func ParseCreates(cmd string) []Created {
	var out []Created
	for _, mm := range reCreateSwitch.FindAllStringSubmatch(cmd, -1) {
		out = append(out, Created{Branch: clean(mm[1]), Checkout: true})
	}
	for _, mm := range reBranchNew.FindAllStringSubmatch(cmd, -1) {
		out = append(out, Created{Branch: clean(mm[1])})
	}
	for _, mm := range reWorktreeAdd.FindAllStringSubmatch(cmd, -1) {
		c := Created{}
		f := strings.Fields(mm[1])
		var pos []string
		for i := 0; i < len(f); i++ {
			switch f[i] {
			case "-b", "-B":
				if i+1 < len(f) {
					c.Branch = clean(f[i+1])
					i++
				}
			default:
				if !strings.HasPrefix(f[i], "-") {
					pos = append(pos, clean(f[i]))
				}
			}
		}
		if len(pos) > 0 {
			c.Worktree = pos[0]
		}
		if c.Branch != "" || c.Worktree != "" {
			out = append(out, c)
		}
	}
	return out
}

func clean(s string) string { return strings.Trim(s, `'"`) }
