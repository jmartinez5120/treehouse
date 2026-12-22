// Package theme holds the five Treehouse themes. Every color in the UI is one
// of these tokens (design/HANDOFF.md section 5); views never use raw colors.
package theme

import "strings"

// Tok names a theme token.
type Tok int

const (
	BG Tok = iota
	Panel
	Sel
	Line
	Line2
	FG
	Hi
	Dim
	On
	OK
	Err
	Warn
	Info
	Approve
	Bash
	Edit
	WT
	Agent
	Git
	GH
	BWT
	BAgent
	BGit
	BGH
	Merged // a merged pull request
	numToks
)

// None means "inherit the surface color" when used as a background.
const None Tok = -1

// Theme maps every token to a hex color.
type Theme struct {
	Name   string
	colors [numToks]string
}

// Hex returns the color of a token.
func (t Theme) Hex(k Tok) string {
	if k < 0 || k >= numToks {
		return ""
	}
	return t.colors[k]
}

// Names lists the themes in cycling order.
var Names = []string{"amber", "green", "ice", "paper", "spectrum"}

var table = map[string][numToks]string{
	//          bg         panel      sel        line       line2      fg         hi         dim        on         ok         err        warn       info       approve    bash       edit       wt         agent      git        gh         bwt        bagent     bgit       bgh        merged
	"amber":    {"#0D0B07", "#110E09", "#2A1F0A", "#4A3A1C", "#2A2112", "#FFB000", "#FFC94D", "#A8874A", "#0D0B07", "#8BD66B", "#FF6B5B", "#FF8A3D", "#6CC4FF", "#FFC94D", "#F2E6C9", "#FFC94D", "#FFC94D", "#FFB000", "#FFB000", "#FFC94D", "#4A3A1C", "#FFB000", "#4A3A1C", "#4A3A1C", "#C792FF"},
	"green":    {"#060C08", "#0A140D", "#10261A", "#1F4A2C", "#15301E", "#4BE37A", "#A6FFBF", "#4FA86A", "#060C08", "#9BF5B8", "#FF7A6B", "#FFB25B", "#6CD8FF", "#F4E76B", "#D8FFE2", "#A6FFBF", "#A6FFBF", "#4BE37A", "#4BE37A", "#A6FFBF", "#1F4A2C", "#4BE37A", "#1F4A2C", "#1F4A2C", "#C792FF"},
	"ice":      {"#070B0E", "#0B1318", "#12232D", "#23455A", "#16303F", "#7FD8FF", "#C8F0FF", "#5E9DBA", "#070B0E", "#7EE2A8", "#FF7A7A", "#FFB067", "#B9A6FF", "#FFE27A", "#E4F6FF", "#C8F0FF", "#C8F0FF", "#7FD8FF", "#7FD8FF", "#C8F0FF", "#23455A", "#7FD8FF", "#23455A", "#23455A", "#D08CFF"},
	"paper":    {"#F6F1E6", "#EDE5D3", "#E3D6B8", "#B9AA8C", "#D9CDB4", "#2A2418", "#8A4B00", "#5E5340", "#F6F1E6", "#1F5F23", "#A31F14", "#8A3F05", "#1559B0", "#6B5000", "#3B3326", "#8A4B00", "#8A4B00", "#2A2418", "#2A2418", "#8A4B00", "#B9AA8C", "#2A2418", "#B9AA8C", "#B9AA8C", "#6F2DA8"},
	"spectrum": {"#0E0F13", "#14161C", "#1C2130", "#2D3240", "#222632", "#D8DEE9", "#FFFFFF", "#8A93A6", "#0E0F13", "#68D391", "#FC8181", "#F687B3", "#90CDF4", "#F6E05E", "#E2E8F0", "#F6AD55", "#4FD1C5", "#B794F6", "#F6AD55", "#63B3ED", "#4FD1C5", "#B794F6", "#F6AD55", "#63B3ED", "#C77DFF"},
}

// Get returns a theme by name, falling back to amber.
func Get(name string) Theme {
	name = strings.ToLower(strings.TrimSpace(name))
	c, ok := table[name]
	if !ok {
		name, c = "amber", table["amber"]
	}
	return Theme{Name: name, colors: c}
}

// Next returns the theme after name in cycling order.
func Next(name string) string {
	for i, n := range Names {
		if n == name {
			return Names[(i+1)%len(Names)]
		}
	}
	return Names[0]
}

// Swatches are the six colors shown on a theme card in Settings.
func (t Theme) Swatches() []Tok {
	if t.Name == "spectrum" {
		return []Tok{WT, Agent, Git, GH, Approve, Err}
	}
	return []Tok{FG, Hi, OK, Err, Info, Approve}
}

// RepoColors are the colors that tell repositories apart, strongest first:
// identity colors of the theme with duplicates removed, never a status color
// (ok, err, warn, merged) or a faint one, so a repository never reads as a state.
func (t Theme) RepoColors() []Tok {
	avoid := map[string]bool{}
	for _, k := range []Tok{OK, Err, Warn, Merged, Dim, Line, Line2, BG, Panel, Sel} {
		avoid[strings.ToUpper(t.Hex(k))] = true
	}
	seen := map[string]bool{}
	var out []Tok
	for _, k := range []Tok{Agent, Git, Info, WT, Approve, GH, Edit, Hi, Bash, FG} {
		h := strings.ToUpper(t.Hex(k))
		if avoid[h] || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, k)
	}
	if len(out) == 0 {
		out = []Tok{FG}
	}
	return out
}
