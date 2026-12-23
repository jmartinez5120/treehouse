package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// withSides gives the feat/oauth-pkce lane branches of its own: merged, open
// with failing checks, draft in conflict, and one never pushed.
func withSides(m *Model) *WT {
	r := m.repos[0]
	check := func(c string) []gh.Check { return []gh.Check{{Name: "unit", Status: "COMPLETED", Conclusion: c}} }
	r.gh.PRs = append(r.gh.PRs,
		gh.PR{Number: 98, Branch: "feat/reconnect-jitter", State: "MERGED", Checks: check("SUCCESS")},
		gh.PR{Number: 99, Branch: "fix/drain", State: "OPEN", Checks: check("FAILURE"), ReviewDecision: "APPROVED"},
		gh.PR{Number: 100, Branch: "fix/gap", Base: "main", State: "OPEN", Draft: true, Mergeable: "CONFLICTING"})
	w := &r.git.WTs[1]
	w.Side = []SideBranch{{Name: "fix/drain"}, {Name: "fix/gap"}, {Name: "spike/y", Ahead: 2}, {Name: "feat/reconnect-jitter"}}
	return w
}

// Each branch made in a worktree has its own line: its name and its PR's
// full status, in the same words and colors as the lane's own PR.
func TestLaneListsEveryBranchWithItsPR(t *testing.T) {
	m := fixture(t)
	w := withSides(m)
	text := func(r Row) string {
		var b strings.Builder
		for _, x := range r.S {
			b.WriteString(x.T)
		}
		return b.String()
	}
	var got []string
	for _, r := range m.sideLines(w, 60, theme.None) {
		got = append(got, text(r))
	}
	want := []string{
		"⑂ fix/drain PR #99 · ✗ 0/1 · ✓ approved",
		"⑂ fix/gap PR #100 draft · ✗ conflicts w/ main",
		"⑂ spike/y ↑2 local",
		"⑂ feat/reconnect-jitter PR #98 MERGED · ✓ 1/1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Too narrow for both: the status goes under the name, never cut off.
	got = nil
	for _, r := range m.sideLines(w, 36, theme.None) {
		if n := segsWidth(r.S); n > 36 {
			t.Errorf("%q is %d wide", text(r), n)
		}
		got = append(got, text(r))
	}
	if s := strings.Join(got, "\n"); !strings.Contains(s, "⑂ feat/reconnect-jitter\n  PR #98 MERGED · ✓ 1/1") {
		t.Errorf("narrow lane:\n%s", s)
	}
}

// Lanes differ in height, so the list scrolls by rows: whichever lane is
// selected is on screen, title and branches.
func TestSelectedLaneIsShownWhateverItsHeight(t *testing.T) {
	for _, size := range [][2]int{{184, 45}, {130, 24}, {184, 20}, {90, 30}} {
		m := fixture(t)
		m.w, m.h = size[0], size[1]
		withSides(m)
		for i, w := range m.lanes() {
			m.sel = i
			out := checkFrame(t, m, fmt.Sprintf("%v sel %d", size, i))
			if !strings.Contains(out, "▶ "+w.Branch) {
				t.Errorf("%v: %s is selected but not on screen", size, w.Branch)
			}
			if len(w.Side) > 0 && size[1] >= 24 && size[0] > 90 && !strings.Contains(out, "PR #98 MERGED") {
				t.Errorf("%v: the selected lane's last branch is cut off", size)
			}
		}
	}
	// Taller than the pane: it says what is missing.
	m := fixture(t)
	m.w, m.h = 184, 20
	w := withSides(m)
	for i := 0; i < 20; i++ {
		w.Side = append(w.Side, SideBranch{Name: fmt.Sprintf("wip/%d", i)})
	}
	for i, l := range m.lanes() {
		if l.Path == w.Path {
			m.sel = i
		}
	}
	if out := checkFrame(t, m, "tall"); !strings.Contains(out, "more lines") {
		t.Error("a lane that does not fit is cut without a word")
	}
}
