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

	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/gh"
	"deckhand/internal/git"
	"deckhand/internal/hook"
	"deckhand/internal/notify"
	"deckhand/internal/term"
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

// alivePanes counts deckhand-launched sessions whose terminal is still open.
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
	env := map[string]string{"DECKHAND_WORKTREE": path}
	mode := m.cfg.Agents.OpenIn
	if mode == "built-in" || !term.Available() {
		c := exec.Command("sh", "-c", l.Command)
		c.Dir = path
		c.Env = append(os.Environ(), "DECKHAND_WORKTREE="+path)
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
		p, err := term.Launch(mode, path, windowName(branch), l.Command, env)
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
			text: fmt.Sprintf("started %s in %s · %s · ⏎ attaches", providerLabel(l.Provider), branch, where),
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
	provider := m.cfg.Agents.DefaultProvider
	if l := m.st.Launches[path]; l != nil && l.Provider != "shell" {
		provider = l.Provider
	}
	if provider == "shell" {
		provider = "claude-code"
	}
	l := &Launch{Provider: provider, Task: text, Gates: m.rulesFor(path).Gates}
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
		l := &Launch{Provider: provider, Gates: m.cfg.Agents.Gates}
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

// --- approvals -----------------------------------------------------------------

func (m *Model) currentApproval() *Approval {
	var path string
	switch m.scr {
	case scrAgents:
		if s := m.selectedAgent(); s != nil {
			path = s.Worktree
		}
	default:
		if w := m.selectedWT(); w != nil {
			path = w.Path
		}
	}
	if path != "" {
		if as := m.approvalsFor(path); len(as) > 0 {
			return as[0]
		}
	}
	return nil
}

func (m *Model) decide(a *Approval, decision, reason string, updated map[string]any) {
	a.P.Reply(event.Decision{Decision: decision, Reason: reason, UpdatedInput: updated})
	delete(m.approvals, a.ID)
	s := m.sessions[a.Session]
	if s == nil {
		return
	}
	word := map[string]string{"allow": "approved", "deny": "denied"}[decision]
	detail := fmt.Sprintf("◈ %s %s(%s)", word, a.Ev.Tool, a.Ev.Detail)
	if updated != nil {
		detail = fmt.Sprintf("◈ approved edited command: %s", updated["command"])
	}
	ev := event.Event{TS: time.Now(), Kind: event.Hook, Detail: detail, Worktree: a.Ev.Worktree, Session: s.ID, Provider: s.Provider}
	s.addLog(ev)
	m.elog.write(ev)
	m.refreshSessionState(s)
	if decision == "allow" {
		s.State = stRunning
		s.Now, s.NowSince = "running "+strings.ToLower(a.Ev.Tool)+" "+a.Ev.Detail, time.Now()
	}
	if !m.hasApproval(s) && decision == "deny" {
		s.State = stRunning
	}
}

func (m *Model) alwaysAllow(a *Approval) {
	entry := a.Ev.Tool
	if a.Ev.Tool == "Bash" {
		if c, _ := a.Ev.Input["command"].(string); c != "" {
			entry = strings.TrimSpace(c)
		}
	}
	list := m.cfg.Agents.AlwaysAllow[m.repo.Root]
	if !contains(list, entry) {
		m.cfg.Agents.AlwaysAllow[m.repo.Root] = append(list, entry)
		if err := config.Save(m.cfg); err != nil {
			m.setFlash("could not save the allowlist: "+err.Error(), true)
		}
	}
	m.decide(a, "allow", "always allowed in deckhand", nil)
	m.setFlash("always allowed: "+entry, false)
}

// --- git operations ------------------------------------------------------------

func (m *Model) rebase(path, branch string) tea.Cmd {
	base := m.git.BaseRef
	return func() tea.Msg {
		if _, err := git.Run(path, "rebase", base); err != nil {
			_, _ = git.Run(path, "rebase", "--abort")
			return doneMsg{err: fmt.Errorf("rebase of %s onto %s stopped on conflicts · aborted, nothing changed · h hands it to the agent", branch, base), refresh: true}
		}
		return doneMsg{text: fmt.Sprintf("rebased %s onto %s · push when ready (checks go stale)", branch, base), refresh: true}
	}
}

func (m *Model) mergeBase(path, branch string) tea.Cmd {
	base := m.git.BaseRef
	return func() tea.Msg {
		if _, err := git.Run(path, "merge", "--no-edit", base); err != nil {
			_, _ = git.Run(path, "merge", "--abort")
			return doneMsg{err: fmt.Errorf("merging %s into %s conflicts · aborted, nothing changed · h hands it to the agent", base, branch), refresh: true}
		}
		return doneMsg{text: fmt.Sprintf("merged %s into %s", base, branch), refresh: true}
	}
}

func (m *Model) removeWorktree(path, branch string) tea.Cmd {
	if p, ok := m.paneFor(path); ok {
		_ = term.Kill(p.ID)
	} else if l := m.st.Launches[path]; l != nil && l.Pane != "" {
		_ = term.Kill(l.Pane)
	}
	delete(m.st.Launches, path)
	m.st.save()
	for k, s := range m.sessions {
		if s.Worktree == path {
			delete(m.sessions, k)
		}
	}
	repo := m.repo
	return func() tea.Msg {
		if err := repo.RemoveWorktree(path, branch, true); err != nil {
			return doneMsg{err: err, refresh: true}
		}
		return doneMsg{text: "removed " + config.Tilde(path) + " and branch " + branch, refresh: true}
	}
}

func (m *Model) killAgent(path, branch string) tea.Cmd {
	p, ok := m.paneFor(path)
	if !ok {
		m.setFlash("no live tmux pane for "+branch+" (started outside deckhand?)", true)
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
		l = &Launch{Provider: provider, Gates: m.cfg.Agents.Gates, Branch: branch, Created: time.Now()}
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
	return m.sendToAgent(w.Path, w.Branch, conflictPrompt(m.git.BaseRef, w.Conflict))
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
	if m.ghc == nil || m.logBusy[j.ID] {
		return nil
	}
	if _, ok := m.failures[j.ID]; ok {
		return nil
	}
	m.logBusy[j.ID] = true
	c := m.ghc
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
	w := m.wtByBranch(r.Branch)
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
	if m.ghc == nil {
		return nil
	}
	c, run, job, path, branch := m.ghc, *r, *j, w.Path, w.Branch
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
	if m.ghc == nil {
		return nil
	}
	c, id := m.ghc, r.ID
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
	if m.ghc == nil {
		m.setFlash("GitHub is not connected: "+m.ghErr, true)
		return nil
	}
	path, branch, remote := w.Path, w.Branch, m.repo.Remote
	create := m.createPR(branch, path, false)
	return func() tea.Msg {
		if _, err := git.Run(path, "push", "-u", remote, branch); err != nil {
			return doneMsg{err: err}
		}
		return create()
	}
}
