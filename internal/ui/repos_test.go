package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/gh"
	"deckhand/internal/git"
	"deckhand/internal/theme"
)

// addWebRepo adds a second repository with one worktree whose agent is
// waiting on the user.
func addWebRepo(t *testing.T, m *Model) *repoState {
	t.Helper()
	r := m.addRepo(git.Repo{Root: "/w/web", Name: "web", Remote: "origin"}, true)
	r.slug = "acme/web"
	r.git = GitSnap{At: time.Now(), Base: "main", BaseRef: "origin/main", BaseShort: "1234567",
		WTs: []WT{
			{Worktree: git.Worktree{Path: "/w/web", Branch: "main"}, IsMain: true},
			{Worktree: git.Worktree{Path: "/wt/web-feat-login", Branch: "feat/login"}, Changed: []string{"src/auth/pkce.ts"}},
		}}
	r.ghc = &gh.Client{Owner: "acme", Name: "web", Host: "github.com"}
	r.gh = gh.Snapshot{Viewer: "me", PRs: []gh.PR{{Number: 412, Title: "Login page", Branch: "feat/login", Base: "main", State: "OPEN", Updated: time.Now()}}}
	stamp(r)
	s := m.newSession("claude-code:web1", "web1", "claude-code", "/wt/web-feat-login", time.Now().Add(-time.Minute))
	m.applyEvent(s, event.Event{TS: time.Now(), Kind: event.Wait, Detail: "Claude needs your permission to use Bash"}, true)
	return r
}

func TestBridgeWatchesEveryRepository(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	addWebRepo(t, m)
	if got := len(m.allWTs()); got != 6 {
		t.Fatalf("allWTs = %d, want 6 (4 payments-api + 2 web)", got)
	}
	out := checkFrame(t, m, "two repos")
	for _, want := range []string{"WORKTREES (6) · 2 repos", "web feat/login", "payments-api feat/oauth-pkce", "▸ ▎payments-api ▎web", "◈ 2 waiting on you"} {
		if !strings.Contains(out, want) {
			t.Errorf("Bridge is missing %q", want)
		}
	}
	// Waiting lanes of either repository come first.
	ls := m.lanes()
	if m.laneState(ls[0]) != "wait" || m.laneState(ls[1]) != "wait" {
		t.Errorf("first lanes are %s, %s; want both waiting", m.laneState(ls[0]), m.laneState(ls[1]))
	}
	// PR #412 exists in both repositories: each lane finds its own.
	for _, w := range m.allWTs() {
		if w.Branch == "feat/login" {
			if p := m.prFor(w); p == nil || p.Title != "Login page" {
				t.Errorf("web lane PR = %+v, want web's #412", p)
			}
		}
		if w.Branch == "feat/oauth-pkce" {
			if p := m.prFor(w); p == nil || p.Title != "Add PKCE to OAuth authorize flow" {
				t.Errorf("payments lane PR = %+v, want payments-api's #412", p)
			}
		}
	}
	// The conflict radar never compares files across repositories.
	for _, w := range m.allWTs() {
		if w.Branch == "feat/oauth-pkce" {
			for _, r := range m.radar(w) {
				for _, sg := range r.S {
					if strings.Contains(sg.T, "feat/login") {
						t.Errorf("radar matched a worktree of another repository: %q", sg.T)
					}
				}
			}
		}
	}
	// Sorting by repo groups the lanes.
	m.sortBy = "repo"
	var order []string
	for _, w := range m.lanes() {
		order = append(order, w.R.repo.Name)
	}
	if strings.Join(order, ",") != "payments-api,payments-api,payments-api,payments-api,web,web" {
		t.Errorf("repo sort = %v", order)
	}
	// Other screens render with both.
	for _, sc := range []screen{scrAgents, scrPRs, scrCI} {
		m.scr = sc
		checkFrame(t, m, "two repos screen")
	}
	m.scr = scrPRs
	if out := checkFrame(t, m, "prs"); !strings.Contains(out, "web · Login page") {
		t.Errorf("PRs screen does not name the repository of web's PR")
	}
}

func TestNewWorktreeChoosesTheRepository(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	addWebRepo(t, m)
	m.sel = 0
	m.openNewWT("feat/x")
	first := m.nw.repo
	out := checkFrame(t, m, "new")
	if !strings.Contains(out, "‹ "+first.label()+" ›") || !strings.Contains(out, "of 2 · ←→ change") {
		t.Fatalf("repository field missing:\n%s", out)
	}
	m.nw.focus = fRepo
	m.onKey(keyMsg("right"))
	if m.nw.repo == first {
		t.Fatal("→ on the repository field did not change the repository")
	}
	p := m.plan()
	if !strings.Contains(p.path, "/"+m.nw.repo.repo.Name+"/") {
		t.Errorf("path %s does not follow the chosen repository %s", p.path, m.nw.repo.repo.Name)
	}
	if p.baseRef != m.nw.repo.repo.BaseRef(m.nw.repo.git.Base) {
		t.Errorf("base ref %s is not the chosen repository's", p.baseRef)
	}
	m.onKey(keyMsg("left"))
	if m.nw.repo != first {
		t.Error("← did not go back")
	}
	// A branch checked out in one repository is free in another.
	m.nw.branch.SetValue("feat/login")
	m.nwSetRepo(m.repoByRoot("/w/web"))
	if st := m.branchStatus(); !strings.Contains(st.msg, "checked out") {
		t.Errorf("feat/login is checked out in web: %q", st.msg)
	}
	m.nwSetRepo(m.repoByRoot("/w/payments-api"))
	if st := m.branchStatus(); strings.Contains(st.msg, "checked out") {
		t.Errorf("feat/login is not checked out in payments-api: %q", st.msg)
	}
}

func gitInit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git unavailable: %v %s", err, out)
		}
	}
	real, _ := filepath.EvalSymlinks(dir)
	return real
}

func TestOnboardSavesAndRemoveForgets(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	dir := gitInit(t)
	if err := os.MkdirAll(filepath.Join(dir, "src", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.onKey(keyMsg("a"))
	if m.ov == nil || !m.ov.paths {
		t.Fatal("a did not open the onboarding prompt")
	}
	checkFrame(t, m, "onboard prompt")
	m.ov.input.SetValue(filepath.Join(dir, "src", "deep")) // any folder inside works
	m.onKey(tea.KeyMsg{Type: tea.KeyEnter})
	r := m.repoByRoot(dir)
	if r == nil || !r.onboarded {
		t.Fatalf("repository %s not onboarded (flash %q)", dir, m.flash)
	}
	saved, err := config.Load("")
	if err != nil || !saved.HasRepo(dir) {
		t.Fatalf("onboarded repo not saved to settings: %v %v", saved.Repos, err)
	}
	// O lists it; d then y removes it from the Bridge and the settings.
	m.onKey(keyMsg("O"))
	if m.ov == nil || m.ov.kind != ovRepos {
		t.Fatal("O did not open the repositories list")
	}
	out := checkFrame(t, m, "repos list")
	if !strings.Contains(out, config.Tilde(dir)) {
		t.Errorf("repositories list does not show %s", dir)
	}
	m.ov.sel = m.repoIndex(r)
	m.onKey(keyMsg("d"))
	m.onKey(keyMsg("y"))
	if m.repoByRoot(dir) != nil {
		t.Error("removed repository is still watched")
	}
	if saved, _ := config.Load(""); saved.HasRepo(dir) {
		t.Error("removed repository is still in the settings")
	}
	// Not a repository: a clear error, nothing saved.
	if _, err := m.onboard(t.TempDir()); err == nil {
		t.Error("onboarding a plain folder should fail")
	}
}

func TestAgentInUnknownRepositoryIsDiscovered(t *testing.T) {
	m := fixture(t)
	dir := gitInit(t)
	ev := event.Event{TS: time.Now(), Kind: event.Session, State: event.StateStart, Provider: "claude-code", Session: "abc123", Cwd: dir, Detail: "session started"}
	cmd := m.ingest(ev, nil)
	if cmd == nil {
		t.Fatal("an event from an unknown repository should look it up")
	}
	m.Update(cmd())
	r := m.repoByRoot(dir)
	if r == nil {
		t.Fatal("repository of the agent was not added")
	}
	if r.onboarded {
		t.Error("a repository found through an agent is not onboarded until the user keeps it")
	}
	// Its first snapshot replays the held event: the session appears.
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, nil))
	s := m.sessions["claude-code:abc123"]
	if s == nil || s.Worktree != dir || s.State != stIdle {
		t.Fatalf("session after replay = %+v", s)
	}
	// k keeps it.
	m.openRepos()
	m.ov.sel = m.repoIndex(r)
	m.onKey(keyMsg("k"))
	if !r.onboarded || !m.cfg.HasRepo(dir) {
		t.Error("k did not onboard the discovered repository")
	}
}

func TestCompleteDir(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"alpha", "alpine", "beta", ".hidden"} {
		_ = os.Mkdir(filepath.Join(dir, d), 0o755)
	}
	_ = os.WriteFile(filepath.Join(dir, "alfile"), nil, 0o644)
	if v, _ := completeDir(dir + "/b"); v != dir+"/beta/" {
		t.Errorf("single match = %q", v)
	}
	v, hint := completeDir(dir + "/a")
	if v != dir+"/alp" || hint != "alpha  alpine" {
		t.Errorf("common prefix = %q, %q", v, hint)
	}
	if _, hint := completeDir(dir + "/z"); hint != "no folder matches" {
		t.Errorf("no match hint = %q", hint)
	}
}

func TestNoRepositoriesYet(t *testing.T) {
	t.Setenv("DECKHAND_HOME", t.TempDir())
	t.Setenv("DECKHAND_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	m := New(Options{Config: config.Default()})
	m.w, m.h = 130, 40
	for _, sc := range []screen{scrBridge, scrAgents, scrPRs, scrCI} {
		m.scr = sc
		checkFrame(t, m, "empty")
	}
	m.scr = scrBridge
	out := checkFrame(t, m, "empty bridge")
	if !strings.Contains(out, "No repositories yet.") || !strings.Contains(out, "no repositories · a to onboard one") {
		t.Errorf("empty Bridge does not explain onboarding:\n%s", out)
	}
	// n without a repository asks for one instead of opening an empty form.
	m.onKey(keyMsg("n"))
	if m.nw != nil || m.ov == nil || !m.ov.paths {
		t.Error("n with no repositories should open the onboarding prompt")
	}
	checkFrame(t, m, "empty onboard")
}

func gitInitAt(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Skipf("git unavailable: %v %s", err, out)
		}
	}
}

func TestBrowserListsAndOnboardsRepositories(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	base, _ := filepath.EvalSymlinks(t.TempDir())
	gitInitAt(t, filepath.Join(base, "api"))
	gitInitAt(t, filepath.Join(base, "web"))
	if out, err := exec.Command("git", "-C", filepath.Join(base, "web"), "worktree", "add", "-q", "-b", "feat/x", filepath.Join(base, "web-x")).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v %s", err, out)
	}
	gitInitAt(t, filepath.Join(base, "clients", "acme"))
	_ = os.MkdirAll(filepath.Join(base, "notes"), 0o755)
	_ = os.MkdirAll(filepath.Join(base, ".cache"), 0o755)

	m.cfg.ReposDir = base
	m.onKey(keyMsg("b"))
	if m.ov == nil || m.ov.kind != ovBrowse {
		t.Fatal("b did not open the browser")
	}
	br := m.ov.br
	var got []string
	for _, e := range br.entries {
		got = append(got, fmt.Sprintf("%s:%d:%d", e.name, e.kind, e.inside))
	}
	// repos and worktrees first, then folders with repos, then the rest; no hidden
	want := "api:0:0,web:0:0,web-x:1:0,clients:2:1,notes:2:0"
	if strings.Join(got, ",") != want {
		t.Fatalf("entries = %s, want %s", strings.Join(got, ","), want)
	}
	if br.entries[2].root != filepath.Join(base, "web") || br.entries[2].branch != "feat/x" {
		t.Errorf("worktree entry = %+v", br.entries[2])
	}
	out := checkFrame(t, m, "browser")
	for _, w := range []string{"REPOSITORIES IN A FOLDER", "2 repositories · 0 onboarded", "○ api", "worktree of web", "▸ clients/", "1 repository inside"} {
		if !strings.Contains(out, w) {
			t.Errorf("browser is missing %q", w)
		}
	}
	// space onboards the selected repository; again removes it.
	m.onKey(keyMsg(" "))
	if !m.cfg.HasRepo(filepath.Join(base, "api")) || m.repoByRoot(filepath.Join(base, "api")) == nil {
		t.Fatal("space did not onboard api")
	}
	if !strings.Contains(checkFrame(t, m, "browser"), "✓ api") {
		t.Error("onboarded api is not marked ✓")
	}
	m.onKey(keyMsg(" "))
	if m.cfg.HasRepo(filepath.Join(base, "api")) {
		t.Error("second space did not remove api")
	}
	// space on a worktree onboards its repository.
	br.sel = 2
	m.onKey(keyMsg(" "))
	if !m.cfg.HasRepo(filepath.Join(base, "web")) {
		t.Error("onboarding a worktree should onboard its repository")
	}
	// → opens a folder, ← comes back with the folder selected.
	br.sel = 3
	m.onKey(keyMsg("right"))
	if br.dir != filepath.Join(base, "clients") || len(br.entries) != 1 {
		t.Fatalf("→ did not open clients: %s %v", br.dir, br.entries)
	}
	m.onKey(keyMsg("left"))
	if br.dir != base || br.entries[br.sel].name != "clients" {
		t.Errorf("← went to %s, selected %d", br.dir, br.sel)
	}
	// A onboards everything here.
	m.onKey(keyMsg("A"))
	for _, n := range []string{"api", "web"} {
		if !m.cfg.HasRepo(filepath.Join(base, n)) {
			t.Errorf("A did not onboard %s", n)
		}
	}
	// esc closes and remembers the folder.
	m.onKey(keyMsg("esc"))
	if m.ov != nil {
		t.Error("esc did not close the browser")
	}
	if saved, _ := config.Load(""); config.ExpandHome(saved.ReposDir) != base {
		t.Errorf("repos_dir saved as %q, want %s", saved.ReposDir, base)
	}
}

func TestPopupBlursTheScreenBehind(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	plain := checkFrame(t, m, "plain")
	if !strings.Contains(plain, "feat/oauth-pkce") {
		t.Fatal("fixture lane missing")
	}
	m.ov = textOverlay("HELP", "short", false)
	m.ov.kind = ovConfirm
	m.ov.lines = []string{"sure?"}
	out := checkFrame(t, m, "confirm over bridge")
	if !strings.Contains(out, "sure?") {
		t.Fatal("pop-up missing")
	}
	// The lane is still drawn behind (blurred), but it is no longer clickable.
	if !strings.Contains(out, "WORKTREES") {
		t.Error("the screen behind the pop-up should stay visible, blurred")
	}
	for _, z := range m.zones {
		if strings.HasPrefix(z.id, "wt:") {
			t.Errorf("zone %s from behind the pop-up is still clickable", z.id)
		}
	}
	m.ov = nil
	m.openNewWT("feat/y")
	out = checkFrame(t, m, "new worktree over bridge")
	if !strings.Contains(out, "NEW WORKTREE") || !strings.Contains(out, "WORKTREES") {
		t.Error("New worktree should float over the blurred Bridge")
	}
	for _, z := range m.zones {
		if strings.HasPrefix(z.id, "wt:") {
			t.Errorf("lane zone %s is clickable behind the New worktree form", z.id)
		}
	}
}

func TestRepositoriesGetDistinctColors(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	web := addWebRepo(t, m)
	pay := m.repoByRoot("/w/payments-api")
	for _, th := range theme.Names {
		m.setTheme(th)
		cs := m.th.RepoColors()
		if len(cs) < 2 {
			t.Errorf("%s: only %d repository colors", th, len(cs))
		}
		status := map[string]bool{m.th.Hex(theme.OK): true, m.th.Hex(theme.Err): true, m.th.Hex(theme.Warn): true}
		for _, c := range cs {
			if status[m.th.Hex(c)] {
				t.Errorf("%s: repository color %s is a status color", th, m.th.Hex(c))
			}
		}
		if m.th.Hex(m.repoTok(web)) == m.th.Hex(m.repoTok(pay)) {
			t.Errorf("%s: both repositories share %s", th, m.th.Hex(m.repoTok(web)))
		}
		for _, sc := range []screen{scrBridge, scrAgents, scrPRs, scrCI} {
			m.scr = sc
			checkFrame(t, m, th+" colored")
		}
	}
	m.scr = scrBridge
	out := checkFrame(t, m, "header")
	if !strings.Contains(out, "▸ ▎payments-api ▎web") {
		t.Errorf("header key missing:\n%s", strings.SplitN(out, "\n", 2)[0])
	}
	if !strings.Contains(out, "│ ▎") {
		t.Error("lanes have no repository bar")
	}
}
