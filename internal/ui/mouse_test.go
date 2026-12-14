package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// zoneAt renders a frame and returns where zone id is, failing if absent.
func zoneAt(t *testing.T, m *Model, id string) (int, int) {
	t.Helper()
	m.View()
	for _, z := range m.zones {
		if z.id == id {
			return z.x0, z.y
		}
	}
	t.Fatalf("zone %q not on screen", id)
	return 0, 0
}

func click(m *Model, x, y int) {
	m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
}

func TestZoneMarkersNeverReachTheTerminal(t *testing.T) {
	m := fixture(t)
	for _, size := range [][2]int{{184, 45}, {110, 34}, {90, 30}} {
		m.w, m.h = size[0], size[1]
		for _, sc := range []screen{scrBridge, scrAgents, scrPRs, scrCI} {
			m.scr = sc
			out := m.View()
			if zoneMark.MatchString(out) {
				t.Fatalf("%dx%d screen %d: zone marker left in output", size[0], size[1], sc)
			}
			for i, l := range strings.Split(out, "\n") {
				if w := width(l); w != m.w {
					t.Fatalf("%dx%d screen %d line %d: width %d", size[0], size[1], sc, i, w)
				}
			}
		}
	}
}

func TestClickHeaderTabAndLane(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	x, y := zoneAt(t, m, zf("scr", int(scrPRs)))
	click(m, x+1, y)
	if m.scr != scrPRs {
		t.Fatalf("clicking the PRs tab: screen %d", m.scr)
	}
	x, y = zoneAt(t, m, zf("scr", int(scrBridge)))
	click(m, x, y)
	x, y = zoneAt(t, m, zf("wt", 2))
	click(m, x+3, y)
	if m.sel != 2 {
		t.Fatalf("clicking lane 2 selected %d", m.sel)
	}
}

func TestClickSettingsOptionAndTheme(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	m.openSettings()
	var fi int
	for i, f := range m.set.fields {
		if f.str == &m.set.work.Agents.OpenIn {
			fi = i
		}
	}
	x, y := zoneAt(t, m, zn("set", fi, 1))
	click(m, x, y)
	if got := m.set.work.Agents.OpenIn; got != "tmux-split" {
		t.Fatalf("open sessions in = %q after clicking tmux split", got)
	}
	x, y = zoneAt(t, m, "theme:paper")
	click(m, x+2, y)
	if m.th.Name != "paper" {
		t.Fatalf("theme %q after clicking the paper card", m.th.Name)
	}
	// Clicking a tab leaves Settings and warns that nothing was saved.
	x, y = zoneAt(t, m, zf("scr", int(scrCI)))
	click(m, x, y)
	if m.set != nil || m.scr != scrCI || !m.flashBad {
		t.Fatalf("leaving unsaved settings by click: set=%v scr=%d flash=%q", m.set != nil, m.scr, m.flash)
	}
}

func TestOverlayIsModalForClicks(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	m.ov = confirmOverlay("Q", "sure?", nil)
	x, y := zoneAt(t, m, zf("scr", int(scrCI)))
	click(m, x, y)
	if m.scr == scrCI || m.ov == nil {
		t.Fatal("a click behind an open dialog acted")
	}
	x, y = zoneAt(t, m, "ovkey:n")
	click(m, x, y)
	if m.ov != nil {
		t.Fatal("clicking no did not close the dialog")
	}
}
