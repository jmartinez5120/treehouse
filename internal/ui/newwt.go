package ui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/theme"
	"github.com/jmartinez5120/treehouse/internal/wtheme"
)

type nwField int

const (
	fRepo nwField = iota
	fBase
	fBranch
	fPath
	fProvider
	fAuto
	fTask
	fSetup0
	fSetup1
	fSetup2
	fTheme // the new worktree's terminal theme
)

var providers = []struct{ id, label string }{{"claude-code", "Claude Code"}, {"codex", "Codex"}, {"shell", "none, shell only"}}

type setupItem struct {
	label string
	cmd   string // shell command run before the agent ("" = handled in Go)
	on    bool
	ok    bool // available
}

type newWT struct {
	focus      nwField
	repo       *repoState // where the worktree is created
	bases      []string
	baseIdx    int
	branch     textinput.Model
	path       textinput.Model
	root       string // shown as a fixed prefix
	pathEdited bool
	provider   int
	auto       bool
	task       textarea.Model
	setup      [3]setupItem
	envFiles   []string
	err        string
	// branch check cache: git is not run on every frame
	checked string
	check   branchStatus
	pick    *repoPick // the repository list, while open
	theme   string    // its terminal theme (wtheme)
}

// repoPick is the New worktree form's repository list.
type repoPick struct {
	sel    int    // index into the filtered list
	filter string // typed to narrow it down
	scroll int
}

type branchStatus struct {
	msg           string
	tok           theme.Tok
	ok            bool
	local, remote bool
}

// openNewWT opens the New worktree form on the repository the user is
// looking at (the selected lane's); the repository field changes it.
func (m *Model) openNewWT(branch string) {
	r := m.curRepo()
	if r == nil {
		m.openAdd()
		m.setFlash("add a repository first: worktrees are created in one", true)
		return
	}
	nw := &newWT{repo: r, theme: wtheme.Pick(m.themeUse()).Name}
	mk := func() textinput.Model {
		t := textinput.New()
		t.Prompt = ""
		t.CharLimit = 300
		t.TextStyle = m.r.style(theme.FG, theme.BG, false, false)
		t.PlaceholderStyle = m.r.style(theme.Dim, theme.BG, false, false)
		t.Cursor.Style = m.r.style(theme.BG, theme.FG, false, false)
		t.Cursor.TextStyle = m.r.style(theme.FG, theme.BG, false, false)
		return t
	}
	nw.branch = mk()
	if branch == "" {
		branch = r.cfg.Worktrees.BranchPrefix
	}
	nw.branch.SetValue(branch)
	nw.branch.CursorEnd()
	nw.branch.TextStyle = m.r.style(theme.WT, theme.BG, false, false)
	nw.path = mk()
	nw.task = textarea.New()
	nw.task.Placeholder = "leave blank to open " + providerLabel(r.cfg.Agents.DefaultProvider) + " interactively"
	nw.task.ShowLineNumbers = false
	nw.task.Prompt = ""
	nw.task.CharLimit = 8000
	nw.task.SetHeight(3)
	st := textarea.Style{
		Base:        m.r.style(theme.FG, theme.BG, false, false),
		Text:        m.r.style(theme.FG, theme.BG, false, false),
		CursorLine:  m.r.style(theme.FG, theme.BG, false, false),
		Placeholder: m.r.style(theme.Dim, theme.BG, false, false),
		EndOfBuffer: m.r.style(theme.BG, theme.BG, false, false),
		Prompt:      m.r.style(theme.FG, theme.BG, false, false),
	}
	nw.task.FocusedStyle, nw.task.BlurredStyle = st, st
	nw.task.Cursor.Style = m.r.style(theme.BG, theme.FG, false, false)
	for i, p := range providers {
		if p.id == r.cfg.Agents.DefaultProvider {
			nw.provider = i
		}
	}
	nw.focus = fBranch
	m.nw = nw
	m.nwSetRepo(r)
	m.nwFocus()
}

// nwSetRepo points the form at repository r: its bases, worktree root and
// template, setup script, .env files and GitHub connection all differ.
func (m *Model) nwSetRepo(r *repoState) {
	nw := m.nw
	nw.repo = r
	base := r.git.Base
	nw.bases, nw.baseIdx = []string{base}, 0
	for _, b := range r.git.Branches {
		if b != base && len(nw.bases) < 12 {
			nw.bases = append(nw.bases, b)
		}
	}
	nw.root = strings.TrimRight(config.ExpandHome(r.cfg.Worktrees.Root), "/")
	root := r.root()
	if sc := setupScript(root); sc != "" {
		nw.setup[0] = setupItem{label: "run " + sc, cmd: "sh " + sc, on: r.cfg.Worktrees.RunSetupScript, ok: true}
	} else if c := detectInstall(root); c != "" {
		nw.setup[0] = setupItem{label: "run " + c, cmd: c, on: r.cfg.Worktrees.RunSetupScript, ok: true}
	} else {
		nw.setup[0] = setupItem{label: "run setup (no .th/setup.sh or lockfile found)"}
	}
	nw.envFiles = envFiles(root)
	if len(nw.envFiles) > 0 {
		nw.setup[1] = setupItem{label: "copy " + strings.Join(nw.envFiles, ", ") + " from " + base, on: r.cfg.Worktrees.CopyEnv, ok: true}
	} else {
		nw.setup[1] = setupItem{label: "copy .env* from " + base + " (none found)"}
	}
	kind := "draft PR"
	if m.cfg.GitHub.NewPR == "ready" {
		kind = "PR"
	}
	if r.ghc != nil {
		nw.setup[2] = setupItem{label: "open " + kind + " on first push", ok: true, on: true}
	} else {
		nw.setup[2] = setupItem{label: "open " + kind + " on first push (GitHub not connected)"}
	}
	nw.checked, nw.check = "", branchStatus{}
	m.syncNWPath()
}

// --- the repository list -----------------------------------------------

const pickRows = 8

func (m *Model) openRepoPick() {
	nw := m.nw
	nw.focus = fRepo
	m.nwFocus()
	nw.pick = &repoPick{}
	for i, r := range m.repos {
		if r == nw.repo {
			nw.pick.sel = i
		}
	}
	nw.pick.scroll = max(0, nw.pick.sel-pickRows+1)
}

// pickList is the repositories matching the typed filter.
func (m *Model) pickList() []*repoState {
	f := strings.ToLower(m.nw.pick.filter)
	var out []*repoState
	for _, r := range m.repos {
		if f == "" || strings.Contains(strings.ToLower(r.label()+" "+r.root()), f) {
			out = append(out, r)
		}
	}
	return out
}

func (m *Model) repoPickKey(k tea.KeyMsg) tea.Cmd {
	nw, p := m.nw, m.nw.pick
	list := m.pickList()
	move := func(d int) {
		if len(list) == 0 {
			return
		}
		p.sel = clamp(p.sel+d, 0, len(list)-1)
		if p.sel < p.scroll {
			p.scroll = p.sel
		}
		if p.sel >= p.scroll+pickRows {
			p.scroll = p.sel - pickRows + 1
		}
	}
	switch k.String() {
	case "esc":
		if p.filter != "" {
			p.filter, p.sel, p.scroll = "", 0, 0
			return nil
		}
		nw.pick = nil
		return nil
	case "up", "shift+tab":
		move(-1)
	case "down", "tab":
		move(1)
	case "pgup":
		move(-pickRows)
	case "pgdown":
		move(pickRows)
	case "home":
		move(-len(list))
	case "end":
		move(len(list))
	case "enter", " ", "space", "right":
		m.pickRepo(p.sel)
	case "backspace":
		if r := []rune(p.filter); len(r) > 0 {
			p.filter, p.sel, p.scroll = string(r[:len(r)-1]), 0, 0
		}
	default:
		if k.Type == tea.KeyRunes && !k.Alt {
			p.filter += string(k.Runes)
			p.sel, p.scroll = 0, 0
		}
	}
	return nil
}

// pickRepo chooses entry i of the filtered list and closes it.
func (m *Model) pickRepo(i int) {
	list := m.pickList()
	if i < 0 || i >= len(list) {
		return
	}
	if list[i] != m.nw.repo {
		m.nwSetRepo(list[i])
	}
	m.nw.pick = nil
}

func (m *Model) repoPickRows() []Row {
	p := m.nw.pick
	list := m.pickList()
	ind := padTo("", 15)
	var rows []Row
	if p.filter != "" {
		rows = append(rows, row(s(ind, theme.FG), s("⌕ ", theme.Hi), s(p.filter, theme.FG), s("▏", theme.Hi), s(fmt.Sprintf("  %d of %d", len(list), len(m.repos)), theme.Dim)))
	} else {
		rows = append(rows, row(s(ind, theme.FG), s("⌕ type to filter · ↑↓ move · ⏎ choose · esc close", theme.Dim)))
	}
	if len(list) == 0 {
		rows = append(rows, row(s(ind+"  no repository matches", theme.Dim)))
	}
	nw := 0
	for _, r := range list {
		nw = max(nw, width(r.label()))
	}
	nw = min(nw+2, 32)
	end := min(len(list), p.scroll+pickRows)
	for i := p.scroll; i < end; i++ {
		r := list[i]
		bg, mark := theme.None, "  "
		if i == p.sel {
			bg, mark = theme.Sel, "▶ "
		}
		cur := "  "
		if r == m.nw.repo {
			cur = "✓ "
		}
		segs := []Seg{s(ind, theme.FG), s(mark, theme.Hi), s("▎", m.repoTok(r)), s(cur, theme.OK), sb(padTo(r.label(), nw), m.repoTok(r)),
			s(fmt.Sprintf("%-14s", plural(len(r.git.WTs), "worktree")), theme.Dim), s(config.Tilde(r.root()), theme.Dim)}
		rows = append(rows, Row{S: segs, BG: bg, Z: zn("nw", int(fRepo), i)})
	}
	if len(list) > pickRows {
		rows = append(rows, row(s(ind, theme.FG), s(fmt.Sprintf("  %d–%d of %d", p.scroll+1, end, len(list)), theme.Dim)))
	}
	return rows
}

func detectInstall(root string) string {
	checks := []struct{ file, cmd string }{
		{"pnpm-lock.yaml", "pnpm install"}, {"bun.lockb", "bun install"}, {"yarn.lock", "yarn install"},
		{"package-lock.json", "npm ci"}, {"go.mod", "go mod download"}, {"Cargo.toml", "cargo fetch"},
		{"uv.lock", "uv sync"}, {"poetry.lock", "poetry install"}, {"Gemfile.lock", "bundle install"},
	}
	for _, c := range checks {
		if _, err := os.Stat(filepath.Join(root, c.file)); err == nil {
			return c.cmd
		}
	}
	return ""
}

func envFiles(root string) []string {
	m, _ := filepath.Glob(filepath.Join(root, ".env*"))
	var out []string
	for _, p := range m {
		b := filepath.Base(p)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && !strings.HasSuffix(b, ".example") && !strings.HasSuffix(b, ".sample") && !strings.HasSuffix(b, ".template") {
			out = append(out, b)
		}
	}
	return out
}

func (m *Model) syncNWPath() {
	nw := m.nw
	if nw.pathEdited {
		return
	}
	full := nw.repo.cfg.WorktreePath(nw.repo.repo.Name, strings.TrimSpace(nw.branch.Value()))
	if strings.HasPrefix(full, nw.root+"/") {
		nw.path.SetValue(strings.TrimPrefix(full, nw.root+"/"))
	} else {
		nw.root = ""
		nw.path.SetValue(full)
	}
}

func (nw *newWT) fullPath() string {
	v := config.ExpandHome(strings.TrimSpace(nw.path.Value()))
	if nw.root == "" || filepath.IsAbs(v) {
		return filepath.Clean(v)
	}
	return filepath.Join(nw.root, v)
}

func (nw *newWT) fields() []nwField {
	f := []nwField{fRepo, fBase, fBranch, fPath, fProvider, fTheme, fAuto}
	if nw.auto {
		f = append(f, fTask, fSetup0, fSetup1, fSetup2)
	}
	return f
}

func (m *Model) nwFocus() {
	nw := m.nw
	nw.branch.Blur()
	nw.path.Blur()
	nw.task.Blur()
	switch nw.focus {
	case fBranch:
		nw.branch.Focus()
	case fPath:
		nw.path.Focus()
	case fTask:
		nw.task.Focus()
	}
}

func (nw *newWT) updateOther(msg tea.Msg) tea.Cmd {
	var c1, c2, c3 tea.Cmd
	nw.branch, c1 = nw.branch.Update(msg)
	nw.path, c2 = nw.path.Update(msg)
	nw.task, c3 = nw.task.Update(msg)
	return tea.Batch(c1, c2, c3)
}

// branchCheck validates the branch name (cached per value).
func (m *Model) branchCheck() (string, theme.Tok, bool) {
	st := m.branchStatus()
	return st.msg, st.tok, st.ok
}

func (m *Model) branchStatus() branchStatus {
	nw := m.nw
	b := strings.TrimSpace(nw.branch.Value())
	if b == nw.checked && nw.check.msg != "" {
		return nw.check
	}
	nw.checked = b
	nw.check = func() branchStatus {
		if b == "" || strings.HasSuffix(b, "/") {
			return branchStatus{msg: "type a branch name", tok: theme.Dim}
		}
		repo := nw.repo.repo
		if !repo.ValidBranchName(b) {
			return branchStatus{msg: "✗ invalid name", tok: theme.Err}
		}
		if w := m.wtIn(repo.Root, b); w != nil {
			return branchStatus{msg: "✗ checked out in " + config.Tilde(w.Path), tok: theme.Err}
		}
		local, remote := repo.BranchExists(b)
		switch {
		case local:
			return branchStatus{msg: "● exists · will check it out", tok: theme.Warn, ok: true, local: true}
		case remote:
			return branchStatus{msg: "● on " + repo.Remote + " · will track it", tok: theme.Warn, ok: true, remote: true}
		}
		return branchStatus{msg: "✓ available", tok: theme.OK, ok: true}
	}()
	return nw.check
}

func (m *Model) nwKey(k tea.KeyMsg) tea.Cmd {
	nw := m.nw
	if nw.pick != nil {
		return m.repoPickKey(k)
	}
	fs := nw.fields()
	idx := 0
	for i, f := range fs {
		if f == nw.focus {
			idx = i
		}
	}
	isText := nw.focus == fBranch || nw.focus == fPath || nw.focus == fTask
	switch k.String() {
	case "esc":
		m.nw = nil
		return nil
	case "tab", "down":
		if k.String() == "down" && nw.focus == fTask {
			break
		}
		nw.focus = fs[(idx+1)%len(fs)]
		m.nwFocus()
		return nil
	case "shift+tab", "up":
		if k.String() == "up" && nw.focus == fTask {
			break
		}
		nw.focus = fs[(idx-1+len(fs))%len(fs)]
		m.nwFocus()
		return nil
	case "ctrl+s":
		return m.createWT(false)
	case "enter":
		if nw.focus == fRepo && len(m.repos) > 1 {
			m.openRepoPick()
			return nil
		}
		if nw.focus == fTheme {
			m.nwPickTheme()
			return nil
		}
		return m.createWT(true)
	case "alt+enter", "ctrl+j":
		if nw.focus == fTask {
			nw.task.InsertString("\n")
			return nil
		}
	}
	if !isText {
		switch k.String() {
		case "t":
			m.setTheme(theme.Next(m.th.Name))
			return nil
		case " ", "space":
			switch {
			case nw.focus == fAuto:
				nw.auto = !nw.auto
			case nw.focus >= fSetup0 && nw.focus <= fSetup2:
				it := &nw.setup[nw.focus-fSetup0]
				if it.ok {
					it.on = !it.on
				}
			case nw.focus == fProvider:
				nw.provider = (nw.provider + 1) % len(providers)
			case nw.focus == fBase:
				nw.baseIdx = (nw.baseIdx + 1) % len(nw.bases)
			case nw.focus == fRepo:
				m.openRepoPick()
			case nw.focus == fTheme:
				m.nwPickTheme()
			}
			return nil
		case "left", "h":
			if nw.focus == fProvider {
				nw.provider = (nw.provider - 1 + len(providers)) % len(providers)
			}
			if nw.focus == fBase {
				nw.baseIdx = (nw.baseIdx - 1 + len(nw.bases)) % len(nw.bases)
			}
			return nil
		case "right", "l":
			if nw.focus == fProvider {
				nw.provider = (nw.provider + 1) % len(providers)
			}
			if nw.focus == fBase {
				nw.baseIdx = (nw.baseIdx + 1) % len(nw.bases)
			}
			if nw.focus == fRepo {
				m.openRepoPick()
			}
			return nil
		case "a":
			m.openAdd()
			return nil
		}
		// space opens/closes autostart from any non-text field per the footer
		return nil
	}
	var c tea.Cmd
	switch nw.focus {
	case fBranch:
		nw.branch, c = nw.branch.Update(k)
		m.syncNWPath()
	case fPath:
		before := nw.path.Value()
		nw.path, c = nw.path.Update(k)
		if nw.path.Value() != before {
			nw.pathEdited = true
		}
	case fTask:
		nw.task, c = nw.task.Update(k)
	}
	return c
}

// nwPlan describes what will run.
type nwPlan struct {
	branch, path, base, baseRef, provider, task string
	setupCmds                                   []string
	copyEnv                                     []string
	draft                                       bool
}

func (m *Model) plan() nwPlan {
	nw := m.nw
	base := nw.bases[nw.baseIdx]
	p := nwPlan{
		branch: strings.TrimSpace(nw.branch.Value()), path: nw.fullPath(), base: base,
		baseRef: nw.repo.repo.BaseRef(base), provider: providers[nw.provider].id,
	}
	if nw.auto {
		p.task = strings.TrimSpace(nw.task.Value())
		if nw.setup[0].on && nw.setup[0].ok {
			p.setupCmds = append(p.setupCmds, nw.setup[0].cmd)
		}
		if nw.setup[1].on && nw.setup[1].ok {
			p.copyEnv = nw.envFiles
		}
		p.draft = nw.setup[2].on
	} else {
		if nw.repo.cfg.Worktrees.RunSetupScript {
			if sc := setupScript(nw.repo.root()); sc != "" {
				p.setupCmds = append(p.setupCmds, "sh "+sc)
			}
		}
		if nw.repo.cfg.Worktrees.CopyEnv {
			p.copyEnv = nw.envFiles
		}
	}
	return p
}

func (m *Model) createWT(launch bool) tea.Cmd {
	msg, _, ok := m.branchCheck()
	if !ok {
		m.nw.err = msg
		return nil
	}
	p := m.plan()
	if st, err := os.Stat(p.path); err == nil && st.IsDir() {
		if entries, _ := os.ReadDir(p.path); len(entries) > 0 {
			m.nw.err = "✗ " + config.Tilde(p.path) + " already exists"
			return nil
		}
	}
	repo := m.nw.repo.repo
	if m.nw.theme != "" {
		m.st.Themes[p.path] = m.nw.theme // before its first terminal opens
		m.st.save()
	}
	m.nw = nil
	m.setFlash("creating "+p.branch+" in "+repo.Name+"…", false)
	return func() tea.Msg {
		if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
			return doneMsg{err: err}
		}
		if err := repo.AddWorktree(p.path, p.branch, p.baseRef); err != nil {
			return doneMsg{err: err, refresh: true}
		}
		for _, f := range p.copyEnv {
			_ = copyFile(filepath.Join(repo.Root, f), filepath.Join(p.path, f))
		}
		text := "created " + config.Tilde(p.path)
		if !launch {
			return doneMsg{text: text + " · ⏎ on it starts " + providerLabel(p.provider), refresh: true}
		}
		return doneMsg{text: text, refresh: true, after: func(m *Model) tea.Cmd {
			l := &Launch{Provider: p.provider, Task: p.task, DraftOnPush: p.draft}
			m.scr = scrBridge
			m.selectPath(p.path)
			return m.launch(p.path, p.branch, l, p.setupCmds)
		}}
	}
}

func (m *Model) selectPath(path string) {
	m.pendingSel = path
	for i, w := range m.lanes() {
		if w.Path == path {
			m.sel = i
			m.pendingSel = ""
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, _ := in.Stat()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// --- view ---------------------------------------------------------------

// viewNewWT renders the form's box (View centers it over the screen).
func (m *Model) viewNewWT(W, H int) ([]string, int) {
	nw := m.nw
	w := min(W-4, 100)
	inner := w - 4
	lab := func(f nwField, t string) Seg {
		if nw.focus == f {
			return sb(padTo("▶ "+t, 13), theme.Hi)
		}
		return s(padTo("  "+t, 13), theme.Dim)
	}
	input := func(f nwField, in *textinput.Model, tok theme.Tok, wid int) []Seg {
		in.Width = wid - 1
		bg := theme.Panel
		if nw.focus == f {
			bg = theme.Sel
		}
		in.TextStyle = m.r.style(tok, bg, false, false)
		in.Cursor.TextStyle = m.r.style(tok, bg, false, false)
		v := in.View()
		pad := wid - width(v)
		return []Seg{raw(v), fill(strings.Repeat(" ", max(0, pad)), tok, bg)}
	}
	check := func(f nwField, on, ok bool, label string, tok theme.Tok) Row {
		box := "[ ]"
		if on {
			box = "[x]"
		}
		lt := theme.FG
		if !ok {
			lt = theme.Dim
		}
		mark := "  "
		if nw.focus == f {
			mark = "▶ "
		}
		return Row{S: []Seg{s(padTo("", 13), theme.FG), s(mark, theme.Hi), s(box, tok), s(" "+label, lt)}, BG: theme.None, Z: zn("nw", int(f), -1)}
	}
	p := m.plan()
	var rows []Row
	rr := nw.repo
	rbg := theme.Panel
	if nw.focus == fRepo {
		rbg = theme.Sel
	}
	rlabel := rr.label()
	if len(m.repos) > 1 {
		rlabel += " ▾" // opens a list
	}
	repoSegs := []Seg{lab(fRepo, "repository"), fillb(padTo(" "+rlabel, 30), m.repoTok(rr), rbg)}
	switch {
	case nw.pick != nil:
		repoSegs = append(repoSegs, s("  choose below", theme.Dim))
	case len(m.repos) > 1:
		repoSegs = append(repoSegs, s(fmt.Sprintf("  ⏎ choose from %d · ", len(m.repos)), theme.Dim), s("a add another", theme.Hi).z("onboard"))
	default:
		repoSegs = append(repoSegs, s("  ", theme.Dim), s("a add another", theme.Hi).z("onboard"))
	}
	rows = append(rows, Row{S: repoSegs, BG: theme.None, Z: zn("nw", int(fRepo), -1)})
	if nw.pick != nil {
		rows = append(rows, m.repoPickRows()...)
	}
	baseSegs := []Seg{lab(fBase, "base")}
	bs := "‹ " + nw.bases[nw.baseIdx] + " ›"
	bbg := theme.Panel
	if nw.focus == fBase {
		bbg = theme.Sel
	}
	baseSegs = append(baseSegs, fill(padTo(bs, 24), theme.FG, bbg), s(fmt.Sprintf("  %s @ %s · fetched %s ago", rr.repo.BaseRef(nw.bases[nw.baseIdx]), shortRef(rr, nw.bases[nw.baseIdx]), ago(rr.git.Fetched)), theme.Dim))
	rows = append(rows, Row{S: baseSegs, BG: theme.None, Z: zn("nw", int(fBase), -1)})
	chk, chkTok, _ := m.branchCheck()
	rows = append(rows, Row{S: append(append([]Seg{lab(fBranch, "branch")}, input(fBranch, &nw.branch, theme.WT, inner-13-len(chk)-3)...), s("  "+chk, chkTok)), BG: theme.None, Z: zn("nw", int(fBranch), -1)})
	prefix := ""
	if nw.root != "" {
		prefix = config.Tilde(nw.root) + "/"
	}
	rows = append(rows, Row{S: append([]Seg{lab(fPath, "path"), s(prefix, theme.Dim)}, input(fPath, &nw.path, theme.FG, inner-13-width(prefix))...), BG: theme.None, Z: zn("nw", int(fPath), -1)})
	rows = append(rows, row(s(padTo("", 13), theme.FG), s("root "+config.Tilde(firstNonEmpty(nw.root, rr.cfg.Worktrees.Root))+" is your default · ", theme.Dim), s("change it in settings (,)", theme.Hi).z("nwsettings")))
	var prov []Seg
	prov = append(prov, lab(fProvider, "provider"))
	for i, pr := range providers {
		mark := "( )"
		if i == nw.provider {
			mark = "(•)"
		}
		lbl := pr.label
		if pr.id == "claude-code" {
			if mdl := modelFromCommand(m.cfg.Agents.ClaudeCommand); mdl != "" {
				lbl += " (" + mdl + ")"
			}
		}
		prov = append(prov, s(mark, theme.Agent).z(zn("nw", int(fProvider), i)), s(" "+lbl, theme.FG).z(zn("nw", int(fProvider), i)), s("   ", theme.FG))
	}
	rows = append(rows, Row{S: prov, BG: theme.None, Z: zn("nw", int(fProvider), -1)})
	if t, ok := wtheme.Get(nw.theme); ok {
		tbg := theme.Panel
		if nw.focus == fTheme {
			tbg = theme.Sel
		}
		ts := []Seg{lab(fTheme, "terminal"), {T: "██", Hex: t.Accent, BG: tbg}, fillb(padTo(" "+t.Name+" ▾", 22), theme.FG, tbg), s("  ", theme.FG)}
		ts = append(ts, themePreview(t)...)
		ts = append(ts, s("  ⏎ choose · "+t.Kind, theme.Dim))
		rows = append(rows, Row{S: ts, BG: theme.None, Z: zn("nw", int(fTheme), -1)})
	}
	rows = append(rows, rule(inner, theme.Line))
	caret := "▸"
	if nw.auto {
		caret = "▾"
	}
	am := "  "
	if nw.focus == fAuto {
		am = "▶ "
	}
	rows = append(rows, Row{S: []Seg{s(am, theme.Hi), sb(caret+" START WORKING RIGHT AWAY", theme.Agent), s("  optional · task, setup", theme.Dim)}, BG: theme.None, Z: zn("nw", int(fAuto), -1)})
	if !nw.auto {
		for _, l := range wrap(fmt.Sprintf("Left closed, Treehouse creates the worktree, opens a terminal in it and starts %s there, waiting for you. Nothing is sent to the agent.", providerLabel(p.provider)), inner-2) {
			rows = append(rows, rowBG(theme.Sel, s(" "+l, theme.Dim)))
		}
	} else {
		nw.task.SetWidth(inner - 14)
		for i, l := range strings.Split(nw.task.View(), "\n") {
			label := s(padTo("", 13), theme.FG)
			if i == 0 {
				label = lab(fTask, "task")
			}
			rows = append(rows, Row{S: []Seg{label, raw(l)}, BG: theme.None, Z: zn("nw", int(fTask), -1)})
		}
		rows = append(rows, row(s(padTo("", 13), theme.FG), s("sent as the first prompt · blank = interactive session, nothing sent · alt+⏎ newline", theme.Dim)))
		rows = append(rows, row(s(padTo("  setup", 13), theme.Dim)))
		for i := 0; i < 3; i++ {
			it := nw.setup[i]
			rows = append(rows, check(fSetup0+nwField(i), it.on && it.ok, it.ok, it.label, theme.Git))
		}
	}
	rows = append(rows, blank())
	var pre []Row
	add := func(t string) { pre = append(pre, row(s(t, theme.Dim))) }
	if bs := m.branchStatus(); bs.local {
		add(fmt.Sprintf("$ git worktree add %s %s", config.Tilde(p.path), p.branch))
	} else if bs.remote {
		add(fmt.Sprintf("$ git worktree add --track -b %s %s %s/%s", p.branch, config.Tilde(p.path), rr.repo.Remote, p.branch))
	} else {
		add(fmt.Sprintf("$ git worktree add -b %s %s %s", p.branch, config.Tilde(p.path), p.baseRef))
	}
	for _, f := range p.copyEnv {
		add(fmt.Sprintf("$ cp %s/%s .", config.Tilde(rr.root()), f))
	}
	for _, c := range p.setupCmds {
		add("$ " + c)
	}
	agentCmd := m.agentCommand(p.provider, "", false)
	if p.task != "" {
		agentCmd = "'" + strings.SplitN(agentCmd, " -c ", 2)[0] + ` "$TASK"'`
	}
	note := ""
	if p.provider == "claude-code" {
		note = "   # hooks → th.sock"
	}
	switch m.cfg.Agents.OpenIn {
	case "built-in":
		add("$ " + agentCmd + "   # in this terminal" + note)
	case "tmux-split":
		add(fmt.Sprintf("$ tmux split-window -c %s %s%s", config.Tilde(p.path), agentCmd, note))
	default:
		add(fmt.Sprintf("$ tmux new-window -c %s %s%s", config.Tilde(p.path), agentCmd, note))
	}
	rows = append(rows, subBox(inner, theme.Line, nil, pre, theme.BG, true)...)
	if nw.err != "" {
		rows = append(rows, row(s(nw.err, theme.Err)))
	} else {
		rows = append(rows, blank())
	}
	primary := "⏎ create & open " + providerLabel(p.provider)
	if nw.auto {
		primary = "⏎ create & start agent"
		if p.provider == "shell" {
			primary = "⏎ create & open shell"
		}
	}
	rows = append(rows, row(sb("esc", theme.Hi).z("key:esc"), s(" cancel", theme.FG).z("key:esc"), s("     ", theme.FG),
		sb("^s", theme.Hi).z("key:ctrl+s"), s(" create only", theme.FG).z("key:ctrl+s"), s("     ", theme.FG),
		fillb(" "+primary+" ", theme.On, theme.WT).z("key:enter")))
	h := min(H, len(rows)+2)
	return m.r.pane(w, h, theme.BWT, []Seg{sb("NEW WORKTREE", theme.WT)}, rows, theme.Panel), w
}

func shortRef(r *repoState, base string) string {
	h := r.git.BaseShort
	if base != r.git.Base {
		h = shortHash(r, r.repo.BaseRef(base))
	}
	return h
}

func modelFromCommand(c string) string {
	f := strings.Fields(c)
	for i, x := range f {
		if x == "--model" && i+1 < len(f) {
			return f[i+1]
		}
		if strings.HasPrefix(x, "--model=") {
			return strings.TrimPrefix(x, "--model=")
		}
	}
	return ""
}

// setupScript is the repository's setup script: .th/setup.sh, or
// .deckhand/setup.sh from before Treehouse was renamed ("" = none).
func setupScript(root string) string {
	for _, sc := range []string{".th/setup.sh", ".onet/setup.sh", ".deckhand/setup.sh"} {
		if _, err := os.Stat(filepath.Join(root, sc)); err == nil {
			return sc
		}
	}
	return ""
}

// nwPickTheme opens the theme picker for the worktree being created.
func (m *Model) nwPickTheme() {
	nw := m.nw
	m.openThemePick("", nw.theme, func(n string) {
		if m.nw != nil {
			m.nw.theme = n
		}
	}, nil)
}
