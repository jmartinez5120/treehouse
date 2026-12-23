// Package git wraps the git commands Treehouse needs.
package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Run executes git in dir and returns trimmed stdout.
func Run(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return strings.TrimRight(out.String(), "\n"), &Error{Args: args, Msg: msg, Code: exitCode(err)}
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// Error is a failed git command.
type Error struct {
	Args []string
	Msg  string
	Code int
}

func (e *Error) Error() string { return "git " + strings.Join(e.Args, " ") + ": " + e.Msg }

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// Repo describes the repository Treehouse manages.
type Repo struct {
	Root   string // main worktree
	Name   string // directory name, used in path templates
	Remote string // usually origin
}

// Discover finds the repository containing dir.
func Discover(dir string) (Repo, error) {
	common, err := Run(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Repo{}, fmt.Errorf("not inside a git repository (%s)", dir)
	}
	root := filepath.Dir(common)
	if filepath.Base(common) != ".git" { // bare repo
		root = common
	}
	r := Repo{Root: root, Name: filepath.Base(root), Remote: "origin"}
	if rem, _ := Run(root, "remote"); rem != "" && !strings.Contains("\n"+rem+"\n", "\norigin\n") {
		r.Remote = strings.Split(rem, "\n")[0]
	}
	if r.Name == ".git" || r.Name == "" {
		r.Name = filepath.Base(filepath.Dir(root))
	}
	return r, nil
}

// RemoteURL returns the fetch URL of the remote.
func (r Repo) RemoteURL() string {
	u, _ := Run(r.Root, "remote", "get-url", r.Remote)
	return u
}

// DefaultBase returns the remote's default branch (e.g. "main").
func (r Repo) DefaultBase() string {
	if s, err := Run(r.Root, "symbolic-ref", "--short", "refs/remotes/"+r.Remote+"/HEAD"); err == nil && s != "" {
		return strings.TrimPrefix(s, r.Remote+"/")
	}
	for _, b := range []string{"main", "master", "trunk", "develop"} {
		if _, err := Run(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+b); err == nil {
			return b
		}
	}
	return "main"
}

// BaseRef is the ref to compare against: remote branch if it exists, else local.
func (r Repo) BaseRef(base string) string {
	if _, err := Run(r.Root, "rev-parse", "--verify", "--quiet", "refs/remotes/"+r.Remote+"/"+base); err == nil {
		return r.Remote + "/" + base
	}
	return base
}

// Worktree is one entry of `git worktree list --porcelain`.
type Worktree struct {
	Path      string
	Head      string
	Branch    string // short name; empty when detached
	Bare      bool
	Detached  bool
	Locked    bool
	LockedFor string // the reason given to `git worktree lock`, if any
	Prunable  bool
}

// LockNote says who or what locked the worktree; "" when it is not locked.
// Tools that lock the worktrees they make name themselves in a JSON reason.
func (w Worktree) LockNote() string {
	if !w.Locked {
		return ""
	}
	if w.LockedFor == "" {
		return "locked"
	}
	var by struct {
		Owner string `json:"owner"`
	}
	if json.Unmarshal([]byte(w.LockedFor), &by) == nil && by.Owner != "" {
		return "locked by " + by.Owner
	}
	return "locked: " + strings.Join(strings.Fields(w.LockedFor), " ")
}

// Worktrees lists all worktrees, main first.
func (r Repo) Worktrees() ([]Worktree, error) {
	out, err := Run(r.Root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return ParseWorktrees(out), nil
}

// ParseWorktrees parses porcelain output.
func ParseWorktrees(out string) []Worktree {
	var res []Worktree
	var cur *Worktree
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			res = append(res, Worktree{Path: strings.TrimPrefix(line, "worktree ")})
			cur = &res[len(res)-1]
		case cur == nil:
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "bare":
			cur.Bare = true
		case line == "detached":
			cur.Detached = true
		case strings.HasPrefix(line, "locked"):
			cur.Locked = true
			cur.LockedFor = strings.TrimPrefix(strings.TrimPrefix(line, "locked"), " ")
			// git C-quotes a reason with special characters in it.
			if u, err := strconv.Unquote(cur.LockedFor); err == nil {
				cur.LockedFor = u
			}
		case strings.HasPrefix(line, "prunable"):
			cur.Prunable = true
		}
	}
	return res
}

// FileStatus is one changed path in the working tree.
type FileStatus struct {
	Code string // "M", "A", "D", "R", "?", "U"
	Path string
}

// Status is `git status --porcelain=v2 --branch`.
type Status struct {
	OID      string
	Head     string
	Upstream string
	Ahead    int
	Behind   int
	Files    []FileStatus
}

// Modified and untracked counts.
func (s Status) Counts() (modified, untracked, conflicted int) {
	for _, f := range s.Files {
		switch f.Code {
		case "?":
			untracked++
		case "U":
			conflicted++
		default:
			modified++
		}
	}
	return
}

// GetStatus reads the status of a worktree.
func GetStatus(dir string) (Status, error) {
	out, err := Run(dir, "status", "--porcelain=v2", "--branch", "--untracked-files=all")
	if err != nil {
		return Status{}, err
	}
	return ParseStatus(out), nil
}

// ParseStatus parses porcelain v2 output.
func ParseStatus(out string) Status {
	var s Status
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "# branch.oid "):
			s.OID = strings.TrimPrefix(line, "# branch.oid ")
		case strings.HasPrefix(line, "# branch.head "):
			s.Head = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.upstream "):
			s.Upstream = strings.TrimPrefix(line, "# branch.upstream ")
		case strings.HasPrefix(line, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
			if len(f) == 2 {
				s.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				s.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[1], "-"))
			}
		case strings.HasPrefix(line, "1 "):
			f := strings.SplitN(line, " ", 9)
			if len(f) == 9 {
				s.Files = append(s.Files, FileStatus{Code: xyCode(f[1]), Path: f[8]})
			}
		case strings.HasPrefix(line, "2 "):
			f := strings.SplitN(line, " ", 10)
			if len(f) == 10 {
				p := strings.SplitN(f[9], "\t", 2)[0]
				s.Files = append(s.Files, FileStatus{Code: "R", Path: p})
			}
		case strings.HasPrefix(line, "u "):
			f := strings.SplitN(line, " ", 11)
			if len(f) == 11 {
				s.Files = append(s.Files, FileStatus{Code: "U", Path: f[10]})
			}
		case strings.HasPrefix(line, "? "):
			s.Files = append(s.Files, FileStatus{Code: "?", Path: strings.TrimPrefix(line, "? ")})
		}
	}
	return s
}

func xyCode(xy string) string {
	for _, c := range xy {
		if c != '.' {
			return string(c)
		}
	}
	return "M"
}

// AheadBehind counts commits of head not in base, and of base not in head.
func AheadBehind(dir, base, head string) (ahead, behind int) {
	out, err := Run(dir, "rev-list", "--left-right", "--count", base+"..."+head)
	if err != nil {
		return
	}
	f := strings.Fields(out)
	if len(f) == 2 {
		behind, _ = strconv.Atoi(f[0])
		ahead, _ = strconv.Atoi(f[1])
	}
	return
}

// ChangedSince lists files changed on head since its merge-base with base.
func ChangedSince(dir, base, head string) []string {
	out, err := Run(dir, "diff", "--name-only", base+"..."+head)
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// Commit is a one-line log entry.
type Commit struct {
	Hash    string
	Subject string
	When    time.Time
	Author  string
}

// Log returns commits in range (e.g. "mb..origin/main").
func Log(dir, rng string, max int) []Commit {
	out, err := Run(dir, "log", "--format=%h%x09%ct%x09%an%x09%s", "-n", strconv.Itoa(max), rng)
	if err != nil || out == "" {
		return nil
	}
	var cs []Commit
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 4)
		if len(f) == 4 {
			ts, _ := strconv.ParseInt(f[1], 10, 64)
			cs = append(cs, Commit{Hash: f[0], When: time.Unix(ts, 0), Author: f[2], Subject: f[3]})
		}
	}
	return cs
}

// MergeBase of two refs.
func MergeBase(dir, a, b string) string {
	s, _ := Run(dir, "merge-base", a, b)
	return s
}

// ShortHash of a ref.
func ShortHash(dir, ref string) string {
	s, _ := Run(dir, "rev-parse", "--short", ref)
	return s
}

// RefTime is the committer time of a ref's last reflog entry (for "pushed 6m
// ago" / "fetched 14s ago"); zero if unknown.
func RefTime(dir, ref string) time.Time {
	s, err := Run(dir, "log", "-g", "-1", "--format=%gd", "--date=unix", ref)
	if err == nil {
		// %gd with --date=unix gives ref@{1700000000}
		if i := strings.Index(s, "@{"); i >= 0 {
			if ts, err := strconv.ParseInt(strings.TrimSuffix(s[i+2:], "}"), 10, 64); err == nil {
				return time.Unix(ts, 0)
			}
		}
	}
	return time.Time{}
}

// Conflict is a predicted merge conflict between a branch and its base.
type Conflict struct {
	Files []ConflictFile
	Tree  string
}

// ConflictFile is one conflicting path with its conflict-marker hunks.
type ConflictFile struct {
	Path    string
	Hunks   int
	Preview []string // first hunk with a little context
}

// PredictConflict runs `git merge-tree --write-tree` (no checkout touched).
// It returns nil when the merge would be clean.
func PredictConflict(dir, base, head string) (*Conflict, error) {
	out, err := Run(dir, "merge-tree", "--write-tree", "--name-only", "--no-messages", base, head)
	if err == nil {
		return nil, nil
	}
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != 1 {
		return nil, err
	}
	lines := strings.Split(out, "\n")
	if len(lines) == 0 {
		return nil, nil
	}
	c := &Conflict{Tree: lines[0]}
	seen := map[string]bool{}
	for _, p := range lines[1:] {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		cf := ConflictFile{Path: p}
		if blob, err := Run(dir, "cat-file", "-p", c.Tree+":"+p); err == nil {
			cf.Hunks, cf.Preview = markers(blob)
		}
		c.Files = append(c.Files, cf)
	}
	sort.Slice(c.Files, func(i, j int) bool { return c.Files[i].Hunks < c.Files[j].Hunks })
	return c, nil
}

func markers(blob string) (hunks int, preview []string) {
	lines := strings.Split(blob, "\n")
	first := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "<<<<<<< ") {
			hunks++
			if first < 0 {
				first = i
			}
		}
	}
	if first >= 0 {
		start := first - 1
		if start < 0 {
			start = 0
		}
		for i := start; i < len(lines) && len(preview) < 12; i++ {
			preview = append(preview, lines[i])
			if strings.HasPrefix(lines[i], ">>>>>>> ") {
				break
			}
		}
	}
	return
}

// BranchExists reports a local or remote branch with that name.
func (r Repo) BranchExists(b string) (local, remote bool) {
	if _, err := Run(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+b); err == nil {
		local = true
	}
	if _, err := Run(r.Root, "rev-parse", "--verify", "--quiet", "refs/remotes/"+r.Remote+"/"+b); err == nil {
		remote = true
	}
	return
}

// ValidBranchName runs git check-ref-format. It needs no repository, so it
// runs without -C: a missing or moved repo dir must not make a good name look bad.
func (r Repo) ValidBranchName(b string) bool {
	if b == "" || strings.HasPrefix(b, "@{") {
		return false
	}
	return exec.Command("git", "check-ref-format", "--branch", b).Run() == nil
}

// AddWorktree creates a worktree with a new branch from base.
// A local branch is checked out as is; a branch that exists only on the
// remote gets a local branch tracking it; otherwise a new branch is cut
// from baseRef.
func (r Repo) AddWorktree(path, branch, baseRef string) error {
	local, remote := r.BranchExists(branch)
	var err error
	switch {
	case local:
		_, err = Run(r.Root, "worktree", "add", path, branch)
	case remote:
		_, err = Run(r.Root, "worktree", "add", "--track", "-b", branch, path, r.Remote+"/"+branch)
	default:
		_, err = Run(r.Root, "worktree", "add", "-b", branch, path, baseRef)
	}
	return err
}

// RemoveWorktree removes a worktree and optionally its branch. Uncommitted
// work goes with it; a locked worktree stays unless overrideLock, for which
// git wants --force twice.
func (r Repo) RemoveWorktree(path, branch string, deleteBranch, overrideLock bool) error {
	args := []string{"worktree", "remove", "--force"}
	if overrideLock {
		args = append(args, "--force")
	}
	if _, err := Run(r.Root, append(args, path)...); err != nil {
		// The reason first: the command and path would push it off the line.
		var ge *Error
		if errors.As(err, &ge) {
			return fmt.Errorf("not deleted: %s", strings.TrimPrefix(ge.Msg, "fatal: "))
		}
		return err
	}
	if deleteBranch && branch != "" {
		if _, err := Run(r.Root, "branch", "-D", branch); err != nil {
			if local, _ := r.BranchExists(branch); local { // else it was gone already
				var ge *Error
				if errors.As(err, &ge) {
					err = errors.New(strings.TrimPrefix(ge.Msg, "error: "))
				}
				return fmt.Errorf("worktree deleted, but branch %s stays: %w", branch, err)
			}
		}
	}
	return nil
}

// WorktreeAdded is when git worktree add made the worktree at path; zero for
// a main checkout or when it cannot be told. Git writes commondir once, then.
func WorktreeAdded(path string) time.Time {
	b, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return time.Time{}
	}
	dir := strings.TrimSpace(strings.TrimPrefix(string(b), "gitdir:"))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(path, dir)
	}
	st, err := os.Stat(filepath.Join(dir, "commondir"))
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// Landed reports whether every commit on branch that is not on base has
// reached base anyway: as the same change (a rebase or cherry-pick), or
// named in a commit message there (a squash merge lists the commits it
// folds in, and leaves no other trace in git). No such commits: true.
func Landed(dir, base, branch string) bool {
	out, err := Run(dir, "cherry", base, branch)
	if err != nil {
		return false
	}
	var missing []string // shas whose change is not on base
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "+ ") {
			missing = append(missing, strings.TrimPrefix(l, "+ "))
		}
	}
	if len(missing) == 0 {
		return true
	}
	mb, err := Run(dir, "merge-base", base, branch)
	if err != nil {
		return false
	}
	msgs, err := Run(dir, "log", "--format=%B", "-n", "2000", mb+".."+base)
	if err != nil || msgs == "" {
		return false
	}
	for _, sha := range missing {
		subj, err := Run(dir, "log", "-1", "--format=%s", sha)
		if err != nil || len(strings.TrimSpace(subj)) < 12 || !strings.Contains(msgs, strings.TrimSpace(subj)) {
			return false // short subjects ("fix", "wip") prove nothing
		}
	}
	return true
}

// Fetch updates remote refs.
func (r Repo) Fetch() error {
	_, err := Run(r.Root, "fetch", "--quiet", "--prune", r.Remote)
	return err
}

// Branches lists local branch names.
func (r Repo) Branches() []string {
	out, _ := Run(r.Root, "for-each-ref", "--format=%(refname:short)", "--sort=-committerdate", "refs/heads")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// CommitsToday counts commits made today on all local branches.
func (r Repo) CommitsToday() int {
	y, m, d := time.Now().Date()
	since := time.Date(y, m, d, 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	out, err := Run(r.Root, "rev-list", "--count", "--since="+since, "--branches")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(out)
	return n
}

// DiffStat returns `git diff` for a worktree (working tree + staged) for viewing.
func DiffText(dir string) string {
	a, _ := Run(dir, "diff", "--stat", "HEAD")
	b, _ := Run(dir, "diff", "HEAD")
	return strings.TrimSpace(a + "\n\n" + b)
}

// DirSize returns the total size of files under dir (bytes), best effort and bounded.
func DirSize(dir string) int64 {
	out, err := exec.Command("du", "-sk", dir).Output()
	if err != nil {
		return 0
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return 0
	}
	kb, _ := strconv.ParseInt(f[0], 10, 64)
	return kb * 1024
}
