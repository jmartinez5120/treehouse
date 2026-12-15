package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"deckhand/internal/config"
	"deckhand/internal/theme"
)

// The repository browser (b) lists the repositories in a folder, such as
// ~/git, and onboards them in place. It walks folders like a file manager:
// → opens a folder, ← goes up.

type entryKind int

const (
	entRepo     entryKind = iota // a repository's main checkout
	entWorktree                  // a linked worktree: onboarding takes its repository
	entFolder                    // a plain folder
)

type browseEntry struct {
	name, path string
	kind       entryKind
	root       string // repository root (repos and worktrees)
	branch     string
	inside     int // folders: repositories directly inside
}

type browser struct {
	dir     string
	entries []browseEntry
	sel     int
	scroll  int
	err     string
}

// scanDir lists the folders of dir: repositories and worktrees first, then
// folders that hold repositories, then the rest. Hidden folders are skipped.
func scanDir(dir string) ([]browseEntry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []browseEntry
	for _, d := range des {
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err != nil || !st.IsDir() { // follows symlinks
			continue
		}
		e := browseEntry{name: name, path: p, kind: entFolder}
		if kind, root, branch, ok := gitDirOf(p); ok {
			e.kind, e.root, e.branch = kind, root, branch
		} else {
			e.inside = countRepos(p)
		}
		out = append(out, e)
	}
	rank := func(e browseEntry) int {
		switch {
		case e.kind != entFolder:
			return 0
		case e.inside > 0:
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
	})
	return out, nil
}

// gitDirOf tells whether p is a repository or a linked worktree by reading
// its .git, without running git (a folder of 100 repositories stays fast).
func gitDirOf(p string) (entryKind, string, string, bool) {
	g := filepath.Join(p, ".git")
	st, err := os.Stat(g)
	if err != nil {
		return 0, "", "", false
	}
	if st.IsDir() {
		return entRepo, p, headBranch(g), true
	}
	b, err := os.ReadFile(g)
	if err != nil {
		return 0, "", "", false
	}
	gd := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(p, gd)
	}
	gd = filepath.Clean(gd)
	// <root>/.git/worktrees/<name>
	if parent := filepath.Dir(gd); filepath.Base(parent) == "worktrees" && filepath.Base(filepath.Dir(parent)) == ".git" {
		return entWorktree, filepath.Dir(filepath.Dir(parent)), headBranch(gd), true
	}
	return entRepo, p, headBranch(gd), true // a submodule or a moved .git
}

func headBranch(gitDir string) string {
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	h := strings.TrimSpace(string(b))
	if strings.HasPrefix(h, "ref: refs/heads/") {
		return strings.TrimPrefix(h, "ref: refs/heads/")
	}
	if len(h) >= 7 {
		return "detached " + h[:7]
	}
	return ""
}

// countRepos counts repositories directly inside p (bounded: a huge folder is
// not worth a slow frame).
func countRepos(p string) int {
	des, err := os.ReadDir(p)
	if err != nil || len(des) > 400 {
		return 0
	}
	n := 0
	for _, d := range des {
		if strings.HasPrefix(d.Name(), ".") {
			continue
		}
		if _, err := os.Stat(filepath.Join(p, d.Name(), ".git")); err == nil {
			n++
		}
	}
	return n
}

// defaultReposDir is where the browser opens: the saved folder, else the
// folder holding the first repository, else a usual place.
func (m *Model) defaultReposDir() string {
	if d := config.ExpandHome(m.cfg.ReposDir); d != "" {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	if r := m.curRepo(); r != nil {
		return filepath.Dir(r.root())
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{"git", "src", "code", "projects", "dev", "repos", "work"} {
		if st, err := os.Stat(filepath.Join(home, d)); err == nil && st.IsDir() {
			return filepath.Join(home, d)
		}
	}
	return home
}

// openBrowser opens the repository browser in dir ("" = the default).
func (m *Model) openBrowser(dir string) {
	if dir == "" {
		dir = m.defaultReposDir()
	}
	br := &browser{}
	m.ov = &overlay{kind: ovBrowse, title: "REPOSITORIES IN A FOLDER", border: theme.Hi, br: br}
	m.browseTo(dir, "")
}

// browseTo shows dir, selecting the entry named sel if there is one.
func (m *Model) browseTo(dir, sel string) {
	br := m.ov.br
	dir = filepath.Clean(config.ExpandHome(dir))
	entries, err := scanDir(dir)
	if err != nil {
		br.err = "can't open " + config.Tilde(dir) + ": " + err.Error()
		return
	}
	br.dir, br.entries, br.err, br.sel, br.scroll = dir, entries, "", 0, 0
	for i, e := range entries {
		if e.name == sel {
			br.sel = i
		}
	}
}

// browseState is how an entry stands: ✓ onboarded, ◌ watched (found
// through an agent), ○ not watched.
func (m *Model) browseState(e browseEntry) (string, theme.Tok, string) {
	if e.kind == entFolder {
		return "▸", theme.Dim, ""
	}
	r := m.repoByRoot(e.root)
	switch {
	case m.cfg.HasRepo(e.root):
		t := "onboarded"
		if r != nil {
			t += " · " + plural(len(r.git.WTs), "worktree")
			live, wait := 0, 0
			for _, w := range r.git.WTs {
				if s := m.sessionFor(w.Path); s != nil && s.live() {
					live++
					if s.State == stWait {
						wait++
					}
				}
			}
			if live > 0 {
				t += fmt.Sprintf(" · %d live", live)
			}
			if wait > 0 {
				t += fmt.Sprintf(" · ◈ %d waiting", wait)
			}
		}
		return "✓", theme.OK, t
	case r != nil:
		return "◌", theme.Warn, "watched (found through an agent) · space keeps it"
	}
	return "○", theme.Dim, ""
}

func (m *Model) browseRows(inner, maxH int) []Row {
	br := m.ov.br
	var rows []Row
	repos, onb := 0, 0
	for _, e := range br.entries {
		if e.kind == entRepo {
			repos++
			if m.cfg.HasRepo(e.root) {
				onb++
			}
		}
	}
	count := fmt.Sprintf("   %s · %d onboarded", plural(repos, "repository"), onb)
	rows = append(rows, row(sb(tailPath(config.Tilde(br.dir), max(12, inner-width(count))), theme.FG).z("ovkey:c"),
		s(count, theme.Dim)))
	if br.err != "" {
		rows = append(rows, row(s("✗ "+br.err, theme.Err)))
	}
	rows = append(rows, rule(inner, theme.Line))
	page := max(4, maxH-2-len(rows)-4)
	br.sel = clamp(br.sel, 0, max(0, len(br.entries)-1))
	if br.sel < br.scroll {
		br.scroll = br.sel
	}
	if br.sel >= br.scroll+page {
		br.scroll = br.sel - page + 1
	}
	if len(br.entries) == 0 {
		rows = append(rows, row(s("no folders here · ← goes up · c types a path", theme.Dim)))
	}
	nameW := 30
	for i := br.scroll; i < len(br.entries) && i < br.scroll+page; i++ {
		e := br.entries[i]
		bg, mark := theme.None, "  "
		if i == br.sel {
			bg, mark = theme.Sel, "▶ "
		}
		glyph, gtok, state := m.browseState(e)
		name, ntok := e.name, theme.FG
		var mid Seg
		switch e.kind {
		case entFolder:
			name += "/"
			if e.inside > 0 {
				mid = s(plural(e.inside, "repository")+" inside", theme.Dim)
			} else {
				ntok = theme.Dim
				mid = s("", theme.Dim)
			}
		case entWorktree:
			mid = s(padTo(e.branch, 22), theme.WT)
			state = strings.TrimPrefix(state+" · ", " · ") + "worktree of " + filepath.Base(e.root)
		default:
			mid = s(padTo(e.branch, 22), theme.WT)
		}
		if e.kind != entFolder {
			if r := m.repoByRoot(e.root); r != nil {
				ntok = m.repoTok(r) // watched: its Bridge color
			}
		}
		segs := []Seg{s(mark, theme.Hi), s(glyph+" ", gtok), sb(padTo(tailPath(name, nameW-1), nameW), ntok), mid}
		if state != "" {
			segs = append(segs, s("  "+state, theme.Dim))
		}
		rows = append(rows, Row{S: segs, BG: bg, Z: zf("ovbrowse", i)})
	}
	// A fixed height: the pop-up does not jump around while you walk folders.
	shown := min(page, max(1, len(br.entries)-br.scroll))
	for i := shown; i < page; i++ {
		rows = append(rows, blank())
	}
	if hidden := len(br.entries) - (br.scroll + page); hidden > 0 {
		rows = append(rows, row(s(fmt.Sprintf("  %d more ↓", hidden), theme.Dim)))
	} else {
		rows = append(rows, blank())
	}
	rows = append(rows, blank())
	key := func(k, id, label string) []Seg {
		return []Seg{sb(k, theme.Hi).z("ovkey:" + id), s(" "+label+"   ", theme.Dim).z("ovkey:" + id)}
	}
	var hint []Seg
	for _, x := range [][3]string{{"space", "space", "onboard / remove"}, {"→", "right", "open folder"}, {"←", "left", "up"},
		{"A", "A", "onboard all here"}, {"c", "c", "go to path"}, {"esc", "esc", "close"}} {
		hint = append(hint, key(x[0], x[1], x[2])...)
	}
	rows = append(rows, row(hint...))
	rows = append(rows, row(s("✓ onboarded  ◌ watched  ○ not watched  ▸ folder · removing only stops watching", theme.Dim)))
	return rows
}

func (m *Model) browseKey(k tea.KeyMsg) tea.Cmd {
	br := m.ov.br
	var cur *browseEntry
	if br.sel >= 0 && br.sel < len(br.entries) {
		cur = &br.entries[br.sel]
	}
	page := max(4, m.h-14)
	switch k.String() {
	case "esc", "q", "b":
		m.closeBrowser()
	case "up", "k":
		br.sel--
	case "down", "j":
		br.sel++
	case "pgup":
		br.sel -= page
	case "pgdown":
		br.sel += page
	case "home", "g":
		br.sel = 0
	case "end", "G":
		br.sel = len(br.entries) - 1
	case "right", "l":
		if cur != nil && cur.kind == entFolder {
			m.browseTo(cur.path, "")
		}
	case "left", "h", "backspace":
		if parent := filepath.Dir(br.dir); parent != br.dir {
			m.browseTo(parent, filepath.Base(br.dir))
		}
	case "~":
		home, _ := os.UserHomeDir()
		m.browseTo(home, "")
	case "enter":
		if cur == nil {
			return nil
		}
		if cur.kind == entFolder {
			m.browseTo(cur.path, "")
			return nil
		}
		if !m.cfg.HasRepo(cur.root) {
			m.browseToggle(*cur)
		}
	case " ", "space":
		if cur != nil && cur.kind != entFolder {
			m.browseToggle(*cur)
		} else if cur != nil {
			m.browseTo(cur.path, "")
		}
	case "A":
		n := 0
		for _, e := range br.entries {
			if e.kind == entRepo && !m.cfg.HasRepo(e.root) {
				if _, err := m.onboard(e.root); err == nil {
					n++
				}
			}
		}
		if n == 0 {
			m.setFlash("every repository in "+config.Tilde(br.dir)+" is already onboarded", false)
		} else {
			m.setFlash(fmt.Sprintf("onboarded %s from %s", plural(n, "repository"), config.Tilde(br.dir)), false)
		}
	case "c", "/":
		from := br.dir
		ov := m.promptOverlay("GO TO A FOLDER", config.Tilde(from)+"/", "a folder to list · tab completes", func(m *Model, v string) tea.Cmd {
			m.openBrowser(strings.TrimSpace(v))
			return nil
		})
		ov.paths, ov.action = true, "open"
		m.saveReposDir(from)
		m.ov = ov
	}
	if m.ov != nil && m.ov.br == br {
		br.sel = clamp(br.sel, 0, max(0, len(br.entries)-1))
	}
	return nil
}

// browseClick selects a row; a click on the selected row opens or toggles it.
func (m *Model) browseClick(i int) tea.Cmd {
	br := m.ov.br
	if i != br.sel {
		br.sel = i
		return nil
	}
	return m.browseKey(keyMsg(" "))
}

// browseToggle onboards a repository, or stops watching an onboarded one.
func (m *Model) browseToggle(e browseEntry) {
	name := filepath.Base(e.root)
	if m.cfg.HasRepo(e.root) {
		m.removeRepo(e.root)
		m.cfg.RemoveRepo(e.root)
		if err := config.Save(m.cfg); err != nil {
			m.setFlash("settings not saved: "+err.Error(), true)
			return
		}
		m.setFlash("stopped watching "+name+" · nothing on disk changed", false)
		return
	}
	r, err := m.onboard(e.root)
	switch {
	case r == nil:
		m.setFlash(err.Error(), true)
	case err != nil:
		m.setFlash("watching "+name+", but settings were not saved: "+err.Error(), true)
	default:
		m.setFlash("onboarded "+name+" · its worktrees join the Bridge", false)
		if m.nw != nil {
			m.nwSetRepo(r)
		}
	}
}

func (m *Model) closeBrowser() {
	if br := m.ov.br; br != nil {
		m.saveReposDir(br.dir)
	}
	m.ov = nil
}

// saveReposDir remembers the folder the browser was last in.
func (m *Model) saveReposDir(dir string) {
	t := config.Tilde(dir)
	if dir == "" || m.cfg.ReposDir == t {
		return
	}
	m.cfg.ReposDir = t
	_ = config.Save(m.cfg)
}
