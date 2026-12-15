package wtheme

import "testing"

func TestThemes(t *testing.T) {
	if len(All) < 15 {
		t.Fatalf("%d themes, want at least 15", len(All))
	}
	kinds := map[string]int{}
	seen := map[string]bool{}
	for _, th := range All {
		if seen[th.Name] {
			t.Errorf("duplicate theme %s", th.Name)
		}
		seen[th.Name] = true
		kinds[th.Kind]++
		// Text must be readable, the accent must stand out on the background.
		if c := Contrast(th.FG, th.BG); c < 7 {
			t.Errorf("%s: text contrast %.1f, want ≥ 7", th.Name, c)
		}
		if c := Contrast(th.Accent, th.BG); c < 3 {
			t.Errorf("%s: accent contrast %.1f, want ≥ 3", th.Name, c)
		}
		if lum(th.BG) > 0.06 {
			t.Errorf("%s: background is not dark", th.Name)
		}
	}
	for _, k := range []string{"sci-fi", "AI", "software"} {
		if kinds[k] == 0 {
			t.Errorf("no %s themes", k)
		}
	}
	if len(order) != len(All) {
		t.Errorf("hand-out order has %d themes, want %d", len(order), len(All))
	}
	for _, n := range order {
		if _, ok := Get(n); !ok {
			t.Errorf("order names unknown theme %s", n)
		}
	}
}

func TestPickSpreadsThemes(t *testing.T) {
	used := map[string]int{}
	got := map[string]bool{}
	for i := 0; i < len(All); i++ {
		th := Pick(used)
		if got[th.Name] {
			t.Fatalf("theme %s handed out twice before all were used", th.Name)
		}
		got[th.Name] = true
		used[th.Name]++
	}
	if th := Pick(used); th.Name != order[0] {
		t.Errorf("after one round, next = %s, want %s", th.Name, order[0])
	}
	if RGB16("#FF8000") != "{65535, 32896, 0}" {
		t.Errorf("RGB16 = %s", RGB16("#FF8000"))
	}
}

// A theme must look different from a plain black terminal, or windows can't
// be told apart: every background carries a visible tint or lift.
func TestBackgroundsAreNotBlack(t *testing.T) {
	for _, th := range All {
		r, g, b := rgb(th.BG)
		hi, lo := max(r, g, b), min(r, g, b)
		if hi < 0x1E || (hi-lo < 0x14 && hi < 0x24) {
			t.Errorf("%s: background %s is too close to black", th.Name, th.BG)
		}
	}
}
