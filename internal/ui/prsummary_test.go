package ui

import (
	"strings"
	"testing"

	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// A worktree's PR label shows the PR's state: merged is purple, open is
// green, a draft is yellow, all bold.
func TestPRSummaryLabelShowsState(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		draft       bool
		want        string
		tok         theme.Tok
	}{
		{"merged", "MERGED", false, "PR #412 MERGED", theme.Merged},
		{"merged while a draft", "MERGED", true, "PR #412 MERGED", theme.Merged},
		{"open", "OPEN", false, "PR #412", theme.OK},
		{"draft", "OPEN", true, "PR #412 draft", theme.Approve},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fixture(t)
			r := m.repos[0]
			r.gh.PRs[0].State, r.gh.PRs[0].Draft = tc.state, tc.draft
			got := m.prSummary(&r.git.WTs[1])[0]
			if got.T != tc.want || got.FG != tc.tok || !got.B {
				t.Errorf("label = %q token %d bold %v, want %q token %d bold", got.T, got.FG, got.B, tc.want, tc.tok)
			}
		})
	}
}

// Checks and reviews are drawn whole, glyph and text, in their status color.
func TestPRSummaryColorsChecksAndReviews(t *testing.T) {
	check := func(status, conclusion string) []gh.Check {
		return []gh.Check{{Name: "unit", Status: status, Conclusion: conclusion}}
	}
	for _, tc := range []struct {
		name   string
		checks []gh.Check
		review string
		want   string
		tok    theme.Tok
	}{
		{"passing", check("COMPLETED", "SUCCESS"), "", "✓ 1/1", theme.OK},
		{"failing", check("COMPLETED", "FAILURE"), "", "✗ 0/1", theme.Err},
		{"running", check("IN_PROGRESS", ""), "", "● checks 0/1", theme.Info},
		{"approved", nil, "APPROVED", "✓ approved", theme.OK},
		{"changes requested", nil, "CHANGES_REQUESTED", "✗ changes requested", theme.Err},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fixture(t)
			r := m.repos[0]
			r.gh.PRs[0].Checks, r.gh.PRs[0].ReviewDecision = tc.checks, tc.review
			var got strings.Builder
			for _, x := range m.prSummary(&r.git.WTs[1]) {
				if x.FG == tc.tok {
					got.WriteString(x.T)
				}
			}
			if got.String() != tc.want {
				t.Errorf("text in token %d = %q, want %q", tc.tok, got.String(), tc.want)
			}
		})
	}
}
