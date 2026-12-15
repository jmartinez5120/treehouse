# worktree-manager

A terminal UI for running AI coding agents in parallel git worktrees, across all
your repositories: create worktrees, start Claude Code or Codex in them, see which
are working, idle or waiting on you, and watch git, pull requests, conflicts and CI
for all of them from one place.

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
cd path/to/repo && deckhand      # onboards this repository and opens all onboarded ones
deckhand                         # anywhere else: opens every onboarded repository
```

### Repositories

deckhand watches several repositories at once. The Bridge lists the worktrees of
all of them in one list, each lane titled with its repository, and anything
waiting on you sorts to the top whichever repository it is in.

- **Onboard** a repository with `a` on the Bridge (tab completes folders; any
  folder inside a repository works), by running `deckhand` inside it, or from the
  shell: `deckhand add ~/src/api ~/src/web`. The list is saved in your settings
  (`repos = [...]`).
- **`b`** browses a folder (say `~/git`) and lists the repositories in it with
  their branches: `space` onboards or removes the selected one, `A` onboards all of
  them, `→`/`←` walk into folders and back up, `c` jumps to a path. Linked
  worktrees show as "worktree of …" and onboard their repository. deckhand
  remembers the folder (`repos_dir`).
- **`O`** lists the repositories: `d` removes one (only stops watching; nothing on
  disk changes), `⏎` filters the Bridge to it. `deckhand repos` and
  `deckhand remove <dir>` do the same from the shell.
- **Agents anywhere** show up too: when an agent reports from a repository you
  have not onboarded, deckhand starts watching it (marked ◌ in `O`; `k` keeps it).
- `s` cycles the sort (activity, name, state, **repo**: grouped by repository) and
  `/` filters by repository, branch or path.
- PRs and CI cover every repository, with the repository named on each row.
  Each repository can override settings in its own `<repo>/.deckhand.toml`.

### Worktrees and agents

- Press `n` to create a worktree. The **repository** field (←→) picks where it is
  created; it starts on the repository of the selected lane. By default it opens Claude Code (or Codex, or a shell)
  there, waiting for you. Open **start working right away** to send a task,
  run setup and copy `.env*`.
- `⏎` (or a click on the selected lane) opens the worktree's menu:
  - **agent:** `a` attaches to its agent or starts one in deckhand's tmux, `i`
    messages it, `x` stops it
  - **open in a new terminal:** `t` a shell, `1`–`9` an installed AI CLI (Claude
    Code, Codex, Gemini CLI, Cursor Agent, opencode, Copilot, Amp, Aider, …); `←→`
    picks Claude's model (default, opus, sonnet, haiku). Claude started this way
    still reports to the Bridge through its hooks.
  - **worktree:** `o` editor, `f` Finder, `y` copy the path, `p` PR, `r` rebase,
    `m` merge the base in
  - **delete:** `d` the worktree (keeps the branch) or `D` with its branch, after
    a confirmation that says what would be lost

  The new window opens in the terminal deckhand runs in (Terminal.app, iTerm2,
  Ghostty, WezTerm, kitty, Alacritty, or a tmux window); change it in Settings →
  new terminal, or set `terminal = "my-term --cwd {dir} -e sh -c {cmd}"`.
- `?` lists every key.

### Branches agents make

Agents often create branches inside a worktree on the fly (a dynamic workflow
splits tests onto `feat/x-tests`, a subagent gets its own worktree). deckhand
tracks them from the worktree's own HEAD reflog (every `checkout`/`switch` made in
it, even while deckhand was closed) and from the agent's commands (`git checkout
-b`, `switch -c`, `branch <name>`, `worktree add`), credited to the agent.

- **Bridge:** a `⑂` line on the lane lists them with their PR or push state
  (`⑂ feat/x-tests #91 ✓ · spike/y ↑2 local`); the Git pane has *Branches from
  this worktree* with who made each and when. A worktree created inside another
  (`.claude/worktrees/…`) is drawn as a `↳` sub-lane under its parent, and a
  family sorts by its most urgent member. Switches show up in the event ticker.
- **Agents:** each pane shows `on <branch> · ⑂ …` and logs `⑂ new branch …`.
- **PRs:** a PR from such a branch shows `⑂ branch ← worktree` and the agent
  that made it, and is listed even when you didn't open it.

Set `DECKHAND_NOTIFY=off` to silence desktop notifications (tests always are).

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

deckhand only watches. The hooks report what each agent does and return at once;
they never approve, deny or hold a tool call, so Claude Code's own permission
settings and prompts stay in charge. Each agent shows one of:

- `● WORKING` running a tool or thinking
- `◈ WAITING` asking you something in its own terminal (a permission prompt, a
  question): `⏎` attaches so you can answer
- `○ IDLE` its turn is over

Token use, cost, context and history come from Claude's transcripts in
`~/.claude/projects`.

Codex is tracked from its rollout files in `~/.codex/sessions`, and through its
`notify` hook when deckhand starts it.

### GitHub

deckhand uses the token from `gh auth token`. Polling uses ETags, so an unchanged poll
does not count against the 5,000 requests/hour limit. Pull requests come from
GraphQL and Actions runs, jobs and logs from REST.

## Files

| | |
|---|---|
| `~/.config/deckhand/config.toml` | settings and the onboarded `repos` (the `,` screen and `a` write it); per-repo overrides in `<repo>/.deckhand.toml` |
| `~/.deckhand/deckhand.sock` | the socket hooks talk to |
| `~/.deckhand/events.ndjson` | every event, appended (rotates at 20 MB) |
| `~/.deckhand/state.json` | agents deckhand started, so it finds them again after a restart |

`DECKHAND_HOME`, `DECKHAND_SOCK` and `DECKHAND_CONFIG` override these paths.
`deckhand emit` forwards NDJSON events from stdin, so scripts can post to the event stream.

Model prices for the cost column are built in, and can be overridden under
`[pricing."<model-prefix>"]` with `input`, `output`, `cache_read`, `cache_write`
(USD per million tokens) and `context`.

## Known limits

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
| 1 · Bridge | worktree lanes, the selected agent's live activity and state, git + GitHub status, conflict radar |
| 2 · Agents | every live agent session at once |
| 3 · PRs | pull requests, conflict detail, hand-off to an agent |
| 4 · CI | GitHub Actions runs, the running pipeline, failures and flaky tests |
| n · New worktree | branch, path, provider; task / setup are optional |
| , · Settings | worktree root dir, providers, GitHub, themes |

Five themes: amber, green, ice, paper (light) and spectrum, where every function has its own color.
