package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/hook"
	"github.com/jmartinez5120/treehouse/internal/notify"
	"github.com/jmartinez5120/treehouse/internal/term"
)

func providerLabel(p string) string {
	switch p {
	case "claude-code":
		return "claude"
	case "codex":
		return "codex"
	}
	return "shell"
}

// agentCommand builds the shell command that starts a provider.
func (m *Model) agentCommand(provider, task string, cont bool) string {
	switch provider {
	case "claude-code":
		c := strings.TrimSpace(m.cfg.Agents.ClaudeCommand)
		if c == "" {
			c = "claude"
		}
		if cont {
			c += " --continue"
		}
		if task != "" {
			c += " " + term.ShellQuote(task)
		}
		return c
	case "codex":
		c := strings.TrimSpace(m.cfg.Agents.CodexCommand)
		if c == "" {
			c = "codex"
		}
		c += " -c " + term.ShellQuote(fmt.Sprintf(`notify=["%s","codex-notify"]`, hook.SelfPath()))
		if cont {
			c += " resume --last"
		}
		if task != "" {
			c += " " + term.ShellQuote(task)
		}
		return c
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "sh"
}

// resumeCommand continues a session where it left off.
func (m *Model) resumeCommand(provider, id string) string {
	switch provider {
	case "claude-code":
		c := strings.TrimSpace(m.cfg.Agents.ClaudeCommand)
		if c == "" {
			c = "claude"
		}
		return withoutFlag(c, "--continue") + " --resume " + term.ShellQuote(id)
	case "codex":
		return m.agentCommand("codex", "", false) + " resume " + term.ShellQuote(id)
	}
	return ""
}

// withoutFlag drops a flag a configured command may carry (it would clash).
func withoutFlag(c, flag string) string {
	var out []string
	for _, f := range strings.Fields(c) {
		if f != flag {
			out = append(out, f)
		}
	}
	return strings.Join(out, " ")
}

func windowName(branch string) string {
	n := branch
	if i := strings.LastIndexByte(n, '/'); i >= 0 {
		n = n[i+1:]
	}
	if len(n) > 20 {
		n = n[:20]
	}
	return n
}

// alivePanes counts th-launched sessions whose terminal is still open.
func (m *Model) alivePanes() int {
	n := 0
	for _, l := range m.st.Launches {
		if l.Queued || l.Pane == "" || l.Provider == "shell" {
			continue
		}
		if p, ok := m.panes[l.Pane]; ok && !p.Dead {
			n++
		}
	}
	return n
}

// launch starts (or queues) a provider in a worktree.
func (m *Model) launch(path, branch string, l *Launch, setup []string) tea.Cmd {
	if l.Provider == "claude-code" {
		if err := hook.InstallWorktree(path); err != nil {
			m.setFlash("could not install Claude Code hooks: "+err.Error(), true)
		}
	}
	agentCmd := m.agentCommand(l.Provider, l.Task, false)
	if l.Resume != "" {
		agentCmd = m.resumeCommand(l.Provider, l.Resume)
	}
	cmd := agentCmd
	if len(setup) > 0 {
		cmd = strings.Join(setup, "; ") + "; exec " + agentCmd
	}
	l.Command, l.Branch = cmd, branch
	if l.Created.IsZero() {
		l.Created = time.Now()
	}
	m.st.Launches[path] = l
	if l.Provider != "shell" && m.alivePanes() >= m.cfg.Agents.MaxLive {
		l.Queued = true
		m.st.save()
		m.setFlash(fmt.Sprintf("%s queued · %d agents live (max %d)", branch, m.alivePanes(), m.cfg.Agents.MaxLive), false)
		return nil
	}
	l.Queued = false
	m.st.save()
	return m.spawn(path, branch, l)
}

func (m *Model) spawn(path, branch string, l *Launch) tea.Cmd {
	env := map[string]string{"TH_WORKTREE": path}
	mode := m.cfg.Agents.OpenIn
	if mode == "built-in" || !term.Available() {
		c := exec.Command("sh", "-c", l.Command)
		c.Dir = path
		c.Env = append(os.Environ(), "TH_WORKTREE="+path)
		note := ""
		if mode != "built-in" {
			note = " (tmux not found)"
		}
		m.setFlash("running "+providerLabel(l.Provider)+" in "+branch+note+" · exit it to return", false)
		return tea.ExecProcess(c, func(err error) tea.Msg {
			return doneMsg{text: providerLabel(l.Provider) + " in " + branch + " exited", err: nil, refresh: true}
		})
	}
	return func() tea.Msg {
		p, err := term.LaunchStyled(mode, path, windowName(branch), l.Command, env, m.termStyle(path))
		if err != nil {
			return doneMsg{err: err}
		}
		pane := p.ID
		where := "tmux window"
		if mode == "tmux-split" && term.Inside() {
			where = "tmux split"
		} else if !term.Inside() {
			where = "tmux session '" + term.SessionName + "'"
		}
		return doneMsg{
			text: fmt.Sprintf("started %s in %s · %s · ⏎ a attaches", providerLabel(l.Provider), branch, where),
			after: func(m *Model) tea.Cmd {
				if cur := m.st.Launches[path]; cur != nil {
					cur.Pane = pane
					m.st.save()
				}
				return nil
			},
		}
	}
}

// startQueued launches queued agents when there is room.
func (m *Model) startQueued() tea.Cmd {
	type q struct {
		path string
		l    *Launch
	}
	var queue []q
	for p, l := range m.st.Launches {
		if l.Queued {
			queue = append(queue, q{p, l})
		}
	}
	if len(queue) == 0 {
		return nil
	}
	sort.Slice(queue, func(i, j int) bool { return queue[i].l.Created.Before(queue[j].l.Created) })
	var cmds []tea.Cmd
	room := m.cfg.Agents.MaxLive - m.alivePanes()
	for _, it := range queue {
		if room <= 0 {
			break
		}
		if _, err := os.Stat(it.path); err != nil {
			delete(m.st.Launches, it.path)
			continue
		}
		it.l.Queued = false
		room--
		cmds = append(cmds, m.spawn(it.path, it.l.Branch, it.l))
	}
	m.st.save()
	return tea.Batch(cmds...)
}

// paneFor returns the live tmux pane of a worktree's session.
func (m *Model) paneFor(path string) (term.Pane, bool) {
	l := m.st.Launches[path]
	if l == nil || l.Pane == "" {
		return term.Pane{}, false
	}
	p, ok := m.panes[l.Pane]
	if !ok || p.Dead {
		return term.Pane{}, false
	}
	return p, true
}

// sendToAgent types a message into a worktree's agent, starting one if needed.
func (m *Model) sendToAgent(path, branch, text string) tea.Cmd {
	if p, ok := m.paneFor(path); ok {
		if s := m.sessionFor(path); s != nil {
			s.addLog(event.Event{TS: time.Now(), Kind: event.Think, Detail: "you: " + firstLine(text)})
		}
		return func() tea.Msg {
			if err := term.SendText(p.ID, text, true); err != nil {
				return doneMsg{err: err}
			}
			return doneMsg{text: "sent to the agent in " + branch}
		}
	}
	if s := m.sessionFor(path); s != nil && s.live() && !strings.HasPrefix(s.Key, launchKey) {
		// It runs in a terminal Treehouse did not open (a new window, your own
		// tab): Treehouse can't type there, and must not start a second agent.
		m.setFlash("the agent in "+branch+" runs in its own terminal window · type there", true)
		return nil
	}
	provider := m.cfg.Agents.DefaultProvider
	if l := m.st.Launches[path]; l != nil && l.Provider != "shell" {
		provider = l.Provider
	}
	if provider == "shell" {
		provider = "claude-code"
	}
	l := &Launch{Provider: provider, Task: text}
	m.setFlash("no live agent in "+branch+" · starting "+providerLabel(provider)+" with the message", false)
	return m.launch(path, branch, l, nil)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// attach hands the terminal to the selected worktree's session.
func (m *Model) attach(path, branch string) tea.Cmd {
	p, ok := m.paneFor(path)
	if !ok {
		if l := m.st.Launches[path]; l != nil && l.Queued {
			m.setFlash(branch+" is queued; it starts when a slot frees up", false)
			return nil
		}
		provider := m.cfg.Agents.DefaultProvider
		l := &Launch{Provider: provider}
		return m.launch(path, branch, l, nil)
	}
	if term.Inside() {
		return func() tea.Msg {
			if err := term.Focus(p); err != nil {
				return doneMsg{err: err}
			}
			return nil
		}
	}
	m.setFlash("attached · detach with your tmux prefix + d to come back", false)
	return tea.ExecProcess(term.AttachCmd(p), func(err error) tea.Msg {
		if err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: "back from " + branch}
	})
}

// --- git operations ------------------------------------------------------------

func (m *Model) rebase(path, branch string) tea.Cmd {
	r := m.repoOf(path)
	if r == nil {
		return nil
	}
	base := r.git.BaseRef
	return func() tea.Msg {
		if _, err := git.Run(path, "rebase", base); err != nil {
			_, _ = git.Run(path, "rebase", "--abort")
			return doneMsg{err: fmt.Errorf("rebase of %s onto %s stopped on conflicts · aborted, nothing changed · h hands it to the agent", branch, base), refresh: true}
		}
		return doneMsg{text: fmt.Sprintf("rebased %s onto %s · push when ready (checks go stale)", branch, base), refresh: true}
	}
}

func (m *Model) mergeBase(path, branch string) tea.Cmd {
	r := m.repoOf(path)
	if r == nil {
		return nil
	}
	base := r.git.BaseRef
	return func() tea.Msg {
		if _, err := git.Run(path, "merge", "--no-edit", base); err != nil {
			_, _ = git.Run(path, "merge", "--abort")
			return doneMsg{err: fmt.Errorf("merging %s into %s conflicts · aborted, nothing changed · h hands it to the agent", base, branch), refresh: true}
		}
		return doneMsg{text: fmt.Sprintf("merged %s into %s", base, branch), refresh: true}
	}
}

// removeWorktreeAnd removes a worktree (closing its Treehouse terminal) and,
// if deleteBranch, its local branch. First goes every sub-worktree under it
// (deepest first): a subagent's worktree has no use once the worktree that
// spawned it is gone. The sub-worktrees' branches follow deleteBranch.
//
// overrideLock deletes locked worktrees too. Pass it only when the user has
// confirmed a prompt that showed lockWarnings; without it a lock on any of
// them stops the delete before anything, the agent included, is touched.
func (m *Model) removeWorktreeAnd(path, branch string, deleteBranch, overrideLock bool) tea.Cmd {
	r := m.repoOf(path)
	if r == nil {
		m.setFlash(config.Tilde(path)+" is not a worktree Treehouse watches", true)
		return nil
	}
	if locks := m.lockWarnings(path); len(locks) > 0 && !overrideLock {
		m.setFlash("not deleted: "+strings.Join(locks, "; "), true)
		return nil
	}
	type target struct{ path, branch string }
	var subs []target
	for _, c := range m.descendants(path) {
		m.forgetWorktree(c.Path)
		subs = append(subs, target{c.Path, c.Branch})
	}
	repo := r.repo
	m.forgetWorktree(path)
	return func() tea.Msg {
		var failed []string
		for _, c := range subs {
			if err := repo.RemoveWorktree(c.path, c.branch, deleteBranch, overrideLock); err != nil {
				failed = append(failed, filepath.Base(c.path)+": "+err.Error())
			}
		}
		if err := repo.RemoveWorktree(path, branch, deleteBranch, overrideLock); err != nil {
			return doneMsg{err: err, refresh: true}
		}
		text := "removed " + config.Tilde(path)
		if deleteBranch && branch != "" {
			text += " and branch " + branch
		} else if branch != "" {
			text += " · branch " + branch + " kept"
		}
		if n := len(subs) - len(failed); n > 0 {
			text += " · and " + plural(n, "sub-worktree")
		}
		if len(failed) > 0 {
			return doneMsg{err: fmt.Errorf("%s · could not remove %s", text, strings.Join(failed, "; ")), refresh: true}
		}
		return doneMsg{text: text, refresh: true}
	}
}

// lockWarnings names each locked worktree that deleting path would remove:
// itself and its sub-worktrees.
func (m *Model) lockWarnings(path string) []string {
	var out []string
	for _, w := range append([]*WT{m.wtByPath(path)}, m.descendants(path)...) {
		if w != nil && w.Locked {
			out = append(out, firstNonEmpty(w.Branch, filepath.Base(w.Path))+" is "+w.LockNote())
		}
	}
	return out
}

// confirmRemove asks before removing a worktree and its branch, and says
// which locks a yes overrides.
func (m *Model) confirmRemove(title, question, path, branch string) *overlay {
	ov := confirmOverlay(title, question, func(m *Model) tea.Cmd { return m.removeWorktreeAnd(path, branch, true, true) })
	for _, l := range m.lockWarnings(path) {
		ov.lines = append(ov.lines, "⚠ "+l+" · deleting overrides the lock.")
	}
	ov.lines = append(ov.lines, m.subLines(path, true)...)
	return ov
}

// descendants lists the sub-worktrees under path, deepest first.
func (m *Model) descendants(path string) []*WT {
	var out []*WT
	var walk func(p string, depth int)
	walk = func(p string, depth int) {
		if depth > 8 {
			return
		}
		for _, w := range m.allWTs() {
			if w.Parent == p && w.Path != path {
				walk(w.Path, depth+1)
				out = append(out, w)
			}
		}
	}
	walk(path, 0)
	return out
}

// forgetWorktree stops a worktree's tmux agent and drops what Treehouse
// keeps about it, before the worktree itself is removed.
func (m *Model) forgetWorktree(path string) {
	if p, ok := m.paneFor(path); ok {
		_ = term.Kill(p.ID)
	} else if l := m.st.Launches[path]; l != nil && l.Pane != "" {
		_ = term.Kill(l.Pane)
	}
	delete(m.st.Launches, path)
	delete(m.st.Themes, path) // its theme is free again
	m.st.save()
	for k, s := range m.sessions {
		if s.Worktree == path {
			delete(m.sessions, k)
		}
	}
}

func (m *Model) killAgent(path, branch string) tea.Cmd {
	p, ok := m.paneFor(path)
	if !ok {
		m.setFlash("no live tmux pane for "+branch+" (started outside Treehouse?)", true)
		return nil
	}
	return func() tea.Msg {
		if err := term.Kill(p.ID); err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: "stopped the agent in " + branch}
	}
}

// restart respawns a worktree's agent: cont = continue the last conversation,
// task = first prompt for a fresh one.
func (m *Model) restart(path, branch string, cont bool, task string, then string) tea.Cmd {
	l := m.st.Launches[path]
	provider := m.cfg.Agents.DefaultProvider
	if s := m.sessionFor(path); s != nil {
		provider = s.Provider
	}
	if l != nil && l.Provider != "" {
		provider = l.Provider
	}
	if provider == "agent" || provider == "shell" {
		provider = "claude-code"
	}
	cmd := m.agentCommand(provider, task, cont)
	if l == nil {
		l = &Launch{Provider: provider, Branch: branch, Created: time.Now()}
		m.st.Launches[path] = l
	}
	l.Command, l.Provider = cmd, provider
	m.st.save()
	if provider == "claude-code" {
		_ = hook.InstallWorktree(path)
	}
	paneID := l.Pane
	if _, ok := m.panes[paneID]; !ok || paneID == "" {
		return m.spawn(path, branch, l)
	}
	return func() tea.Msg {
		if err := term.Respawn(paneID, path, cmd); err != nil {
			return doneMsg{err: err}
		}
		if then != "" {
			time.Sleep(4 * time.Second)
			_ = term.SendText(paneID, then, true)
		}
		return doneMsg{text: "restarted " + providerLabel(provider) + " in " + branch}
	}
}

func (m *Model) resumeWithSummary(s *Session, branch string) tea.Cmd {
	var b strings.Builder
	fmt.Fprintf(&b, "You are picking up work in this worktree (branch %s). The previous session ended: %s.\n", branch, firstNonEmpty(s.Reason, s.State))
	b.WriteString("Its last actions were:\n")
	start := len(s.Log) - 12
	if start < 0 {
		start = 0
	}
	for _, ev := range s.Log[start:] {
		fmt.Fprintf(&b, "- %s %s\n", strings.ToUpper(ev.Kind), ev.Detail)
	}
	b.WriteString("Run git status and git diff to see what is done, then continue the task. Keep your context lean.")
	return m.restart(s.Worktree, branch, false, b.String(), "")
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// --- conflicts and CI hand-offs -------------------------------------------------

func isLockfile(p string) bool {
	switch filepath.Base(p) {
	case "pnpm-lock.yaml", "package-lock.json", "yarn.lock", "go.sum", "Cargo.lock", "poetry.lock", "Gemfile.lock", "composer.lock", "uv.lock", "bun.lockb":
		return true
	}
	return false
}

func lockRegen(p string) string {
	switch filepath.Base(p) {
	case "pnpm-lock.yaml":
		return "pnpm install"
	case "package-lock.json":
		return "npm install"
	case "yarn.lock":
		return "yarn install"
	case "go.sum":
		return "go mod tidy"
	case "Cargo.lock":
		return "cargo generate-lockfile"
	}
	return "the package manager"
}

// conflictPrompt is what "h hand to agent" sends for a conflict.
func conflictPrompt(base string, c *git.Conflict) string {
	var files, locks []string
	for _, f := range c.Files {
		if isLockfile(f.Path) {
			locks = append(locks, f.Path)
		} else {
			files = append(files, f.Path)
		}
	}
	p := "resolve conflicts with " + base + ": rebase onto " + base
	if len(files) > 0 {
		p += ", resolve " + strings.Join(files, ", ") + " keeping both sides' intent"
	}
	for _, l := range locks {
		p += ", regenerate " + l + " with " + lockRegen(l) + " (don't hand-merge it)"
	}
	return p + ", run the tests, push"
}

func (m *Model) handConflict(w *WT) tea.Cmd {
	if w.Conflict == nil {
		m.setFlash("no predicted conflict for "+w.Branch, false)
		return nil
	}
	return m.sendToAgent(w.Path, w.Branch, conflictPrompt(w.R.git.BaseRef, w.Conflict))
}

// failedJob finds the first failed job of a run.
func (m *Model) failedJob(runID int64) *gh.Job {
	for _, j := range m.jobs[runID] {
		if j.Conclusion == "failure" || j.Conclusion == "timed_out" {
			jj := j
			return &jj
		}
	}
	return nil
}

func (m *Model) fetchJobLog(j gh.Job) tea.Cmd {
	r := m.repoOfJob(j.ID)
	if r == nil || r.ghc == nil || m.logBusy[j.ID] {
		return nil
	}
	if _, ok := m.failures[j.ID]; ok {
		return nil
	}
	m.logBusy[j.ID] = true
	c := r.ghc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		log, err := c.JobLog(ctx, j.ID)
		return jobLogMsg{job: j, log: log, err: err}
	}
}

func ciPrompt(r *gh.Run, f *gh.Failure) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CI failed on %s (%s run #%d, commit %s): job %s", r.Branch, r.File, r.Number, short(r.SHA), f.Job)
	if f.Step != "" {
		fmt.Fprintf(&b, ", step %q", f.Step)
	}
	if f.ExitCode != "" {
		fmt.Fprintf(&b, ", exit %s", f.ExitCode)
	}
	b.WriteString(".\nFailing output:\n```\n")
	for _, l := range f.Lines {
		b.WriteString(l + "\n")
	}
	if f.Summary != "" && !contains(f.Lines, f.Summary) {
		b.WriteString(f.Summary + "\n")
	}
	b.WriteString("```\nReproduce it locally, fix the cause (not the test, unless the test is wrong), run the tests, then push.")
	return b.String()
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// handRunToAgent sends a failed run's log to the agent of its worktree.
func (m *Model) handRunToAgent(r *gh.Run, auto bool) tea.Cmd {
	w := m.wtIn(r.Root, r.Branch)
	if w == nil {
		if !auto {
			m.setFlash("no worktree for "+r.Branch+" · c on the PRs screen checks it out", true)
		}
		return nil
	}
	j := m.failedJob(r.ID)
	if j == nil {
		if !auto {
			m.setFlash("jobs for this run are still loading", false)
		}
		return nil
	}
	if f := m.failures[j.ID]; f != nil {
		m.st.Handed[r.ID] = time.Now().Format("15:04")
		m.st.save()
		return m.sendToAgent(w.Path, w.Branch, ciPrompt(r, f))
	}
	if w.R.ghc == nil {
		return nil
	}
	c, run, job, path, branch := w.R.ghc, *r, *j, w.Path, w.Branch
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		log, err := c.JobLog(ctx, job.ID)
		if err != nil {
			return doneMsg{err: fmt.Errorf("fetch log: %w", err)}
		}
		f := gh.ExtractFailure(job, log)
		return doneMsg{after: func(m *Model) tea.Cmd {
			m.failures[job.ID] = &f
			m.st.Handed[run.ID] = time.Now().Format("15:04")
			m.st.save()
			return m.sendToAgent(path, branch, ciPrompt(&run, &f))
		}}
	}
}

func (m *Model) rerunFailed(r *gh.Run) tea.Cmd {
	rs := m.repoByRoot(r.Root)
	if rs == nil || rs.ghc == nil {
		return nil
	}
	c, id := rs.ghc, r.ID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := c.RerunFailed(ctx, id); err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: fmt.Sprintf("re-running failed jobs of #%d", r.Number), refresh: true}
	}
}

func openURL(u string) tea.Cmd {
	return func() tea.Msg {
		if u == "" {
			return doneMsg{err: fmt.Errorf("no URL")}
		}
		if err := notify.Open(u); err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: "opened " + u}
	}
}

// openEditor opens the worktree (or its first conflicted file) in $EDITOR.
func (m *Model) openEditor(w *WT) tea.Cmd {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if ed == "" {
		ed = "vi"
	}
	target := "."
	for _, f := range w.Status.Files {
		if f.Code == "U" {
			target = f.Path
			break
		}
	}
	if target == "." && w.Conflict != nil && len(w.Conflict.Files) > 0 {
		target = w.Conflict.Files[0].Path
	}
	c := exec.Command("sh", "-c", ed+" "+term.ShellQuote(target))
	c.Dir = w.Path
	return tea.ExecProcess(c, func(err error) tea.Msg { return doneMsg{err: err, refresh: true} })
}

func gitLogSubject(path string) string {
	s, _ := git.Run(path, "log", "-1", "--format=%s")
	return s
}

// pushAndOpenPR pushes the branch (setting upstream) and opens a PR.
func (m *Model) pushAndOpenPR(w *WT) tea.Cmd {
	if w.R.ghc == nil {
		m.setFlash("GitHub is not connected for "+w.R.repo.Name+": "+w.R.ghErr, true)
		return nil
	}
	path, branch, remote := w.Path, w.Branch, w.R.repo.Remote
	create := m.createPR(w.R, branch, path, false)
	return func() tea.Msg {
		if _, err := git.Run(path, "push", "-u", remote, branch); err != nil {
			return doneMsg{err: err}
		}
		return create()
	}
}
