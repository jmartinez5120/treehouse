# worktree-manager

A terminal UI for running AI coding agents in parallel git worktrees: create
worktrees, start Claude Code or Codex in them, approve what they do, and watch
git, pull requests, conflicts and CI for all of them from one place.

Working name in the designs: **deckhand**.

Written in Go with Bubble Tea and Lip Gloss. The spec it was built from is
[`design/HANDOFF.md`](design/HANDOFF.md); the mockups are `design/*.dc.html`.

## Install

Needs Go 1.24+, git 2.38+ (for `git merge-tree --write-tree`), and ideally tmux
and the GitHub CLI (`gh`, signed in with `gh auth login`).

```sh
go install ./cmd/deckhand        # or: go build -o ~/bin/deckhand ./cmd/deckhand
```

## Use

```sh
cd path/to/repo && deckhand      # or: deckhand -C path/to/repo
```

- Press `n` to create a worktree. By default it opens Claude Code (or Codex, or a shell)
  there, waiting for you. Open **start working right away** to send a task,
  run setup, copy `.env*` and set approval gates.
- `⏎` attaches to the selected worktree's agent. Inside tmux it switches to that
  window; outside tmux the agents live in a tmux session named `deckhand`.
  With `open sessions in = built-in pane`, or without tmux, the agent takes over the
  terminal until it exits.
- `?` lists every key.

### How agents report in

Claude Code reports through **hooks**. When deckhand starts Claude in a worktree it
writes its hooks to that worktree's `.claude/settings.local.json` and adds the file to
`.git/info/exclude`. To also see Claude sessions you start yourself, install the
hooks once for all projects:

```sh
deckhand install-hooks --global   # writes ~/.claude/settings.json
deckhand install-hooks [path]     # or just one worktree
```

When deckhand is not running the hooks do nothing and Claude behaves as usual.

Gated tool calls (`PreToolUse`) wait in deckhand until you press `a` approve,
`A` always allow, `d` deny or `e` edit the command. Calls that pass every gate get no
answer, so Claude's own permission settings still apply to them. Token use, cost,
context and history come from Claude's transcripts in `~/.claude/projects`.

Codex is tracked from its rollout files in `~/.codex/sessions`, and through its
`notify` hook when deckhand starts it.

### GitHub

deckhand uses the token from `gh auth token`. Polling uses ETags, so an unchanged poll
does not count against the 5,000 requests/hour limit. Pull requests come from
GraphQL and Actions runs, jobs and logs from REST.

## Files

| | |
|---|---|
| `~/.config/deckhand/config.toml` | settings (the `,` screen writes it); per-repo overrides in `<repo>/.deckhand.toml` |
| `~/.deckhand/deckhand.sock` | the socket hooks talk to |
| `~/.deckhand/events.ndjson` | every event, appended (rotates at 20 MB) |
| `~/.deckhand/state.json` | agents deckhand started, so it finds them again after a restart |

`DECKHAND_HOME`, `DECKHAND_SOCK` and `DECKHAND_CONFIG` override these paths.
`deckhand emit` forwards NDJSON events from stdin, so scripts can post to the event stream.

Model prices for the cost column are built in, and can be overridden under
`[pricing."<model-prefix>"]` with `input`, `output`, `cache_read`, `cache_write`
(USD per million tokens) and `context`.

## Known limits

- **Codex approvals** can't be held in deckhand: Codex's interactive UI asks for them
  itself. deckhand shows its activity, tokens and completions.
- **In-progress CI logs:** GitHub only serves job logs once a job finishes, so the
  running job shows its steps and timing, and `o` opens the live log on GitHub.
- **Flaky detection** works per run: it counts how often the same workflow failed on
  the base branch recently, not individual tests.
- **Git state** is polled every 5 seconds and right after an agent edits, writes or runs
  a command. Remotes are fetched every 90 seconds.
- **The built-in pane** hands the whole terminal to the agent until it exits; it is
  not a split inside deckhand.

## Develop

```sh
go test ./...                                   # includes a render check of every screen, size and theme
DECKHAND_DUMP=/tmp/dh go test ./internal/ui -run TestDump   # writes each screen as text
```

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
