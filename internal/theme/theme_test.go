package theme

import (
	"math"
	"strconv"
	"testing"
)

func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	if len(hex) != 7 {
		t.Fatalf("bad color %q", hex)
	}
	var c [3]float64
	for i := range c {
		n, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			t.Fatal(err)
		}
		v := float64(n) / 255
		if v <= 0.03928 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

// The PR state colors stay readable (WCAG 4.5:1) on the plain and the
// selected row in every theme, and differ from each other.
func TestPRStateColorsAreReadableAndDistinct(t *testing.T) {
	for _, name := range Names {
		th := Get(name)
		seen := map[string]bool{}
		for _, k := range []Tok{Merged, OK, Approve} {
			if seen[th.Hex(k)] {
				t.Errorf("%s: %s is used for two PR states", name, th.Hex(k))
			}
			seen[th.Hex(k)] = true
			for _, bg := range []Tok{BG, Sel} {
				a, b := luminance(t, th.Hex(k)), luminance(t, th.Hex(bg))
				if r := (math.Max(a, b) + 0.05) / (math.Min(a, b) + 0.05); r < 4.5 {
					t.Errorf("%s: %s on %s is %.2f:1, want 4.5:1", name, th.Hex(k), th.Hex(bg), r)
				}
			}
		}
	}
}

// Merged is a status color: no repository may be drawn in it.
func TestRepoColorsLeaveOutMerged(t *testing.T) {
	for _, name := range Names {
		th := Get(name)
		for _, k := range th.RepoColors() {
			if th.Hex(k) == th.Hex(Merged) {
				t.Errorf("%s: a repository color equals the merged color %s", name, th.Hex(k))
			}
		}
	}
}
