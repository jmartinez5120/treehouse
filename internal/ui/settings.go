package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/term"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

type sfKind int

const (
	sfText sfKind = iota
	sfRadio
	sfCheck
	sfTheme
)

type sField struct {
	kind    sfKind
	section int // 0 worktrees, 1 agents, 2 appearance, 3 github
	label   string
	in      *textinput.Model
	str     *string
	opts    []string // radio values
	labels  []string // radio labels
	checks  []*bool
	clabels []string
	sub     int // focused sub-item for check groups
	width   int
}

type settingsForm struct {
	work     config.Config
	orig     config.Config
	maxLive  string
	fields   []*sField
	focus    int
	rootInfo sizeMsg
}

func (m *Model) openSettings() tea.Cmd {
	f := &settingsForm{work: m.cfg, orig: m.cfg}
	// deep-copy slices/maps we edit
	f.maxLive = strconv.Itoa(m.cfg.Agents.MaxLive)
	w := &f.work
	text := func(sec int, label string, p *string, wid int) *sField {
		in := textinput.New()
		in.Prompt = ""
		in.SetValue(*p)
		in.CharLimit = 300
		in.Width = wid
		return &sField{kind: sfText, section: sec, label: label, in: &in, str: p, width: wid}
	}
	radio := func(sec int, label string, p *string, opts, labels []string) *sField {
		return &sField{kind: sfRadio, section: sec, label: label, str: p, opts: opts, labels: labels}
	}
	checks := func(sec int, label string, ps []*bool, labels []string) *sField {
		return &sField{kind: sfCheck, section: sec, label: label, checks: ps, clabels: labels}
	}
	f.fields = []*sField{
		text(0, "root directory", &w.Worktrees.Root, 28),
		text(0, "path template", &w.Worktrees.PathTemplate, 34),
		text(0, "branch prefix", &w.Worktrees.BranchPrefix, 16),
		radio(0, "after PR merges", &w.Worktrees.AfterMerge, []string{"remove", "keep", "ask"}, []string{"remove worktree + branch", "keep", "ask"}),
		checks(0, "on create", []*bool{&w.Worktrees.RunSetupScript, &w.Worktrees.CopyEnv}, []string{"run .th/setup.sh if present", "copy .env* from base"}),
		radio(1, "default provider", &w.Agents.DefaultProvider, []string{"claude-code", "codex", "shell"}, []string{"Claude Code", "Codex", "shell only"}),
		text(1, "claude command", &w.Agents.ClaudeCommand, 30),
		text(1, "codex command", &w.Agents.CodexCommand, 30),
		radio(1, "open sessions in", &w.Agents.OpenIn, []string{"tmux-window", "tmux-split", "built-in"}, []string{"tmux window", "tmux split", "built-in pane"}),
		radio(1, "new terminal", &w.Agents.Terminal, term.Terminals, []string{"auto (" + term.TerminalLabel("auto") + ")", "Terminal", "iTerm2", "Ghostty", "WezTerm", "kitty", "Alacritty", "tmux"}),
		text(1, "max live agents", &f.maxLive, 6),
		checks(1, "terminals", []*bool{&w.Agents.ColorTerminals}, []string{"color each worktree's terminals with its theme"}),
		{kind: sfTheme, section: 2, label: "theme", str: &w.Theme},
		text(3, "poll every", &w.GitHub.Poll, 8),
		checks(3, "notify me on", []*bool{&w.GitHub.NotifyChecksFail, &w.GitHub.NotifyReviewRequested, &w.GitHub.NotifyConflict, &w.GitHub.NotifyPush},
			[]string{"checks fail", "review requested", "new conflict", "every push"}),
		radio(3, "new PRs open as", &w.GitHub.NewPR, []string{"draft", "ready"}, []string{"draft", "ready for review"}),
		radio(3, "when CI fails", &w.GitHub.OnCIFail, []string{"notify", "offer", "send"}, []string{"notify me", "notify + offer log to agent", "send log to agent"}),
		checks(3, "updates", []*bool{&w.GitHub.CheckUpdates}, []string{"tell me when a new Treehouse release is out"}),
	}
	m.set = f
	m.prevScr = m.scr
	m.scr = scrSettings
	m.setFocus(0)
	root := config.ExpandHome(w.Worktrees.Root)
	var repos []git.Repo
	for _, r := range m.repos {
		repos = append(repos, r.repo)
	}
	return func() tea.Msg {
		n := 0
		for _, repo := range repos {
			ws, err := repo.Worktrees()
			if err != nil {
				continue
			}
			for _, x := range ws {
				if strings.HasPrefix(x.Path, root+"/") {
					n++
				}
			}
		}
		if _, err := os.Stat(root); err != nil {
			return sizeMsg{path: root, size: -1}
		}
		return sizeMsg{path: root, size: git.DirSize(root), n: n}
	}
}

func (m *Model) setFocus(i int) {
	f := m.set
	f.focus = clamp(i, 0, len(f.fields)-1)
	for k, fl := range f.fields {
		if fl.in == nil {
			continue
		}
		if k == f.focus {
			fl.in.Focus()
			fl.in.CursorEnd()
		} else {
			fl.in.Blur()
		}
	}
}

func (f *settingsForm) updateOther(msg tea.Msg) tea.Cmd {
	if fl := f.fields[f.focus]; fl.in != nil {
		var c tea.Cmd
		*fl.in, c = fl.in.Update(msg)
		return c
	}
	return nil
}

func (m *Model) settingsKey(k tea.KeyMsg) tea.Cmd {
	f := m.set
	fl := f.fields[f.focus]
	switch k.String() {
	case "esc":
		m.setTheme(f.orig.Theme)
		m.set = nil
		m.scr = m.prevScr
		return nil
	case "enter":
		return m.saveSettings()
	case "tab", "down":
		if fl.kind == sfCheck && k.String() == "down" && fl.sub < len(fl.checks)-1 {
			fl.sub++
			return nil
		}
		m.setFocus((f.focus + 1) % len(f.fields))
		f.fields[f.focus].sub = 0
		return nil
	case "shift+tab", "up":
		if fl.kind == sfCheck && k.String() == "up" && fl.sub > 0 {
			fl.sub--
			return nil
		}
		m.setFocus((f.focus - 1 + len(f.fields)) % len(f.fields))
		return nil
	}
	// Outside text fields the screen keys work as everywhere else. Text fields
	// keep digits, since paths and commands can contain them.
	if to, ok := map[string]screen{"1": scrBridge, "2": scrAgents, "3": scrPRs, "4": scrCI}[k.String()]; ok && fl.kind != sfText {
		dirty := !reflect.DeepEqual(f.work, f.orig)
		m.setTheme(f.orig.Theme)
		m.set = nil
		m.scr, m.zoom = to, false
		if dirty {
			m.setFlash("settings not saved · , then ⏎ to save", true)
		}
		return nil
	}
	switch fl.kind {
	case sfText:
		var c tea.Cmd
		*fl.in, c = fl.in.Update(k)
		*fl.str = fl.in.Value()
		return c
	case sfCheck:
		if k.String() == " " || k.String() == "space" || k.String() == "x" {
			*fl.checks[fl.sub] = !*fl.checks[fl.sub]
		}
		if k.String() == "t" {
			m.setTheme(theme.Next(m.th.Name))
			f.work.Theme = m.th.Name
		}
	case sfRadio:
		cur := 0
		for i, o := range fl.opts {
			if o == *fl.str {
				cur = i
			}
		}
		switch k.String() {
		case "right", "l", " ", "space":
			*fl.str = fl.opts[(cur+1)%len(fl.opts)]
		case "left", "h":
			*fl.str = fl.opts[(cur-1+len(fl.opts))%len(fl.opts)]
		case "t":
			m.setTheme(theme.Next(m.th.Name))
			f.work.Theme = m.th.Name
		}
	case sfTheme:
		switch k.String() {
		case "right", "l", " ", "space", "t":
			m.setTheme(theme.Next(m.th.Name))
		case "left", "h":
			n := m.th.Name
			for i := 0; i < len(theme.Names)-1; i++ {
				n = theme.Next(n)
			}
			m.setTheme(n)
		}
		f.work.Theme = m.th.Name
	}
	return nil
}

func (m *Model) saveSettings() tea.Cmd {
	f := m.set
	n, err := strconv.Atoi(strings.TrimSpace(f.maxLive))
	if err != nil || n < 1 {
		m.setFlash("max live agents must be a number ≥ 1", true)
		return nil
	}
	f.work.Agents.MaxLive = n
	f.work.Theme = m.th.Name
	m.cfg = f.work
	if err := config.Save(m.cfg); err != nil {
		m.setFlash("could not save: "+err.Error(), true)
		return nil
	}
	m.set = nil
	m.scr = m.prevScr
	m.setFlash("settings saved to "+config.Tilde(config.Path()), false)
	m.pollNS.Store(int64(m.cfg.PollInterval()))
	m.reloadRepoConfigs()
	m.kickAll()
	return m.startQueued()
}

// --- view ---------------------------------------------------------------------

func (m *Model) viewSettings(W, H int) []string {
	f := m.set
	if f == nil {
		return nil
	}
	cols := 2
	if W < 110 {
		cols = 1
	}
	cw := W / cols
	sec := func(i int) []Row { return m.settingsRows(i, cw-4) }
	titles := []struct {
		t      string
		tok    theme.Tok
		border theme.Tok
	}{{"WORKTREES", theme.WT, theme.BWT}, {"AGENTS", theme.Agent, theme.BAgent}, {"APPEARANCE", theme.Hi, theme.Line}, {"GITHUB", theme.GH, theme.BGH}}
	render := func(i, w, h int) []string {
		return m.r.pane(w, h, titles[i].border, []Seg{sb(titles[i].t, titles[i].tok)}, sec(i), theme.BG)
	}
	if cols == 1 {
		// one column: show the section that holds the focus, plus the next
		cur := f.fields[f.focus].section
		h1 := H / 2
		return append(render(cur, W, h1), render((cur+1)%4, W, H-h1)...)
	}
	l0, l1 := sec(0), sec(1)
	// Worktrees takes what it needs; Agents gets the rest.
	h0 := clamp(len(l0)+3, 4, max(4, H-len(l1)-2))
	r0 := sec(2)
	h2 := min(len(r0)+2, H*55/100)
	left := append(render(0, cw, h0), render(1, cw, H-h0)...)
	right := append(render(2, W-cw, h2), render(3, W-cw, H-h2)...)
	return hjoin(left, right)
}

func (m *Model) settingsRows(section, inner int) []Row {
	f := m.set
	var rows []Row
	lab := func(i int, t string, tok theme.Tok) Seg {
		if f.focus == i {
			return sb(padTo("▶ "+t, 24), theme.Hi)
		}
		return s(padTo("  "+t, 24), tok)
	}
	for i, fl := range f.fields {
		if fl.section != section {
			continue
		}
		labTok := theme.Dim
		if strings.HasPrefix(fl.label, "◈") {
			labTok = theme.Approve
		}
		switch fl.kind {
		case sfText:
			bg := theme.Panel
			if f.focus == i {
				bg = theme.Sel
			}
			fl.in.TextStyle = m.r.style(theme.FG, bg, false, false)
			fl.in.Cursor.Style = m.r.style(bg, theme.FG, false, false)
			fl.in.Cursor.TextStyle = m.r.style(theme.FG, bg, false, false)
			fl.in.Width = fl.width
			v := fl.in.View()
			segs := []Seg{lab(i, fl.label, labTok), raw(v), fill(strings.Repeat(" ", max(0, fl.width+1-width(v))), theme.FG, bg)}
			segs = append(segs, m.settingsHint(fl)...)
			rows = append(rows, Row{S: segs, BG: theme.None, Z: zn("set", i, -1)})
			if fl.str == &f.work.Worktrees.PathTemplate {
				rows = append(rows, row(s(padTo("", 24), theme.FG), s("→ "+config.Tilde(f.work.WorktreePath(m.exampleRepoName(), f.work.Worktrees.BranchPrefix+"example")), theme.Dim)))
			}
		case sfRadio:
			segs := []Seg{lab(i, fl.label, labTok)}
			var lines []Row
			for k, o := range fl.opts {
				mark := "( )"
				if *fl.str == o {
					mark = "(•)"
				}
				tok := theme.WT
				switch fl.section {
				case 1:
					tok = theme.Agent
				case 3:
					tok = theme.GH
				}
				item := []Seg{s(mark, tok).z(zn("set", i, k)), s(" "+fl.labels[k], theme.FG).z(zn("set", i, k)), s("   ", theme.FG)}
				if segsWidth(segs)+segsWidth(item) > inner && len(segs) > 1 {
					lines = append(lines, row(segs...))
					segs = []Seg{s(padTo("", 24), theme.FG)}
				}
				segs = append(segs, item...)
			}
			lines = append(lines, row(segs...))
			for k := range lines {
				lines[k].Z = zn("set", i, -1)
			}
			rows = append(rows, lines...)
		case sfCheck:
			for k, p := range fl.checks {
				label := s(padTo("", 24), theme.FG)
				if k == 0 {
					label = lab(i, fl.label, labTok)
				}
				box := "[ ]"
				if *p {
					box = "[x]"
				}
				tok := theme.Git
				switch {
				case fl.section == 1:
					tok = theme.Approve
				case fl.section == 3:
					tok = theme.GH
				}
				mark := " "
				if f.focus == i && fl.sub == k {
					mark = "›"
				}
				rows = append(rows, Row{S: []Seg{label, s(mark, theme.Hi), s(box, tok), s(" "+fl.clabels[k], theme.FG)}, BG: theme.None, Z: zn("set", i, k)})
			}
		case sfTheme:
			rows = append(rows, Row{S: []Seg{lab(i, "theme", theme.Dim), s("· "+m.th.Name, theme.FG), s(" · t cycles it from any screen", theme.Dim)}, BG: theme.None, Z: zn("set", i, -1)})
			rows = append(rows, m.themeCards(inner, f.focus == i)...)
			rows = append(rows, rule(inner, theme.Line))
			rows = append(rows, row(s("spectrum gives every function its own color, in every screen:", theme.Dim)))
			sp := theme.Get("spectrum")
			legend := []struct {
				t   theme.Tok
				txt string
			}{{theme.WT, "worktrees & branches"}, {theme.Agent, "agents & their activity"}, {theme.Git, "local git & file edits"}, {theme.GH, "GitHub, PRs & checks"},
				{theme.Approve, "◈ highlights"}, {theme.Err, "◈ waiting on you, conflicts & failures"}, {theme.OK, "passing & clean"}, {theme.Warn, "hooks & radar warnings"}}
			half := (inner) / 2
			for k := 0; k < len(legend); k += 2 {
				a, b := legend[k], legend[k+1]
				rows = append(rows, row(Seg{T: "██", Hex: sp.Hex(a.t), BG: theme.None}, s(" "+padTo(a.txt, half-3), theme.FG), Seg{T: "██", Hex: sp.Hex(b.t), BG: theme.None}, s(" "+b.txt, theme.FG)))
			}
		}
		if section == 3 && fl.str == &f.work.GitHub.Poll {
			// auth line goes above poll
		}
	}
	if section == 3 {
		auth := row(s(padTo("  auth", 24), theme.Dim), s("✓", theme.OK), s(" signed in through gh auth", theme.FG))
		if ok, _, _ := m.ghStatus(); !ok {
			auth = row(s(padTo("  auth", 24), theme.Dim), s("✗", theme.Err), s(" not signed in · run gh auth login", theme.FG))
		}
		rows = append([]Row{auth}, rows...)
	}
	return rows
}

func (m *Model) settingsHint(fl *sField) []Seg {
	f := m.set
	switch fl.str {
	case &f.work.Worktrees.Root:
		ri := f.rootInfo
		if ri.path == "" {
			return []Seg{s(" checking…", theme.Dim)}
		}
		if filepath.Clean(ri.path) != filepath.Clean(config.ExpandHome(*fl.str)) {
			if _, err := os.Stat(config.ExpandHome(*fl.str)); err != nil {
				return []Seg{s(" ⚠ missing · created on first use", theme.Warn)}
			}
			return []Seg{s(" ✓ exists", theme.OK)}
		}
		if ri.size < 0 {
			return []Seg{s(" ⚠ missing · created on first use", theme.Warn)}
		}
		return []Seg{s(fmt.Sprintf(" ✓ exists · %s · %s", plural(ri.n, "worktree"), humanBytes(ri.size)), theme.OK)}
	case &f.work.Worktrees.BranchPrefix:
		return []Seg{s(" filled in when you press n", theme.Dim)}
	case &f.maxLive:
		return []Seg{s(" more than this wait in a queue", theme.Dim)}
	case &f.work.GitHub.Poll:
		cfg := f.work
		return []Seg{s(fmt.Sprintf(" every %s · ETag cached, unchanged polls don't count against 5,000/h", cfg.PollInterval()), theme.Dim)}
	}
	return nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n/1024)
}

// themeCards renders the five theme cards, each in its own colors.
func (m *Model) themeCards(inner int, focused bool) []Row {
	n := len(theme.Names)
	cw := (inner - (n - 1)) / n
	if cw < 14 {
		var rows []Row
		for _, name := range theme.Names {
			t := theme.Get(name)
			mark := "○"
			if name == m.th.Name {
				mark = "●"
			}
			segs := []Seg{s(mark+" "+padTo(name, 10), theme.FG)}
			for _, k := range t.Swatches() {
				segs = append(segs, Seg{T: "██", Hex: t.Hex(k), BG: theme.None})
			}
			rows = append(rows, Row{S: segs, BG: theme.None, Z: "theme:" + name})
		}
		return rows
	}
	lines := make([][]Seg, 5)
	for i, name := range theme.Names {
		t := theme.Get(name)
		bg := t.Hex(theme.BG)
		ring := theme.Line
		mark := "○"
		if name == m.th.Name {
			ring, mark = theme.Hi, "●"
			if focused {
				ring = theme.Approve
			}
		}
		cell := func(segs ...Seg) []Seg {
			for k := range segs {
				segs[k].HexBG = bg
			}
			w := segsWidth(segs)
			return append(segs, Seg{T: strings.Repeat(" ", max(0, cw-2-w)), HexBG: bg, BG: theme.None})
		}
		top := []Seg{s("┌"+strings.Repeat("─", cw-2)+"┐", ring)}
		mid1 := append([]Seg{s("│", ring)}, append(cell(Seg{T: " " + mark + " " + name, Hex: t.Hex(theme.FG), B: true}), s("│", ring))...)
		var sw []Seg
		sw = append(sw, Seg{T: " "})
		for _, k := range t.Swatches() {
			sw = append(sw, Seg{T: "██", Hex: t.Hex(k)})
		}
		mid2 := append([]Seg{s("│", ring)}, append(cell(sw...), s("│", ring))...)
		mid3 := append([]Seg{s("│", ring)}, append(cell(Seg{T: " ▶ feat ", Hex: t.Hex(theme.WT)}, Seg{T: "✓ 3/3", Hex: t.Hex(theme.OK)}), s("│", ring))...)
		bot := []Seg{s("└"+strings.Repeat("─", cw-2)+"┘", ring)}
		for k, l := range [][]Seg{top, mid1, mid2, mid3, bot} {
			if i > 0 {
				lines[k] = append(lines[k], s(" ", theme.FG))
			}
			lines[k] = append(lines[k], zsegs("theme:"+name, l)...)
		}
	}
	var rows []Row
	for _, l := range lines {
		rows = append(rows, row(l...))
	}
	return rows
}
