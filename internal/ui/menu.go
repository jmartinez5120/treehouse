package ui

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/agent"
	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/hook"
	"github.com/jmartinez5120/treehouse/internal/term"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// ⏎ on a worktree opens this menu: what to do with it, from attaching to its
// agent, to opening it in a new terminal with any AI CLI, to deleting it.

type menuItem struct {
	section  string // a header is drawn when it changes
	key      string // shortcut inside the menu
	label    string
	note     string
	variants []string // ←→ picks one (e.g. a model); "" = the default
	vi       int
	danger   bool
	disabled string // why it can't run now ("" = it can)
	run      func(m *Model, variant string) tea.Cmd
}

type wtMenu struct {
	path, branch string
	items        []menuItem
	sel          int
	sess         []Seg // "session <id> · <model> · <provider>"
}

// cliTool is an AI coding CLI Treehouse can open in a new terminal.
type cliTool struct {
	id, label, bin string
	models         []string // values for --model; "" first = the CLI's default
}

var cliTools = []cliTool{
	{id: "claude-code", label: "Claude Code", bin: "claude", models: []string{"", "opus", "sonnet", "haiku"}},
	{id: "codex", label: "Codex", bin: "codex"},
	{id: "gemini", label: "Gemini CLI", bin: "gemini"},
	{id: "cursor-agent", label: "Cursor Agent", bin: "cursor-agent"},
	{id: "opencode", label: "opencode", bin: "opencode"},
	{id: "copilot", label: "GitHub Copilot CLI", bin: "copilot"},
	{id: "amp", label: "Amp", bin: "amp"},
	{id: "aider", label: "Aider", bin: "aider"},
	{id: "qwen", label: "Qwen Code", bin: "qwen"},
	{id: "goose", label: "Goose", bin: "goose"},
	{id: "crush", label: "Crush", bin: "crush"},
}

// installedCLIs are the AI CLIs on PATH (looked up once per run).
func (m *Model) installedCLIs() []cliTool {
	if m.clis == nil {
		m.clis = []cliTool{}
		for _, t := range cliTools {
			bin := t.bin
			if t.id == "claude-code" {
				if f := strings.Fields(m.cfg.Agents.ClaudeCommand); len(f) > 0 {
					bin = f[0]
				}
			}
			if t.id == "codex" {
				if f := strings.Fields(m.cfg.Agents.CodexCommand); len(f) > 0 {
					bin = f[0]
				}
			}
			if _, err := exec.LookPath(config.ExpandHome(bin)); err == nil {
				m.clis = append(m.clis, t)
			}
		}
	}
	return m.clis
}

// cliCommand is the command line that starts tool with model ("" = default).
func (m *Model) cliCommand(t cliTool, model string) string {
	var c string
	switch t.id {
	case "claude-code", "codex":
		c = m.agentCommand(t.id, "", false)
	default:
		c = t.bin
	}
	if model != "" {
		c = withModel(c, model)
	}
	return c
}

// withModel replaces any --model in c with model.
func withModel(c, model string) string {
	f := strings.Fields(c)
	var out []string
	for i := 0; i < len(f); i++ {
		switch {
		case f[i] == "--model" && i+1 < len(f):
			i++
		case strings.HasPrefix(f[i], "--model="):
		default:
			out = append(out, f[i])
		}
	}
	if len(out) == 0 {
		return c
	}
	// Flags go right after the program, before any subcommand or argument.
	return strings.Join(append([]string{out[0], "--model", model}, out[1:]...), " ")
}

func revealLabel() string {
	if runtime.GOOS == "darwin" {
		return "reveal in Finder"
	}
	return "open the folder"
}

// openMenu builds the menu for a worktree.
func (m *Model) openMenu(w *WT) {
	if w == nil {
		return
	}
	path, branch := w.Path, w.Branch
	name := firstNonEmpty(branch, "(detached)")
	var items []menuItem
	add := func(it menuItem) { items = append(items, it) }

	// AGENT ─ the session Treehouse runs (or watches) here.
	sess := m.sessionFor(path)
	pane, hasPane := m.paneFor(path)
	_ = pane
	agentSec := "AGENT"
	switch {
	case hasPane:
		where := "switches to its tmux window"
		if !term.Inside() {
			where = "takes this terminal · tmux prefix + d comes back"
		}
		add(menuItem{section: agentSec, key: "a", label: "attach to the running agent", note: where,
			run: func(m *Model, _ string) tea.Cmd { return m.attach(path, branch) }})
		add(menuItem{section: agentSec, key: "F", label: "show its terminal", note: "the tab its tmux is open in · Treehouse stays where it is",
			run: func(m *Model, _ string) tea.Cmd { return m.showTerminal(m.wtByPath(path)) }})
	case sess != nil && sess.live():
		add(menuItem{section: agentSec, key: "a", label: "show its terminal", note: "selects the tab it runs in and raises the window · F from anywhere",
			run: func(m *Model, _ string) tea.Cmd { return m.showTerminal(m.wtByPath(path)) }})
	default:
		prov := providerLabel(m.cfg.Agents.DefaultProvider)
		note := "in Treehouse's tmux · ⏎ on the lane attaches"
		if m.cfg.Agents.OpenIn == "built-in" || !term.Available() {
			note = "takes this terminal until it exits"
		}
		add(menuItem{section: agentSec, key: "a", label: "start " + prov + " here", note: note,
			run: func(m *Model, _ string) tea.Cmd { return m.attach(path, branch) }})
	}
	if hasPane || (sess != nil && sess.live()) {
		it := menuItem{section: agentSec, key: "i", label: "message the agent",
			run: func(m *Model, _ string) tea.Cmd {
				m.msgFocus = true
				return m.msgIn.Focus()
			}}
		if !hasPane {
			it.disabled = "only agents Treehouse opened can be typed into"
		}
		add(it)
	}
	if hasPane {
		add(menuItem{section: agentSec, key: "x", label: "stop the agent", note: "closes its tmux pane",
			run: func(m *Model, _ string) tea.Cmd { return m.killAgent(path, branch) }})
	}

	// The session id: to resume it anywhere, or tell sessions apart.
	past := m.pastFor(path)
	curID, curProv := "", ""
	if sess != nil {
		curID, curProv = sess.ID, sess.Provider
	} else if len(past) > 0 {
		curID, curProv = past[0].ID, past[0].Provider
	}
	if curID != "" && (curProv == "claude-code" || curProv == "codex") {
		id := curID
		add(menuItem{section: agentSec, key: "Y", label: "copy the session id", note: shortID(id),
			run: func(m *Model, _ string) tea.Cmd { return copyText(id) }})
	}

	// RESUME ─ continue an earlier session where it left off.
	ckey := "c"
	for _, p := range past {
		p := p
		variants := []string{"new terminal", "here"}
		if hasPane {
			variants = variants[:1] // this worktree's pane belongs to a running agent
		}
		label := p.Provider + " " + shortID(p.ID)
		note := firstNonEmpty(shortModelName(p.Model), "model ?") + " · " + ago(p.Last) + " ago"
		if p.Title != "" {
			note += " · “" + truncate(p.Title, 32) + "”"
		}
		it := menuItem{section: "RESUME A SESSION", label: label, note: note, variants: variants,
			run: func(m *Model, v string) tea.Cmd { return m.resume(path, branch, name, p, v == "here") }}
		tracked := m.sessionByID(p.Provider, p.ID)
		if tracked == nil && time.Since(p.Last) < 5*time.Minute {
			// Written to moments ago by a session Treehouse doesn't track:
			// it may be open in some terminal; resuming would run it twice.
			note = "⚠ active " + ago(p.Last) + " ago · may still be open · " + note
		}
		if live := tracked; live != nil && live.live() {
			it.disabled = "running now · a attaches"
			if !hasPane {
				it.disabled = "running now in its own terminal"
			}
			it.variants = nil
		} else if ckey != "" {
			it.key, ckey = ckey, "" // c: continue the latest
		}
		add(it)
	}

	// NEW TERMINAL ─ a separate window, with a shell or any AI CLI.
	tsec := "OPEN IN A NEW TERMINAL · " + term.TerminalLabel(m.cfg.Agents.Terminal)
	if t, ok := m.termTheme(path); ok {
		add(menuItem{section: tsec, key: "T", label: "terminal theme: " + t.Name, note: t.Kind + " · " + t.Note + " · ⏎ change",
			run: func(m *Model, _ string) tea.Cmd {
				m.openThemePick(path, t.Name, func(n string) { m.setTermTheme(path, n) }, func() { m.openMenu(m.wtByPath(path)) })
				return nil
			}})
	}
	add(menuItem{section: tsec, key: "t", label: "shell", note: "your $SHELL in the worktree",
		run: func(m *Model, _ string) tea.Cmd { return m.openTerminal(path, name, "", "shell") }})
	for i, t := range m.installedCLIs() {
		t := t
		key := ""
		if i < 9 {
			key = fmt.Sprint(i + 1)
		}
		var variants []string
		for _, md := range t.models {
			variants = append(variants, firstNonEmpty(md, "default"))
		}
		add(menuItem{section: tsec, key: key, label: t.label, variants: variants,
			run: func(m *Model, v string) tea.Cmd {
				model := v
				if v == "default" {
					model = ""
				}
				if t.id == "claude-code" {
					// So the new session reports its state to the Bridge.
					if err := hook.InstallWorktree(path); err != nil {
						m.setFlash("could not install Claude Code hooks: "+err.Error(), true)
					}
				}
				label := t.label
				if model != "" {
					label += " (" + model + ")"
				}
				return m.openTerminal(path, name, m.cliCommand(t, model), label)
			}})
	}
	if len(m.installedCLIs()) == 0 {
		add(menuItem{section: tsec, label: "AI CLIs", disabled: "none found on PATH (claude, codex, gemini, …)"})
	}

	// WORKTREE ─ the files and the branch.
	wsec := "WORKTREE"
	add(menuItem{section: wsec, key: "o", label: "open in $EDITOR",
		run: func(m *Model, _ string) tea.Cmd { return m.openEditor(w) }})
	add(menuItem{section: wsec, key: "f", label: revealLabel(),
		run: func(m *Model, _ string) tea.Cmd { return openURL(path) }})
	add(menuItem{section: wsec, key: "y", label: "copy the path", note: config.Tilde(path),
		run: func(m *Model, _ string) tea.Cmd { return copyText(path) }})
	if !w.IsMain && branch != "" {
		if p := m.prFor(w); p != nil {
			add(menuItem{section: wsec, key: "p", label: fmt.Sprintf("open PR #%d", p.Number), note: "in the browser",
				run: func(m *Model, _ string) tea.Cmd { return openURL(p.URL) }})
		} else {
			wt := *w
			it := menuItem{section: wsec, key: "p", label: "push and open a PR", note: "against " + w.R.git.Base,
				run: func(m *Model, _ string) tea.Cmd { return m.pushAndOpenPR(&wt) }}
			if w.R.ghc == nil {
				it.disabled = "GitHub is not connected for " + w.R.repo.Name
			}
			add(it)
		}
		add(menuItem{section: wsec, key: "r", label: "rebase onto " + w.R.git.Base, note: "aborted cleanly on conflict",
			run: func(m *Model, _ string) tea.Cmd { return m.rebase(path, branch) }})
		add(menuItem{section: wsec, key: "m", label: "merge " + w.R.git.Base + " in", note: "aborted cleanly on conflict",
			run: func(m *Model, _ string) tea.Cmd { return m.mergeBase(path, branch) }})
	}

	// REPOSITORY ─ stop watching it (nothing on disk changes).
	if r := w.R; r != nil {
		add(menuItem{section: "REPOSITORY · " + r.repo.Name, key: "R", label: "remove " + r.label() + " from Treehouse",
			note: "stops watching it · nothing on disk changes",
			run:  func(m *Model, _ string) tea.Cmd { m.confirmRemoveRepo(r); return nil }})
	}

	// DELETE ─ never the repository's own checkout.
	if !w.IsMain {
		risk := m.deleteRisk(w)
		keeps := "keeps branch " + name
		if branch == "" {
			keeps = "it is on no branch"
		}
		add(menuItem{section: "DELETE", key: "d", label: "delete the worktree", note: keeps, danger: true,
			run: func(m *Model, _ string) tea.Cmd { m.confirmDelete(path, branch, false, risk); return nil }})
		all := "delete the worktree and branch " + name
		if branch == "" {
			all = "delete the worktree and everything made from it"
		}
		add(menuItem{section: "DELETE", key: "D", label: all, danger: true,
			run: func(m *Model, _ string) tea.Cmd { m.confirmDelete(path, branch, true, risk); return nil }})
	}

	title := name
	if w.R != nil && len(m.repos) > 1 {
		title = w.R.repo.Name + " · " + name
	}
	var sessSegs []Seg
	if curID != "" {
		model := ""
		if sess != nil {
			model = sess.Model
		}
		for _, p := range past {
			if p.ID == curID && model == "" {
				model = p.Model
			}
		}
		lab := "session "
		if sess == nil || !sess.live() {
			lab = "last session "
		}
		sessSegs = []Seg{s(lab, theme.Dim), s(curID, theme.FG), s(" · ", theme.Dim), s(firstNonEmpty(model, "model unknown"), theme.Agent), s(" · "+curProv, theme.Dim)}
	}
	m.ov = &overlay{kind: ovMenu, title: strings.ToUpper(title), border: theme.Hi,
		menu: &wtMenu{path: path, branch: branch, items: items, sess: sessSegs}}
	// Start on the first item that can run.
	for i, it := range items {
		if it.disabled == "" {
			m.ov.menu.sel = i
			break
		}
	}
}

// landed: the worktree's commits all reached its base, squash merges too.
func (m *Model) landed(w *WT) bool {
	if w.R == nil || w.Branch == "" {
		return false
	}
	base := firstNonEmpty(w.R.git.BaseRef, w.R.git.Base)
	return base != "" && git.Landed(w.R.repo.Root, base, w.Branch)
}

// deleteRisk says what deleting the worktree loses or overrides.
func (m *Model) deleteRisk(w *WT) string {
	var parts []string
	if mod, unt, _ := w.Status.Counts(); mod+unt > 0 {
		parts = append(parts, plural(mod+unt, "uncommitted file")+" will be lost")
	}
	if w.Status.Upstream == "" && w.Ahead > 0 && !m.landed(w) {
		parts = append(parts, plural(w.Ahead, "commit")+" never pushed or merged")
	}
	if s := m.sessionFor(w.Path); s != nil && s.live() {
		parts = append(parts, "its agent is still running")
	}
	if w.Locked {
		parts = append(parts, w.LockNote()+" (deleting overrides the lock)")
	}
	return strings.Join(parts, " · ")
}

func (m *Model) confirmDelete(path, branch string, withBranch bool, risk string) {
	q := "Delete the worktree " + config.Tilde(path) + "?"
	if withBranch && branch != "" {
		q = "Delete the worktree " + config.Tilde(path) + " and its local branch " + branch + "?"
	} else if branch != "" {
		q += " The branch " + branch + " stays."
	}
	ov := confirmOverlay("DELETE WORKTREE", q, func(m *Model) tea.Cmd { return m.removeWorktreeAnd(path, branch, withBranch, true) })
	if risk != "" {
		ov.lines = append(ov.lines, "⚠ "+risk+".")
	}
	ov.lines = append(ov.lines, m.subLines(path, withBranch)...)
	ov.border = theme.Err
	m.ov = ov
}

// subLines lists the sub-worktrees that deleting path takes along, each with
// what would be lost.
func (m *Model) subLines(path string, withBranch bool) []string {
	subs := m.descendants(path)
	if len(subs) == 0 {
		return nil
	}
	what := "their branches too"
	if !withBranch {
		what = "their branches stay"
	}
	out := []string{"", "Its " + plural(len(subs), "sub-worktree") + " go with it (" + what + "):"}
	for i := len(subs) - 1; i >= 0; i-- { // the order they show in
		c := subs[i]
		line := "  └ " + firstNonEmpty(c.Branch, filepath.Base(c.Path))
		if r := m.deleteRisk(c); r != "" {
			line += " · ⚠ " + r
		} else {
			line += " · nothing to lose"
		}
		out = append(out, line)
	}
	return out
}

// openTerminal opens a new terminal window in path running command.
func (m *Model) openTerminal(path, name, command, label string) tea.Cmd {
	t := m.cfg.Agents.Terminal
	where := term.TerminalLabel(t)
	st := m.termStyle(path)
	return func() tea.Msg {
		if err := term.OpenWindow(t, path, windowName(name), command, st); err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: "opened " + label + " in " + name + " · new " + where + " window", refresh: true}
	}
}

// copyText puts text on the clipboard.
func copyText(text string) tea.Cmd {
	return func() tea.Msg {
		for _, c := range [][]string{{"pbcopy"}, {"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "-b", "-i"}} {
			if _, err := exec.LookPath(c[0]); err != nil {
				continue
			}
			cmd := exec.Command(c[0], c[1:]...)
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err == nil {
				return doneMsg{text: "copied " + config.Tilde(text)}
			}
		}
		return doneMsg{err: fmt.Errorf("no clipboard tool found · the path is %s", text)}
	}
}

func (m *Model) menuRows(inner int) []Row {
	mn := m.ov.menu
	var rows []Row
	if w := m.wtByPath(mn.path); w != nil {
		state := m.laneState(w)
		segs := []Seg{s(config.Tilde(mn.path)+"  ", theme.Dim)}
		rows = append(rows, row(append(segs, m.badge(state)...)...))
	}
	if mn.sess != nil {
		rows = append(rows, row(mn.sess...))
	}
	if t, ok := m.termTheme(mn.path); ok && m.cfg.Agents.ColorTerminals {
		segs := append([]Seg{s("terminal ", theme.Dim)}, m.swatch(mn.path)...)
		segs = append(segs, sb(t.Name, theme.FG), s("  ", theme.FG))
		segs = append(append(segs, themePreview(t)...), s("   ", theme.FG), sb("T", theme.Hi), s(" change", theme.Dim))
		rows = append(rows, Row{S: segs, BG: theme.None, Z: "ovkey:T"}) // a click opens the picker
	}
	section := ""
	lw := 0
	for _, it := range mn.items {
		lw = max(lw, width(it.label))
	}
	lw = min(lw+2, 34)
	for i, it := range mn.items {
		if it.section != section {
			section = it.section
			tok := theme.Dim
			if strings.HasPrefix(section, "DELETE") {
				tok = theme.Err
			}
			rows = append(rows, blank(), row(sb(section, tok)))
		}
		bg, mark := theme.None, "  "
		if i == mn.sel {
			bg, mark = theme.Sel, "▶ "
		}
		ltok := theme.FG
		switch {
		case it.disabled != "":
			ltok = theme.Dim
		case it.danger:
			ltok = theme.Err
		case i == mn.sel:
			ltok = theme.Hi
		}
		segs := []Seg{s(mark, theme.Hi), sb(padTo(it.key, 2), theme.Hi), sb(padTo(it.label, lw), ltok)}
		if len(it.variants) > 1 {
			for k, v := range it.variants {
				if k == it.vi {
					segs = append(segs, fillb(" "+v+" ", theme.On, theme.Hi))
				} else {
					segs = append(segs, s(" "+v+" ", theme.Dim))
				}
			}
		}
		switch {
		case it.disabled != "":
			segs = append(segs, s("  "+it.disabled, theme.Dim))
		case it.note != "":
			segs = append(segs, s("  "+it.note, theme.Dim))
		}
		rows = append(rows, Row{S: segs, BG: bg, Z: zf("ovmenu", i)})
	}
	rows = append(rows, blank())
	key := func(k, id, label string) []Seg {
		return []Seg{sb(k, theme.Hi).z("ovkey:" + id), s(" "+label+"   ", theme.Dim).z("ovkey:" + id)}
	}
	var hint []Seg
	hint = append(hint, key("↑↓", "", "select")...)
	hint = append(hint, key("←→", "", "model / where")...)
	hint = append(hint, key("⏎", "enter", "run")...)
	hint = append(hint, key("esc", "esc", "close")...)
	hint = append(hint, key("M", "M", "select text")...)
	rows = append(rows, row(append(hint, s("· or press an item's key", theme.Dim))...))
	return rows
}

func (m *Model) menuKey(k tea.KeyMsg) tea.Cmd {
	mn := m.ov.menu
	n := len(mn.items)
	move := func(d int) {
		for step := 0; step < n; step++ {
			mn.sel = (mn.sel + d + n) % n
			if mn.items[mn.sel].disabled == "" {
				return
			}
		}
	}
	switch k.String() {
	case "esc", "q":
		m.ov = nil
		return nil
	case "up", "k":
		move(-1)
		return nil
	case "down", "j", "tab":
		move(1)
		return nil
	case "left", "h", "right", "l":
		it := &mn.items[mn.sel]
		if len(it.variants) > 1 {
			d := 1
			if k.String() == "left" || k.String() == "h" {
				d = -1
			}
			it.vi = (it.vi + d + len(it.variants)) % len(it.variants)
		}
		return nil
	case "enter", " ":
		return m.runMenuItem(mn.sel)
	}
	for i, it := range mn.items {
		if it.key != "" && it.key == k.String() {
			mn.sel = i
			return m.runMenuItem(i)
		}
	}
	return nil
}

func (m *Model) runMenuItem(i int) tea.Cmd {
	mn := m.ov.menu
	if i < 0 || i >= len(mn.items) {
		return nil
	}
	it := mn.items[i]
	if it.disabled != "" {
		m.setFlash(it.disabled, false)
		return nil
	}
	m.ov = nil // the item may open its own pop-up
	v := ""
	if len(it.variants) > 0 {
		v = it.variants[it.vi]
	}
	return it.run(m, v)
}

// menuClick selects an item; a click on the selected item runs it.
func (m *Model) menuClick(i int) tea.Cmd {
	mn := m.ov.menu
	if i < 0 || i >= len(mn.items) {
		return nil
	}
	if i != mn.sel {
		mn.sel = i
		return nil
	}
	return m.runMenuItem(i)
}

// pastFor lists the sessions that ran in a worktree, newest first: what
// the CLIs keep on disk, plus sessions Treehouse is tracking right now.
func (m *Model) pastFor(path string) []agent.Past {
	past := agent.PastSessions(path, 30*24*time.Hour, 6)
	have := map[string]bool{}
	for _, p := range past {
		have[p.Provider+":"+p.ID] = true
	}
	for _, s := range m.sessions {
		if s.Worktree != path || (s.Provider != "claude-code" && s.Provider != "codex") || s.ID == "" {
			continue
		}
		if !have[s.Provider+":"+s.ID] {
			past = append(past, agent.Past{Provider: s.Provider, ID: s.ID, Model: s.Model, Last: firstTime(s.LastEvent, s.Started)})
		}
	}
	for _, p := range past {
		// Sessions restored from history may not know their model yet.
		if s := m.sessionByID(p.Provider, p.ID); s != nil && s.Model == "" && p.Model != "" {
			s.Model = p.Model
		}
	}
	sort.SliceStable(past, func(i, j int) bool { return past[i].Last.After(past[j].Last) })
	if len(past) > 5 {
		past = past[:5]
	}
	return past
}

// resume continues a session: in a new terminal window, or in Treehouse's
// tmux like a fresh agent (queued past the live limit, hooks installed).
func (m *Model) resume(path, branch, name string, p agent.Past, here bool) tea.Cmd {
	if here {
		return m.launch(path, branch, &Launch{Provider: p.Provider, Resume: p.ID}, nil)
	}
	if p.Provider == "claude-code" {
		if err := hook.InstallWorktree(path); err != nil {
			m.setFlash("could not install Claude Code hooks: "+err.Error(), true)
		}
	}
	return m.openTerminal(path, name, m.resumeCommand(p.Provider, p.ID), "resumed "+providerName(p.Provider)+" "+shortID(p.ID))
}

// sessionByID finds a tracked session by provider and id (keys vary: hooks
// use provider:id, launches and transcripts their own).
func (m *Model) sessionByID(provider, id string) *Session {
	for _, s := range m.sessions {
		if s.Provider == provider && s.ID == id {
			return s
		}
	}
	return nil
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// shortModelName is "opus" for claude-opus-5-5; other models as they are.
func shortModelName(model string) string {
	return (&Session{Model: model}).shortModel()
}

func truncate(t string, n int) string {
	r := []rune(t)
	if len(r) <= n {
		return t
	}
	return string(r[:n-1]) + "…"
}
