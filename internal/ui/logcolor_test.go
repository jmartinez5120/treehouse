package ui

import (
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

func segOf(t *testing.T, segs []Seg, text string) Seg {
	t.Helper()
	for _, x := range segs {
		if x.T == text {
			return x
		}
	}
	t.Fatalf("no segment %q in %+v", text, segs)
	return Seg{}
}

func TestShellSegsColorsEachPart(t *testing.T) {
	segs := shellSegs(`cd ~/git/x && grep -n 'foo bar' main.go 2>/dev/null | head -5`)
	var all string
	for _, x := range segs {
		all += x.T
	}
	if all != `cd ~/git/x && grep -n 'foo bar' main.go 2>/dev/null | head -5` {
		t.Fatalf("text changed: %q", all)
	}
	for text, tok := range map[string]theme.Tok{
		"cd": theme.Hi, "grep": theme.Hi, "head": theme.Hi,
		"~/git/x": theme.WT, "-n": theme.Agent, "-5": theme.Agent,
		"'foo bar'": theme.OK, "&&": theme.Approve, "|": theme.Approve,
		">": theme.Approve, "/dev/null": theme.WT,
	} {
		if got := segOf(t, segs, text).FG; got != tok {
			t.Errorf("%q: token %d, want %d", text, got, tok)
		}
	}
}

func TestCriticalLinesBlinkRed(t *testing.T) {
	now := time.Now()
	for _, ev := range []event.Event{
		{TS: now, Kind: event.Error, Detail: "boom"},
		{TS: now, Kind: event.Wait, Detail: "permission"},
		{TS: now, Kind: event.Bash, Detail: "go test → FAIL", Failed: true},
	} {
		r := logRow(ev)
		tag, det := r.S[1], r.S[2]
		if !tag.K || tag.FG != theme.Err || det.FG != theme.Err {
			t.Errorf("%s: tag not red+blinking: %+v", ev.Kind, r.S)
		}
		if det.K {
			t.Errorf("%s: the sentence blinks, only the tag should", ev.Kind)
		}
		if g := []rune(tag.T)[0]; g != '✗' && g != '◈' {
			t.Errorf("%s: no glyph: %q", ev.Kind, tag.T)
		}
		if w := width(tag.T); w != 9 {
			t.Errorf("%s: tag width %d, want 9", ev.Kind, w)
		}
	}
	r := logRow(event.Event{TS: now, Kind: event.Bash, Detail: "ls"})
	for _, x := range r.S {
		if x.K {
			t.Errorf("normal line blinks: %+v", r.S)
		}
	}
	if w := width(r.S[1].T); w != 9 {
		t.Errorf("tag width %d, want 9", w)
	}
}

func TestTreeGuidesNestSubWorktrees(t *testing.T) {
	ls := []*WT{
		{Worktree: git.Worktree{Path: "/a"}},
		{Worktree: git.Worktree{Path: "/m"}},
		{Worktree: git.Worktree{Path: "/m/1"}, Parent: "/m"},
		{Worktree: git.Worktree{Path: "/m/1/x"}, Parent: "/m/1"},
		{Worktree: git.Worktree{Path: "/m/2"}, Parent: "/m"},
		{Worktree: git.Worktree{Path: "/z"}, Parent: "/gone"}, // parent not listed: stays a root
	}
	g := treeGuides(ls)
	want := []laneGuide{
		{},
		{},
		{first: "├─ ", rest: "│  ", above: "│", nested: true},
		{first: "│  └─ ", rest: "│     ", above: "│  │", nested: true},
		{first: "└─ ", rest: "   ", above: "│", nested: true},
		{},
	}
	for i := range want {
		if g[i] != want[i] {
			t.Errorf("%s: %+v, want %+v", ls[i].Path, g[i], want[i])
		}
	}
}
