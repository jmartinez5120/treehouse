package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/gh"
	"deckhand/internal/notify"
	"deckhand/internal/policy"
	"deckhand/internal/server"
)

// ingest handles one record from the socket.
func (m *Model) ingest(ev event.Event, p *server.Pending) tea.Cmd {
	var w *WT
	if ev.Cwd != "" {
		w = m.wtByPath(ev.Cwd)
	}
	if w == nil && ev.Worktree != "" {
		w = m.wtByBranch(ev.Worktree)
	}
	if w == nil {
		// Not one of ours: answer "no opinion" so the agent isn't blocked.
		if p != nil {
			p.Reply(event.Decision{Decision: "pass"})
		}
		if ev.Kind == event.GH || ev.Kind == event.CI || ev.Kind == event.Git {
			m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Detail, Bad: ev.Failed})
		}
		return nil
	}
	ev.Worktree = w.Branch
	m.elog.write(ev)

	if ev.Kind == event.Git || ev.Kind == event.GH || ev.Kind == event.CI {
		m.pushTicker(tickerItem{TS: ev.TS, Text: w.Branch + " " + ev.Detail, Bad: ev.Failed})
		if ev.Session == "" {
			return nil
		}
	}

	provider := ev.Provider
	if provider == "" {
		provider = "agent"
	}
	id := ev.Session
	if id == "" {
		id = filepath.Base(w.Path)
	}
	key := provider + ":" + id
	s := m.sessions[key]
	if s == nil {
		s = m.newSession(key, id, provider, w.Path, ev.TS)
		s.State = stRunning
	}
	if ev.Model != "" {
		s.Model = ev.Model
	}
	if ev.Transcript != "" && s.Transcript != ev.Transcript {
		s.Transcript = ev.Transcript
		m.watcher.Register(ev.Transcript)
	} else if ev.Transcript != "" {
		m.watcher.Kick()
	}

	if p != nil {
		return m.onHeld(s, w, ev, p)
	}
	m.applyEvent(s, ev, true)
	switch ev.Kind {
	case event.Edit, event.Write, event.Bash:
		m.sh.kickGit()
	}
	return nil
}

// onHeld evaluates a PreToolUse call against the gates.
func (m *Model) onHeld(s *Session, w *WT, ev event.Event, p *server.Pending) tea.Cmd {
	rules := m.rulesFor(w.Path)
	pol := policy.Evaluate(policy.Request{Tool: ev.Tool, Input: ev.Input, WorktreeRoot: w.Path, Cwd: ev.Cwd}, rules)
	if pol == "" {
		p.Reply(event.Decision{Decision: "pass"})
		s.State = stRunning
		s.Now = "running " + strings.ToLower(ev.Tool) + " " + ev.Detail
		if ev.Tool != "Bash" {
			s.Now = nowText(event.Event{Kind: kindOf(ev.Tool), Detail: ev.Detail})
		}
		s.NowSince = time.Now()
		if ev.TS.After(s.LastEvent) {
			s.LastEvent = ev.TS
		}
		return nil
	}
	a := &Approval{ID: p.ID, Ev: ev, P: p, Since: time.Now(), Policy: pol, WT: w.Path, Session: s.Key}
	m.approvals[a.ID] = a
	ev.State, ev.Policy = event.StateHeld, pol
	hookEv := ev
	hookEv.Detail = fmt.Sprintf("PreToolUse ▸ %s(%s) held by policy %s", ev.Tool, ev.Detail, pol)
	s.addLog(hookEv)
	s.addLog(event.Event{TS: ev.TS, Kind: event.Wait, Detail: "◈ awaiting your approval", State: event.StateHeld})
	s.State = stWait
	s.Now = fmt.Sprintf("waiting: %s(%s)", ev.Tool, ev.Detail)
	s.NowSince = time.Now()
	m.elog.write(hookEv)
	m.pushTicker(tickerItem{TS: ev.TS, Text: w.Branch + " ◈ " + ev.Tool + " held · " + pol})
	notify.Send("deckhand · approval needed", w.Branch+": "+ev.Tool+"("+ev.Detail+") · "+pol)
	go func() {
		<-p.Gone
		m.send(goneMsg(a.ID))
	}()
	return nil
}

func kindOf(tool string) string {
	switch tool {
	case "Edit", "MultiEdit", "NotebookEdit":
		return event.Edit
	case "Write":
		return event.Write
	case "Bash":
		return event.Bash
	}
	return event.Read
}

// rulesFor builds the gates for a worktree: the launch's gates (from the New
// worktree dialog) or the defaults from settings.
func (m *Model) rulesFor(path string) policy.Rules {
	g := m.cfg.Agents.Gates
	if l := m.st.Launches[path]; l != nil {
		g = l.Gates
	}
	return policy.Rules{
		Gates:       g,
		Allowlist:   m.cfg.Agents.BashAllowlist,
		Policies:    m.cfg.Agents.Policies,
		AlwaysAllow: m.cfg.Agents.AlwaysAllow[m.repo.Root],
	}
}

// applyEvent folds an agent event into its session. live=false for back-fill.
func (m *Model) applyEvent(s *Session, ev event.Event, live bool) {
	switch ev.Kind {
	case event.Session:
		switch ev.State {
		case event.StateStart:
			if s.State == stExited || s.State == stError {
				s.State = stIdle
			}
			s.Now = "waiting for a prompt"
		case event.StateIdle:
			if !m.hasApproval(s) {
				s.State = stIdle
			}
			s.Now = "idle"
		case event.StateEnded:
			s.State, s.Ended, s.Reason = stExited, ev.TS, strings.TrimPrefix(ev.Detail, "session ended · ")
			s.Now = "ended"
		}
		s.NowSince = ev.TS
		if ev.TS.After(s.LastEvent) {
			s.LastEvent = ev.TS
		}
		if live {
			m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Worktree + " " + ev.Detail})
		}
		return
	case event.Prompt:
		s.State = stRunning
		ev.Kind = event.Think
		ev.Detail = "you: " + ev.Detail
		s.addLog(ev)
		s.Now, s.NowSince = "thinking", ev.TS
		return
	case event.Wait:
		s.addLog(ev)
		if !m.hasApproval(s) {
			s.State = stWait
			if !strings.Contains(strings.ToLower(ev.Detail), "permission") {
				s.State = stIdle
			}
		}
		s.Now, s.NowSince = ev.Detail, ev.TS
		if live && strings.Contains(strings.ToLower(ev.Detail), "permission") {
			notify.Send("deckhand · "+ev.Worktree, ev.Detail)
		}
		return
	case event.Error:
		s.addLog(ev)
		if strings.Contains(ev.Detail, "context limit") {
			s.State, s.Reason = stError, "context limit reached"
			s.Now = "context limit reached"
		}
		if live {
			m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Worktree + " " + ev.Detail, Bad: true})
		}
		return
	}
	s.addLog(ev)
	if live && !m.hasApproval(s) && s.State != stError {
		s.State = stRunning
	}
	if ev.Kind != event.Think || s.Now == "" || live {
		s.Now, s.NowSince = nowText(ev), ev.TS
	}
	if live && ev.Kind == event.Bash && strings.Contains(ev.Detail, " → ") {
		m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Worktree + " ran " + ev.Detail, Bad: ev.Failed})
	}
	if live && ev.Kind == event.Bash && strings.HasPrefix(ev.Detail, "git push") {
		m.sh.kickGH()
	}
}

func (m *Model) hasApproval(s *Session) bool {
	for _, a := range m.approvals {
		if a.Session == s.Key {
			return true
		}
	}
	return false
}

func (m *Model) refreshSessionState(s *Session) {
	if m.hasApproval(s) {
		s.State = stWait
		return
	}
	if s.State == stWait {
		s.State = stRunning
	}
}

func (m *Model) notifyOnce(key, title, body string) {
	if m.notified[key] {
		return
	}
	m.notified[key] = true
	notify.Send("deckhand · "+title, body)
}

// onGH folds a GitHub snapshot in and reacts to changes.
func (m *Model) onGH(s gh.Snapshot) tea.Cmd {
	first := !m.ghSynced
	prev := m.gh
	m.gh = s
	if s.Err == nil || len(s.PRs) > 0 {
		m.ghSynced = true
	}
	for _, r := range s.Runs {
		if len(r.Jobs) > 0 {
			m.jobs[r.ID] = r.Jobs
			if r.Status == "completed" {
				m.sh.mu.Lock()
				m.sh.haveJobs[r.ID] = true
				m.sh.mu.Unlock()
			}
		}
	}
	var cmds []tea.Cmd
	tracked := map[string]*WT{}
	for i := range m.git.WTs {
		tracked[m.git.WTs[i].Branch] = &m.git.WTs[i]
	}
	// Workflow runs: notify / hand failures to agents.
	for _, r := range s.Runs {
		old, seen := m.lastRun[r.ID]
		m.lastRun[r.ID] = r.Status + "/" + r.Conclusion
		if first || !seen && time.Since(r.Updated) > 10*time.Minute {
			continue
		}
		if r.Status == "completed" && r.Conclusion == "failure" && old != "completed/failure" {
			w := tracked[r.Branch]
			if w == nil {
				continue
			}
			m.pushTicker(tickerItem{TS: r.Updated, Text: fmt.Sprintf("%s %s failed", r.Branch, r.File), Bad: true})
			if m.cfg.GitHub.NotifyChecksFail {
				extra := ""
				if m.cfg.GitHub.OnCIFail == "offer" {
					extra = " · press 4 then h to hand the log to the agent"
				}
				m.notifyOnce(fmt.Sprintf("run:%d", r.ID), "checks failed", r.Branch+" · "+r.File+extra)
			}
			if m.cfg.GitHub.OnCIFail == "send" {
				run := r
				cmds = append(cmds, m.handRunToAgent(&run, true))
			}
		}
		if r.Status == "completed" && r.Conclusion == "success" && old != "completed/success" && tracked[r.Branch] != nil {
			m.pushTicker(tickerItem{TS: r.Updated, Text: fmt.Sprintf("%s %s ✓ passed", r.Branch, r.File)})
		}
	}
	// PR changes.
	prevPR := map[int]gh.PR{}
	for _, p := range prev.PRs {
		prevPR[p.Number] = p
	}
	for _, p := range s.PRs {
		old, had := prevPR[p.Number]
		if first {
			if p.State == "MERGED" {
				m.st.MergeSeen[p.Number] = true
			}
			continue
		}
		if m.cfg.GitHub.NotifyReviewRequested && s.Viewer != "" {
			for _, r := range p.Requested {
				if r == "@"+s.Viewer && (!had || !contains(old.Requested, r)) {
					m.notifyOnce(fmt.Sprintf("review:%d", p.Number), "review requested", fmt.Sprintf("#%d %s", p.Number, p.Title))
				}
			}
		}
		if had && p.Mergeable == "CONFLICTING" && old.Mergeable != "CONFLICTING" {
			m.pushTicker(tickerItem{TS: time.Now(), Text: fmt.Sprintf("#%d conflicts with %s", p.Number, p.Base), Bad: true})
			if m.cfg.GitHub.NotifyConflict {
				m.notifyOnce(fmt.Sprintf("prconflict:%d:%s", p.Number, p.HeadSHA), "new conflict", fmt.Sprintf("#%d %s conflicts with %s", p.Number, p.Branch, p.Base))
			}
		}
		if had && m.cfg.GitHub.NotifyPush && p.HeadSHA != old.HeadSHA {
			notify.Send("deckhand · push", fmt.Sprintf("#%d %s", p.Number, p.Branch))
		}
		if p.State == "MERGED" && !m.st.MergeSeen[p.Number] {
			m.st.MergeSeen[p.Number] = true
			m.st.save()
			m.pushTicker(tickerItem{TS: p.Merged, Text: fmt.Sprintf("%s ← #%d merged", p.Base, p.Number)})
			if w := tracked[p.Branch]; w != nil && !w.IsMain {
				cmds = append(cmds, m.afterMerge(p, w.Path))
			}
		}
	}
	// Check-state changes per PR for the ticker.
	for _, p := range s.PRs {
		old, had := prevPR[p.Number]
		if !had || first {
			continue
		}
		pa, fa, ra, ta := p.CheckCounts()
		pb, fb, rb, _ := old.CheckCounts()
		if ra == 0 && rb > 0 && ta > 0 && (pa != pb || fa != fb) {
			glyph := "✓"
			if fa > 0 {
				glyph = "✗"
			}
			m.pushTicker(tickerItem{TS: time.Now(), Text: fmt.Sprintf("#%d checks %s %d/%d", p.Number, glyph, pa, ta), Bad: fa > 0})
		}
	}
	cmds = append(cmds, m.afterSync())
	return tea.Batch(cmds...)
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// afterSync handles "open draft PR on first push".
func (m *Model) afterSync() tea.Cmd {
	if m.ghc == nil || !m.ghSynced {
		return nil
	}
	var cmds []tea.Cmd
	for _, w := range m.git.WTs {
		l := m.st.Launches[w.Path]
		if l == nil || !l.DraftOnPush || w.Branch == "" || m.st.DraftsMade[w.Branch] || w.Status.Upstream == "" {
			continue
		}
		if m.prFor(w.Branch) != nil {
			m.st.DraftsMade[w.Branch] = true
			continue
		}
		m.st.DraftsMade[w.Branch] = true
		m.st.save()
		cmds = append(cmds, m.createPR(w.Branch, w.Path, true))
	}
	return tea.Batch(cmds...)
}

func (m *Model) createPR(branch, path string, auto bool) tea.Cmd {
	c, base := m.ghc, m.git.Base
	draft := m.cfg.GitHub.NewPR != "ready"
	return func() tea.Msg {
		title := branch
		if cs := gitLogSubject(path); cs != "" {
			title = cs
		}
		body := "Opened by deckhand."
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		n, err := c.CreatePR(ctx, branch, base, title, body, draft)
		if err != nil {
			return doneMsg{err: fmt.Errorf("open PR for %s: %w", branch, err)}
		}
		kind := "PR"
		if draft {
			kind = "draft PR"
		}
		return doneMsg{text: fmt.Sprintf("opened %s #%d for %s", kind, n, branch), refresh: true}
	}
}

// afterMerge applies the "after PR merges" setting.
func (m *Model) afterMerge(p gh.PR, path string) tea.Cmd {
	switch m.cfg.Worktrees.AfterMerge {
	case "remove":
		if s := m.sessionFor(path); s != nil && s.live() {
			m.setFlash(fmt.Sprintf("#%d merged · %s kept: an agent is still live there", p.Number, p.Branch), false)
			return nil
		}
		return m.removeWorktree(path, p.Branch)
	case "ask":
		m.ov = confirmOverlay(fmt.Sprintf("#%d merged", p.Number),
			fmt.Sprintf("Remove worktree %s and delete branch %s?", config.Tilde(path), p.Branch),
			func(m *Model) tea.Cmd { return m.removeWorktree(path, p.Branch) })
	}
	return nil
}
