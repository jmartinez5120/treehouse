// Package wtheme holds the terminal themes Treehouse gives worktrees, so the
// many terminal windows of many worktrees can be told apart at a glance: each
// worktree's windows (and tmux panes) get its theme, and its lane on the
// Bridge shows the same accent.
//
// These are palettes for the terminals, not for Treehouse's own UI (that is
// internal/theme). Every background is dark: Claude Code, Codex and most
// CLIs default to colors made for a dark terminal.
package wtheme

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Theme is a terminal palette.
type Theme struct {
	Name   string
	Kind   string // sci-fi · AI · software
	Note   string // what it nods to
	BG, FG string
	Accent string // cursor, bold text, the lane's swatch
	Sel    string // selection
}

// All lists every theme, grouped by kind.
var All = []Theme{
	// sci-fi movies
	{"Matrix", "sci-fi", "green rain on black", "#00240E", "#C8FACC", "#00FF41", "#0B4A20"},
	{"Blade Runner", "sci-fi", "neon through the rain", "#2A0F24", "#F8DCE8", "#FF7A1A", "#4D1C40"},
	{"Tron", "sci-fi", "light cycles on the grid", "#001E33", "#D2F6FF", "#18DCFF", "#003F66"},
	{"Dune", "sci-fi", "spice and sand", "#2E1A08", "#F2DFB8", "#E8913A", "#4F3212"},
	{"HAL 9000", "sci-fi", "the red eye", "#2E0505", "#F2DADA", "#FF3B30", "#551010"},
	{"Interstellar", "sci-fi", "Gargantua's glow", "#0E1630", "#DCE2F0", "#F2B34C", "#22305A"},
	{"Nostromo", "sci-fi", "MU/TH/UR's CRT", "#06261E", "#CBEFDD", "#7FE3C4", "#0F4436"},
	{"Ghost in the Shell", "sci-fi", "thermoptic violet", "#251038", "#E6DCFA", "#B48CFF", "#40225E"},
	{"Her", "sci-fi", "warm coral", "#3A1420", "#FCE0DA", "#FF8A70", "#5E2434"},
	{"Ex Machina", "sci-fi", "glass and steel", "#1A232C", "#E6EBEF", "#A9C7DA", "#2E3C4A"},
	{"Akira", "sci-fi", "Kaneda's bike", "#2B0A14", "#F6D8E0", "#FF2E63", "#4E1426"},
	{"Arrival", "sci-fi", "heptapod ink in fog", "#24231D", "#E8E4D8", "#D9D2B6", "#3E3C32"},
	// AI
	{"Neural Net", "AI", "activations in violet", "#1B0E3D", "#DED8FF", "#8B5CF6", "#311C66"},
	{"Deep Blue", "AI", "the chess machine", "#061A4A", "#D6E0FF", "#4D82FF", "#123080"},
	{"AlphaGo", "AI", "the kaya-wood goban", "#2B2115", "#F0E6D2", "#E3B566", "#4A3A24"},
	{"Transformer", "AI", "attention in teal", "#04282A", "#D1F4EF", "#2DD4BF", "#0A4A4C"},
	{"Claude", "AI", "clay and parchment", "#2A1810", "#F2E3D5", "#D97757", "#4A2A1A"},
	{"Copilot", "AI", "the pilot's purple glow", "#1C1533", "#E8E1FF", "#C297FF", "#35285E"},
	{"Codex", "AI", "OpenAI green on charcoal", "#2B2C36", "#ECECF1", "#10A37F", "#40414F"},
	{"Gemini", "AI", "the twin-star sparkle", "#162040", "#DCE6FF", "#8AB4F8", "#26386A"},
	{"Turing", "AI", "Enigma's brass", "#2A2610", "#EEEBDC", "#FFD23F", "#3D3918"},
	// software
	{"Commodore 64", "software", "READY.", "#25257A", "#C4C4FF", "#A5A5FF", "#3E3EA8"},
	{"VT100", "software", "amber phosphor", "#1F1400", "#FFC14D", "#FFB000", "#3D2A05"},
	{"Solarized", "software", "the classic dark", "#002B36", "#EEE8D5", "#B58900", "#073642"},
	{"Windows 95", "software", "teal desktop", "#003B3B", "#E0F2F2", "#5FD7D7", "#0A5A5A"},
	{"VS Code", "software", "the blue status bar", "#1B2838", "#D9DEE5", "#3794FF", "#264F78"},
	{"GitHub", "software", "dark dimmed, green merge", "#22272E", "#CDD9E5", "#3FB950", "#2D4A36"},
	{"Darcula", "software", "JetBrains' orange keywords", "#2B2B2B", "#D2DAE2", "#CC7832", "#214283"},
	{"Dracula", "software", "the pink vampire", "#282A36", "#F8F8F2", "#FF79C6", "#44475A"},
	{"Nord", "software", "arctic frost", "#2E3440", "#ECEFF4", "#88C0D0", "#434C5E"},
	{"Monokai", "software", "Sublime's lime", "#272822", "#F8F8F2", "#A6E22E", "#49483E"},
	{"Xcode", "software", "pink keywords", "#24242B", "#E4E4E8", "#FC5FA3", "#3F3F4E"},
	{"Sublime Text", "software", "Mariana's ocean", "#303841", "#E6EBEF", "#F9AE58", "#4E5A65"},
	{"Game Boy", "software", "four shades of green", "#0F380F", "#CADC9F", "#8BAC0F", "#306230"},
}

// order is how themes are handed out: hues far apart first, so the first
// worktrees look as different as possible.
var order = []string{
	"Tron", "Blade Runner", "Matrix", "Neural Net", "HAL 9000", "Turing", "Deep Blue", "Her",
	"Transformer", "Akira", "Dune", "Commodore 64", "Ghost in the Shell", "Interstellar", "Solarized",
	"Nostromo", "Claude", "Windows 95", "VT100", "Ex Machina", "AlphaGo", "Game Boy", "Arrival",
	"GitHub", "Dracula", "VS Code", "Codex", "Xcode", "Copilot", "Nord", "Darcula", "Monokai", "Gemini", "Sublime Text",
}

// Get finds a theme by name (case-insensitive).
func Get(name string) (Theme, bool) {
	for _, t := range All {
		if strings.EqualFold(t.Name, strings.TrimSpace(name)) {
			return t, true
		}
	}
	return Theme{}, false
}

// Pick returns the theme to give the next worktree: the least used, in
// hand-out order. used counts how many worktrees have each theme.
func Pick(used map[string]int) Theme {
	best, n := "", -1
	for _, name := range order {
		if c := used[name]; n < 0 || c < n {
			best, n = name, c
		}
	}
	t, _ := Get(best)
	return t
}

// RGB16 is a hex color as AppleScript's {r, g, b} with 16-bit channels.
func RGB16(hex string) string {
	r, g, b := rgb(hex)
	return fmt.Sprintf("{%d, %d, %d}", r*257, g*257, b*257)
}

func rgb(hex string) (r, g, b int) {
	h := strings.TrimPrefix(hex, "#")
	if len(h) != 6 {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return int(v >> 16 & 0xFF), int(v >> 8 & 0xFF), int(v & 0xFF)
}

// Contrast is the WCAG contrast ratio of two colors (1–21).
func Contrast(a, b string) float64 {
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func lum(hex string) float64 {
	r, g, b := rgb(hex)
	ch := func(c int) float64 {
		v := float64(c) / 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(r) + 0.7152*ch(g) + 0.0722*ch(b)
}
