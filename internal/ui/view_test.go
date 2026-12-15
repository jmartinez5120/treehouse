package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// fixture builds a model with sample data like the mockups'.
func fixture(t *testing.T) *Model {
	t.Helper()
	t.Setenv("TH_HOME", t.TempDir())
	// Keys like t save settings; never let a test write the real config.
	t.Setenv("TH_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	repo := git.Repo{Root: "/w/payments-api", Name: "payments-api", Remote: "origin"}
	m := New(Options{Repo: &repo, Config: config.Default()})
	r := m.repos[0]
	r.slug = "acme/payments-api"
	now := time.Now()
	r.git = GitSnap{At: now, Base: "main", BaseRef: "origin/main", BaseShort: "8f3c2a1", Fetched: now.Add(-14 * time.Second),
		BaseToday: []git.Commit{{Hash: "aaa", Subject: "Add idempotency keys (#406)", When: now}, {Hash: "bbb", Subject: "Retry webhooks (#405)", When: now}}}
	add := func(path, branch string, main bool, ahead, behind int, files []git.FileStatus, changed []string) {
		r.git.WTs = append(r.git.WTs, WT{Worktree: git.Worktree{Path: path, Branch: branch}, IsMain: main, Ahead: ahead, Behind: behind,
			Status: git.Status{Files: files, Upstream: "origin/" + branch, OID: "a41c9e2"}, Changed: changed, LastPush: now.Add(-6 * time.Minute)})
	}
	add("/w/payments-api", "main", true, 0, 0, nil, nil)
	add("/wt/feat-oauth-pkce", "feat/oauth-pkce", false, 3, 0, []git.FileStatus{{Code: "M", Path: "src/auth/pkce.ts"}, {Code: "M", Path: "src/auth/oauth.controller.ts"}, {Code: "?", Path: "migrations/0042_pkce_verifier.sql"}}, []string{"src/auth/pkce.ts", "src/middleware/auth.ts"})
	add("/wt/fix-rate-limit-race", "fix/rate-limit-race", false, 5, 2, nil, []string{"src/limiter/bucket.ts", "src/middleware/auth.ts"})
	add("/wt/chore-deps-bump", "chore/deps-bump", false, 1, 2, nil, []string{"package.json", "pnpm-lock.yaml"})
	r.git.WTs[3].Conflict = &git.Conflict{Files: []git.ConflictFile{{Path: "package.json", Hunks: 1, Preview: []string{`  "dependencies": {`, "<<<<<<< HEAD", `    "zod": "^3.24.1",`, "=======", `    "zod": "^3.23.8",`, ">>>>>>> origin/main"}}, {Path: "pnpm-lock.yaml", Hunks: 37}}}
	r.git.WTs[3].BaseMoved = []git.Commit{{Hash: "bbb", Subject: "retry webhooks with backoff (#405)"}, {Hash: "aaa", Subject: "idempotency keys (#406)"}}
	r.git.WTs[3].BaseChanged = []string{"package.json"}

	s1 := m.newSession("claude-code:7f2c91e", "7f2c91e", "claude-code", "/wt/feat-oauth-pkce", now.Add(-12*time.Minute))
	s1.Model, s1.In, s1.Out, s1.Fresh, s1.CtxTokens = "claude-opus-5-5", 182000, 21000, 182000, 610000
	s1.applyPrice(m.cfg)
	for i, ev := range []event.Event{
		{Kind: event.Read, Detail: "src/auth/pkce.ts"},
		{Kind: event.Think, Detail: "store code_verifier in session; S256 challenge on /authorize"},
		{Kind: event.Edit, Detail: "src/auth/pkce.ts", Added: 42, Removed: 3},
		{Kind: event.Bash, Detail: "pnpm test auth → 31 passed, 2 failed", Failed: true},
		{Kind: event.Bash, Detail: "pnpm test auth → 33 passed"},
		{Kind: event.Write, Detail: "migrations/0042_pkce_verifier.sql", Added: 14},
	} {
		ev.TS = now.Add(time.Duration(i-10) * time.Minute)
		s1.addLog(ev)
	}
	s1.State = stRunning
	s2 := m.newSession("codex:3c81", "3c81aaaa", "codex", "/wt/fix-rate-limit-race", now.Add(-31*time.Minute))
	s2.State, s2.Now = stRunning, "edit src/middleware/auth.ts"
	s2.addLog(event.Event{TS: now, Kind: event.Edit, Detail: "src/middleware/auth.ts", Added: 4, Removed: 1, File: "src/middleware/auth.ts"})
	s3 := m.newSession("claude-code:dead", "deadbeef", "claude-code", "/wt/chore-deps-bump", now.Add(-50*time.Minute))
	s3.State, s3.Reason, s3.Ended = stError, "context limit reached", now.Add(-41*time.Minute)

	// s1 is waiting on the user: Claude asked for permission in its terminal
	m.applyEvent(s1, event.Event{TS: now.Add(-131 * time.Second), Kind: event.Wait, Detail: "Claude needs your permission to use Bash"}, true)

	r.ghc = &gh.Client{Owner: "acme", Name: "payments-api", Host: "github.com"}
	r.ghErr = ""
	r.gh = gh.Snapshot{At: now.Add(-14 * time.Second), Viewer: "me",
		PRs: []gh.PR{
			{Number: 412, Title: "Add PKCE to OAuth authorize flow", Branch: "feat/oauth-pkce", Base: "main", State: "OPEN", Draft: true, Mergeable: "MERGEABLE",
				Checks: []gh.Check{{Name: "lint", Status: "COMPLETED", Conclusion: "SUCCESS"}, {Name: "unit", Status: "COMPLETED", Conclusion: "SUCCESS"}, {Name: "integration", Status: "IN_PROGRESS", Started: now.Add(-3 * time.Minute)}}},
			{Number: 409, Title: "Fix race in token-bucket limiter", Branch: "fix/rate-limit-race", Base: "main", State: "OPEN", ReviewDecision: "APPROVED", Approvals: 1, ApprovedBy: []string{"@mlee"}, MergeState: "BEHIND"},
			{Number: 407, Title: "Bump pnpm, zod and pino", Branch: "chore/deps-bump", Base: "main", State: "OPEN", Mergeable: "CONFLICTING", Requested: []string{"@mlee"}, RequestedAt: now.Add(-8 * time.Minute)},
		},
		Runs: []gh.Run{
			{ID: 1, Number: 1842, File: "ci.yml", Branch: "feat/oauth-pkce", Event: "push", Status: "in_progress", SHA: "a41c9e2aaa", Created: now.Add(-3 * time.Minute), Started: now.Add(-3 * time.Minute)},
			{ID: 2, Number: 1838, File: "ci.yml", Branch: "chore/deps-bump", Event: "push", Status: "completed", Conclusion: "failure", SHA: "c9f0e44aaa", Created: now.Add(-30 * time.Minute), Started: now.Add(-30 * time.Minute), Updated: now.Add(-24 * time.Minute), PRs: []int{407}},
		},
		Feed: []gh.FeedItem{{When: now, Text: "#409 2 commits pushed (codex)"}, {When: now, Text: "#409 approved by @mlee"}},
		Rate: gh.RateLimit{Limit: 5000, Remaining: 4812, Reset: now.Add(30 * time.Minute)},
	}
	m.jobs[1] = []gh.Job{
		{ID: 11, Name: "lint", Status: "completed", Conclusion: "success", Started: now.Add(-3 * time.Minute), Completed: now.Add(-150 * time.Second)},
		{ID: 12, Name: "integration", Status: "in_progress", Started: now.Add(-2 * time.Minute), Steps: []gh.Step{{Name: "Set up job", Status: "completed", Conclusion: "success", Started: now.Add(-2 * time.Minute), Completed: now.Add(-110 * time.Second)}, {Name: "pnpm test:integration", Status: "in_progress", Started: now.Add(-100 * time.Second)}, {Name: "Upload coverage", Status: "queued"}}},
		{ID: 13, Name: "deploy-preview", Status: "queued"},
	}
	m.jobs[2] = []gh.Job{{ID: 21, Name: "integration", Status: "completed", Conclusion: "failure", Steps: []gh.Step{{Name: "pnpm test:integration", Status: "completed", Conclusion: "failure"}}}}
	m.failures[21] = &gh.Failure{Job: "integration", Step: "pnpm test:integration", ExitCode: "1", Lines: []string{"FAIL test/integration/outbox/relay.spec.ts", "  ● relay › publishes pending rows in order"}, Summary: "Tests: 3 failed, 41 passed, 44 total", Full: "a\nb"}
	stamp(r)
	m.sel = 0
	return m
}

// stamp links a hand-built repository snapshot the way onGit/onGH do.
func stamp(r *repoState) {
	for i := range r.git.WTs {
		r.git.WTs[i].R = r
	}
	for i := range r.gh.PRs {
		r.gh.PRs[i].Root = r.root()
	}
	for i := range r.gh.Runs {
		r.gh.Runs[i].Root = r.root()
	}
	r.ghSynced = true
}

func checkFrame(t *testing.T, m *Model, name string) string {
	t.Helper()
	out := m.View()
	lines := strings.Split(out, "\n")
	if len(lines) != m.h {
		t.Errorf("%s: %d lines, want %d", name, len(lines), m.h)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != m.w {
			t.Errorf("%s: line %d is %d wide, want %d: %q", name, i, w, m.w, ansi.Strip(l))
			break
		}
	}
	return ansi.Strip(out)
}

func TestScreensFillTheTerminal(t *testing.T) {
	m := fixture(t)
	for _, size := range [][2]int{{184, 45}, {130, 40}, {90, 30}} {
		m.w, m.h = size[0], size[1]
		for _, th := range theme.Names {
			m.setTheme(th)
			for _, sc := range []screen{scrBridge, scrAgents, scrPRs, scrCI} {
				m.scr = sc
				checkFrame(t, m, fmt.Sprintf("%dx%d/%s/screen%d", size[0], size[1], th, sc))
			}
		}
		m.scr = scrBridge
		m.openNewWT("feat/refund-webhooks")
		checkFrame(t, m, fmt.Sprintf("%dx%d/new", size[0], size[1]))
		m.nw.auto = true
		checkFrame(t, m, fmt.Sprintf("%dx%d/new-auto", size[0], size[1]))
		m.nw = nil
		m.openSettings()
		checkFrame(t, m, fmt.Sprintf("%dx%d/settings", size[0], size[1]))
		m.set, m.scr = nil, scrBridge
		m.ov = textOverlay("HELP", helpText, false)
		checkFrame(t, m, fmt.Sprintf("%dx%d/help", size[0], size[1]))
		m.ov = nil
	}
	m.repos[0].ghc = nil // the disconnected screens too
	for _, sc := range []screen{scrBridge, scrPRs, scrCI} {
		m.scr = sc
		checkFrame(t, m, fmt.Sprintf("disconnected/screen%d", sc))
	}
}

// TestDump writes plain-text screens to $TH_DUMP for eyeballing.
func TestDump(t *testing.T) {
	dir := os.Getenv("TH_DUMP")
	if dir == "" {
		t.Skip("set TH_DUMP to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := fixture(t)
	m.w, m.h = 184, 45
	for name, sc := range map[string]screen{"bridge": scrBridge, "agents": scrAgents, "prs": scrPRs, "ci": scrCI} {
		m.scr = sc
		os.WriteFile(dir+"/"+name+".txt", []byte(m.View()), 0o644)
		os.WriteFile(dir+"/"+name+".plain.txt", []byte(ansi.Strip(m.View())), 0o644)
	}
	m.scr = scrBridge
	m.openNewWT("feat/refund-webhooks")
	os.WriteFile(dir+"/new.plain.txt", []byte(ansi.Strip(m.View())), 0o644)
	m.nw = nil
	m.openSettings()
	os.WriteFile(dir+"/settings.plain.txt", []byte(ansi.Strip(m.View())), 0o644)
	os.WriteFile(dir+"/settings.txt", []byte(m.View()), 0o644)
}

// A burst of runes in one read must act like the same keys pressed one by one.
func TestRuneBurstSplitsIntoKeys(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	start := m.th.Name
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("tt")})
	want := theme.Next(theme.Next(start))
	if m.th.Name != want {
		t.Fatalf("theme after burst \"tt\" = %s, want %s", m.th.Name, want)
	}
}

// Text with line breaks (a pasted heredoc in a notice, a multi-line command in
// the agent log) must not make the frame taller: the terminal would scroll and
// the header would vanish.
func TestMultilineTextKeepsFrameHeight(t *testing.T) {
	m := fixture(t)
	m.setFlash("ran: cat > x.py <<'EOF'\nimport re, sys\ndef edit(p):\n\tpass\nEOF", false)
	s := m.selectedAgent()
	if w := m.selectedWT(); w != nil {
		s = m.sessionFor(w.Path)
	}
	s.addLog(event.Event{TS: time.Now(), Kind: event.Bash, Detail: "python3 - <<'EOF'\nprint(1)\nEOF → ok"})
	for _, size := range [][2]int{{199, 64}, {184, 45}, {110, 34}} {
		m.w, m.h = size[0], size[1]
		for _, sc := range []screen{scrBridge, scrAgents} {
			m.scr = sc
			checkFrame(t, m, fmt.Sprintf("%dx%d/screen%d", size[0], size[1], sc))
		}
	}
}

// The full permission round-trip as Claude's hooks report it: Treehouse only
// follows along, from idle through working and waiting back to idle.
func TestStatesFollowPermissionRoundTrip(t *testing.T) {
	m := fixture(t)
	path := m.repos[0].git.WTs[1].Path
	send := func(ev event.Event) string {
		ev.Cwd, ev.Provider, ev.Session, ev.TS = path, "claude-code", "rt-1", time.Now()
		m.ingest(ev, nil)
		for _, s := range m.sessions {
			if s.ID == "rt-1" {
				return s.State
			}
		}
		return "none"
	}
	steps := []struct {
		name string
		ev   event.Event
		want string
	}{
		{"session start", event.Event{Kind: event.Session, State: event.StateStart, Detail: "session startup"}, stIdle},
		{"prompt", event.Event{Kind: event.Prompt, Detail: "push it"}, stRunning},
		{"tool starts", event.Event{Kind: event.Hook, Hook: "PreToolUse", Tool: "Bash", Detail: "git push --force"}, stRunning},
		{"claude asks permission", event.Event{Kind: event.Wait, Detail: "Claude needs your permission to use Bash"}, stWait},
		{"tool ran", event.Event{Kind: event.Bash, Detail: "git push --force → done"}, stRunning},
		{"turn over", event.Event{Kind: event.Session, State: event.StateIdle, Detail: "turn finished"}, stIdle},
		{"idle reminder", event.Event{Kind: event.Wait, Detail: "Claude is waiting for your input"}, stIdle},
	}
	for _, st := range steps {
		if got := send(st.ev); got != st.want {
			t.Fatalf("%s: state %q, want %q", st.name, got, st.want)
		}
	}
}

// An agent running in the base checkout shows its state in the lane, so every
// running agent can be watched from the worktree list.
func TestBaseLaneShowsAgentState(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	var base *WT
	for i := range m.repos[0].git.WTs {
		if m.repos[0].git.WTs[i].IsMain {
			base = &m.repos[0].git.WTs[i]
		}
	}
	if !strings.Contains(ansi.Strip(m.View()), "BASE") {
		t.Fatal("base lane without an agent should say BASE")
	}
	s := m.newSession("claude-code:base1", "base1", "claude-code", base.Path, time.Now().Add(-5*time.Minute))
	for _, c := range []struct{ state, badge string }{{stRunning, "● WORKING"}, {stWait, "◈ WAITING"}, {stIdle, "○ IDLE"}} {
		s.State = c.state
		var lane string
		for _, l := range strings.Split(ansi.Strip(m.View()), "\n") {
			if strings.Contains(l, " "+base.Branch+" ") && strings.Contains(l, "base · ") {
				lane = l
			}
		}
		if !strings.Contains(lane, c.badge) {
			t.Fatalf("state %s: base lane %q lacks %q", c.state, lane, c.badge)
		}
	}
}
