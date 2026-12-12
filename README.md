# worktree-manager

A terminal UI for running AI coding agents in parallel git worktrees: create
worktrees, start Claude Code or Codex in them, approve what they do, and watch
git, pull requests, conflicts and CI for all of them from one place.

Working name in the designs: **deckhand**.

## Status

Design stage. The screens and the build spec are in [`design/`](design/):

- [`design/HANDOFF.md`](design/HANDOFF.md) is the spec: screens, keybindings,
  integrations, themes and open decisions.
- `design/*.dc.html` are the screen mockups (1440×900 HTML, sample data only).

## Screens

| | |
|---|---|
| 1 · Bridge | worktree lanes, the selected agent's live activity and approvals, git + GitHub status, conflict radar |
| 2 · Agents | every live agent session at once |
| 3 · PRs | pull requests, conflict detail, hand-off to an agent |
| 4 · CI | GitHub Actions runs, the running pipeline, failures and flaky tests |
| n · New worktree | branch, path, provider; task / setup / approvals are optional |
| , · Settings | worktree root dir, providers, approval defaults, GitHub, themes |

Five themes: amber, green, ice, paper (light) and spectrum, where every function has its own color.
