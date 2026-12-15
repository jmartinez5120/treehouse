package ui

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// Click zones.
//
// While a frame renders, clickable text is wrapped in zero-width markers
// (ESC[n;1z … ESC[n;2z, a CSI sequence terminals ignore and the ansi width
// functions count as zero). Panes are joined, truncated and overlaid with the
// markers inside them, so after the frame is assembled one pass finds where
// each zone ended up on screen and strips the markers. A click is matched
// against those positions; nested zones resolve to the innermost one.
//
// Zone ids name what a click does:
//
//	key:<k>       act as if key k were pressed (footer, buttons, hints)
//	scr:<n>       switch to screen n
//	wt:<i>        select worktree lane i          ag:<i>  agent session i
//	pr:<i>        select pull request row i       ci:<i>  CI run row i
//	msg           focus the message-the-agent input
//	set:<f>:<o>   Settings field f (o: option / checkbox, -1 = focus only)
//	theme:<name>  pick a theme card
//	nw:<f>:<o>    New worktree field f (o as for set)

type zoneReg struct {
	ids []string
	idx map[string]int
}

func (z *zoneReg) reset() { z.ids, z.idx = z.ids[:0], map[string]int{} }

func (z *zoneReg) wrap(id, s string) string {
	if id == "" || s == "" {
		return s
	}
	if z.idx == nil {
		z.idx = map[string]int{}
	}
	n, ok := z.idx[id]
	if !ok {
		n = len(z.ids)
		z.ids = append(z.ids, id)
		z.idx[id] = n
	}
	ns := strconv.Itoa(n)
	return "\x1b[" + ns + ";1z" + s + "\x1b[" + ns + ";2z"
}

type zone struct {
	id     string
	y      int
	x0, x1 int // [x0, x1)
}

var zoneMark = regexp.MustCompile(`\x1b\[(\d+);([12])z`)

// scanZones finds every zone's screen position in the assembled frame and
// returns the frame without markers. Unbalanced markers (a zone cut by an
// overlay) are dropped.
func scanZones(lines []string, ids []string) ([]string, []zone) {
	var zs []zone
	out := make([]string, len(lines))
	for y, l := range lines {
		if !strings.Contains(l, "z") || !strings.Contains(l, "\x1b[") {
			out[y] = l
			continue
		}
		ms := zoneMark.FindAllStringSubmatchIndex(l, -1)
		if len(ms) == 0 {
			out[y] = l
			continue
		}
		open := map[int][]int{}
		col, pos := 0, 0
		var b strings.Builder
		for _, mt := range ms {
			seg := l[pos:mt[0]]
			col += ansi.StringWidth(seg)
			b.WriteString(seg)
			pos = mt[1]
			n, _ := strconv.Atoi(l[mt[2]:mt[3]])
			if l[mt[4]:mt[5]] == "1" {
				open[n] = append(open[n], col)
				continue
			}
			st := open[n]
			if len(st) == 0 || n >= len(ids) {
				continue
			}
			x0 := st[len(st)-1]
			open[n] = st[:len(st)-1]
			if col > x0 {
				zs = append(zs, zone{id: ids[n], y: y, x0: x0, x1: col})
			}
		}
		b.WriteString(l[pos:])
		out[y] = b.String()
	}
	return out, zs
}

// hit returns the innermost zone under (x, y).
func hit(zs []zone, x, y int) string {
	best, bw := "", 1<<30
	for _, z := range zs {
		if z.y == y && x >= z.x0 && x < z.x1 && z.x1-z.x0 < bw {
			best, bw = z.id, z.x1-z.x0
		}
	}
	return best
}

// keyMsg builds the KeyMsg a key name stands for.
func keyMsg(k string) tea.KeyMsg {
	named := map[string]tea.KeyType{
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
		"space": tea.KeySpace, "ctrl+s": tea.KeyCtrlS, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
	}
	if t, ok := named[k]; ok {
		return tea.KeyMsg{Type: t}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

// keyName maps a footer / hint label to the key it names ("" = not clickable).
func keyName(label string) string {
	switch label {
	case "⏎":
		return "enter"
	case "^s":
		return "ctrl+s"
	case "esc", "tab", "space":
		return label
	case "←↑↓→", "↑↓", "g/G":
		return ""
	}
	if strings.HasPrefix(label, "⏎ ") {
		return "enter"
	}
	return label
}

func (m *Model) onMouse(msg tea.MouseMsg) tea.Cmd {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if msg.Action == tea.MouseActionPress {
			return m.onKey(keyMsg("up"))
		}
		return nil
	case tea.MouseButtonWheelDown:
		if msg.Action == tea.MouseActionPress {
			return m.onKey(keyMsg("down"))
		}
		return nil
	case tea.MouseButtonLeft:
	default:
		return nil
	}
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	id := hit(m.zones, msg.X, msg.Y)
	if m.ov != nil {
		// Overlays are modal: only their own buttons act.
		if strings.HasPrefix(id, "ovkey:") {
			return m.onKey(keyMsg(strings.TrimPrefix(id, "ovkey:")))
		}
		if strings.HasPrefix(id, "ovtheme:") && m.ov.kind == ovThemes {
			n, _ := strconv.Atoi(strings.TrimPrefix(id, "ovtheme:"))
			return m.themeClick(n)
		}
		if strings.HasPrefix(id, "ovmenu:") && m.ov.kind == ovMenu {
			n, _ := strconv.Atoi(strings.TrimPrefix(id, "ovmenu:"))
			return m.menuClick(n)
		}
		if strings.HasPrefix(id, "ovbrowse:") && m.ov.kind == ovBrowse {
			n, _ := strconv.Atoi(strings.TrimPrefix(id, "ovbrowse:"))
			return m.browseClick(n)
		}
		if strings.HasPrefix(id, "ovrepo:") && m.ov.kind == ovRepos {
			n, _ := strconv.Atoi(strings.TrimPrefix(id, "ovrepo:"))
			m.ov.sel = n
		}
		return nil
	}
	if id == "" {
		return nil
	}
	kind, arg, _ := strings.Cut(id, ":")
	n, _ := strconv.Atoi(arg)
	switch kind {
	case "key":
		return m.onKey(keyMsg(arg))
	case "onboard":
		m.openAdd()
		return nil
	case "repos":
		m.openRepos()
		return nil
	case "scr":
		if m.nw != nil {
			return nil
		}
		return m.goScreen(screen(n))
	case "wt":
		m.msgBlur()
		if m.sel == n {
			// A click on the selected lane opens its menu.
			m.openMenu(m.selectedWT())
			return nil
		}
		m.sel = n
	case "ag":
		m.agSel = n
	case "agkey": // agkey:<i>:<key> — act on session i
		i, k, _ := strings.Cut(arg, ":")
		m.agSel, _ = strconv.Atoi(i)
		return m.onKey(keyMsg(k))
	case "pr":
		m.prSel = n
	case "ci":
		m.ciSel = n
		return m.ensureCILogs()
	case "msg":
		if m.selectedWT() != nil {
			m.msgFocus = true
			return m.msgIn.Focus()
		}
	case "set":
		return m.clickSetting(arg)
	case "theme":
		if m.set != nil {
			m.setTheme(arg)
			m.set.work.Theme = m.th.Name
			for i, f := range m.set.fields {
				if f.kind == sfTheme {
					m.setFocus(i)
				}
			}
		}
	case "nw":
		return m.clickNW(arg)
	case "nwsettings":
		m.nw = nil
		return m.openSettings()
	case "nexttheme":
		m.setTheme(theme.Next(m.th.Name))
		if m.set != nil {
			m.set.work.Theme = m.th.Name
		} else if m.nw == nil {
			_ = config.Save(m.cfg)
		}
	}
	return nil
}

func (m *Model) msgBlur() {
	if m.msgFocus {
		m.msgFocus = false
		m.msgIn.Blur()
	}
}

// goScreen switches screens from a click; leaving Settings unsaved says so.
func (m *Model) goScreen(to screen) tea.Cmd {
	m.msgBlur()
	if m.set != nil {
		if to == scrSettings {
			return nil
		}
		f := m.set
		dirty := !reflect.DeepEqual(f.work, f.orig)
		m.setTheme(f.orig.Theme)
		m.set = nil
		if dirty {
			m.setFlash("settings not saved · , then ⏎ to save", true)
		}
	}
	switch to {
	case scrSettings:
		return m.openSettings()
	case scrCI:
		m.scr = scrCI
		return m.ensureCILogs()
	}
	m.scr, m.zoom = to, false
	return nil
}

func twoInts(arg string) (int, int) {
	a, b, _ := strings.Cut(arg, ":")
	x, _ := strconv.Atoi(a)
	y, err := strconv.Atoi(b)
	if err != nil {
		y = -1
	}
	return x, y
}

func (m *Model) clickSetting(arg string) tea.Cmd {
	f := m.set
	if f == nil {
		return nil
	}
	i, o := twoInts(arg)
	if i < 0 || i >= len(f.fields) {
		return nil
	}
	m.setFocus(i)
	fl := f.fields[i]
	switch fl.kind {
	case sfRadio:
		if o >= 0 && o < len(fl.opts) {
			*fl.str = fl.opts[o]
		}
	case sfCheck:
		if o >= 0 && o < len(fl.checks) {
			fl.sub = o
			*fl.checks[o] = !*fl.checks[o]
		}
	}
	return nil
}

func (m *Model) clickNW(arg string) tea.Cmd {
	nw := m.nw
	if nw == nil {
		return nil
	}
	fi, o := twoInts(arg)
	f := nwField(fi)
	visible := false
	for _, x := range nw.fields() {
		if x == f {
			visible = true
		}
	}
	if !visible {
		return nil
	}
	nw.focus = f
	m.nwFocus()
	if f == fTheme {
		m.nwPickTheme()
		return nil
	}
	if f == fRepo {
		// A click on the field opens the list; on an entry, picks it.
		switch {
		case nw.pick != nil && o >= 0:
			m.pickRepo(o)
		case nw.pick != nil:
			nw.pick = nil
		case len(m.repos) > 1:
			m.openRepoPick()
		}
		return nil
	}
	nw.pick = nil
	switch {
	case f == fBase:
		nw.baseIdx = (nw.baseIdx + 1) % len(nw.bases)
	case f == fProvider:
		if o >= 0 && o < len(providers) {
			nw.provider = o
		}
	case f == fAuto:
		nw.auto = !nw.auto
	case f >= fSetup0 && f <= fSetup2:
		if it := &nw.setup[f-fSetup0]; it.ok {
			it.on = !it.on
		}
	}
	return nil
}

// zf / zn build zone ids.
func zf(kind string, i int) string    { return kind + ":" + strconv.Itoa(i) }
func zn(kind string, i, o int) string { return kind + ":" + strconv.Itoa(i) + ":" + strconv.Itoa(o) }
func zsegs(id string, segs []Seg) []Seg {
	for i := range segs {
		segs[i].Z = id
	}
	return segs
}
