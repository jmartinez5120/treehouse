# One Tree

`onet` is a terminal UI for running AI coding agents in parallel git worktrees, across all
your repositories: create worktrees, start Claude Code or Codex in them, see which
are working, idle or waiting on you, and watch git, pull requests, conflicts and CI
for all of them from one place.

One Tree was called deckhand. Opening `onet` once moves an existing install over:
`~/.deckhand` → `~/.onet`, `~/.config/deckhand` → `~/.config/onet`, the Claude Code
hooks in your worktrees, and the tmux session. A repository's `.deckhand.toml` and
`.deckhand/setup.sh` are still read; rename them to `.onet.toml` and `.onet/setup.sh`
when convenient.

Written in Go with Bubble Tea and Lip Gloss. The spec it was built from is
[`design/HANDOFF.md`](design/HANDOFF.md); the mockups are `design/*.dc.html`.

## Install

Needs Go 1.24+, git 2.38+ (for `git merge-tree --write-tree`), and ideally tmux
and the GitHub CLI (`gh`, signed in with `gh auth login`).

```sh
go install ./cmd/onet        # or: go build -o ~/bin/onet ./cmd/onet
```

## Use

```sh
cd path/to/repo && One Tree      # onboards this repository and opens all onboarded ones
One Tree                         # anywhere else: opens every onboarded repository
```

### Repositories

One Tree watches several repositories at once. The Bridge lists the worktrees of
all of them in one list, each lane titled with its repository, and anything
waiting on you sorts to the top whichever repository it is in.

- **Add repositories** with `a`. The first time, One Tree asks where your
  repositories are (say `~/git`; tab completes) and remembers it (`repos_dir`).
  Then `a` lists every repository in that folder with its branch: `space` adds or
  removes the selected one, `A` adds all of them, `→`/`←` walk into folders and
  back up, `c` changes the location. Linked worktrees show as "worktree of …" and
  add their repository. Giving one repository's own path instead lists its folder
  with it selected. You can also run `onet` inside a repository, or
  `onet add ~/src/api ~/src/web` from the shell. The list is saved in your
  settings (`repos = [...]`).
- **Remove** one from its lanes' `⏎` menu (`R`), the list (`space` again), or `O`.
- **`O`** lists the repositories: `d` removes one (only stops watching; nothing on
  disk changes), `⏎` filters the Bridge to it. `onet repos` and
  `onet remove <dir>` do the same from the shell.
- **Agents anywhere** show up too: when an agent reports from a repository you
  have not onboarded, One Tree starts watching it (marked ◌ in `O`; `k` keeps it).
- `s` cycles the sort (activity, name, state, **repo**: grouped by repository) and
  `/` filters by repository, branch or path.
- PRs and CI cover every repository, with the repository named on each row.
  Each repository can override settings in its own `<repo>/.onet.toml`.

### Worktrees and agents

- Press `n` to create a worktree. The **repository** field picks where it is created:
  ⏎ (or a click) opens a list of your repositories with their paths and worktree
  counts; type to filter, ↑↓ and ⏎ to choose, esc to close. It starts on the
  repository of the selected lane. By default it opens Claude Code (or Codex, or a shell)
  there, waiting for you. Open **start working right away** to send a task,
  run setup and copy `.env*`.
- `⏎` (or a click on the selected lane) opens the worktree's menu:
  - **agent:** `a` attaches to its agent or starts one in One Tree's tmux, `i`
    messages it, `x` stops it
  - **open in a new terminal:** `t` a shell, `1`–`9` an installed AI CLI (Claude
    Code, Codex, Gemini CLI, Cursor Agent, opencode, Copilot, Amp, Aider, …); `←→`
    picks Claude's model (default, opus, sonnet, haiku). Claude started this way
    still reports to the Bridge through its hooks.
  - **resume a session:** the last 5 Claude Code and Codex sessions that ran in
    the worktree, read from their own files (so sessions from before One Tree
    count too), with session id, model, when and the first prompt. `c` continues
    the latest; `←→` picks a new terminal or *here* (One Tree's tmux). Runs
    `claude --resume <id>` / `codex resume <id>`. A session still running is not
    offered; one active minutes ago that One Tree isn't tracking is flagged. The
    menu's header shows the current session's full id and model; `Y` copies it.
  - **worktree:** `o` editor, `f` Finder, `y` copy the path, `p` PR, `r` rebase,
    `m` merge the base in
  - **delete:** `d` the worktree (keeps the branch) or `D` with its branch, after
    a confirmation that says what would be lost

  The new window opens in the terminal One Tree runs in (Terminal.app, iTerm2,
  Ghostty, WezTerm, kitty, Alacritty, or a tmux window); change it in Settings →
  new terminal, or set `terminal = "my-term --cwd {dir} -e sh -c {cmd}"`.
- `M` toggles **select mode**: One Tree hands the mouse to your terminal so you can
  highlight and copy any text (session ids, paths, log lines, pop-ups included);
  `✂ SELECT` shows in the header while it's on, and `M` again brings clicks back.
- `?` lists every key.

### Terminal themes

With many terminal windows open they all look alike, so each worktree gets a
**terminal theme**: its windows (Terminal.app, iTerm2, Ghostty, WezTerm, kitty,
Alacritty) and tmux panes take its background, text, cursor and selection colors,
the window title says `repo · branch` (until a CLI like Claude Code sets its own),
and the `▎` bar down its lane on the Bridge is in the same accent (the repository
name keeps the repository's color).

- Themes are handed out automatically, least used first, so worktrees differ.
- Change one from the worktree's `⏎` menu (`T`), or pick it in the New worktree
  form (**terminal**). A tmux pane changes at once; other windows get it the next
  time they open.
- 34 themes, all dark (agents' CLIs expect a dark terminal):
  - **sci-fi:** Matrix, Blade Runner, Tron, Dune, HAL 9000, Interstellar,
    Nostromo, Ghost in the Shell, Her, Ex Machina, Akira, Arrival
  - **AI:** Neural Net, Deep Blue, AlphaGo, Transformer, Claude, Copilot, Codex,
    Gemini, Turing
  - **software:** Commodore 64, VT100, Solarized, Windows 95, VS Code, GitHub,
    Darcula, Dracula, Nord, Monokai, Xcode, Sublime Text, Game Boy
- Turn it off in Settings → *terminals* (`color_terminals = false`).

### Branches agents make

Agents often create branches inside a worktree on the fly (a dynamic workflow
splits tests onto `feat/x-tests`, a subagent gets its own worktree). One Tree
tracks them from the worktree's own HEAD reflog (every `checkout`/`switch` made in
it, even while One Tree was closed) and from the agent's commands (`git checkout
-b`, `switch -c`, `branch <name>`, `worktree add`), credited to the agent.

- **Bridge:** a `⑂` line on the lane lists them with their PR or push state
  (`⑂ feat/x-tests #91 ✓ · spike/y ↑2 local`); the Git pane has *Branches from
  this worktree* with who made each and when. A worktree created inside another
  (`.claude/worktrees/…`) is drawn as a `↳` sub-lane under its parent, and a
  family sorts by its most urgent member. Switches show up in the event ticker.
- **Agents:** each pane shows `on <branch> · ⑂ …` and logs `⑂ new branch …`.
- **PRs:** a PR from such a branch shows `⑂ branch ← worktree` and the agent
  that made it, and is listed even when you didn't open it.

Set `ONET_NOTIFY=off` to silence desktop notifications (tests always are).

### How agents report in

Claude Code reports through **hooks**. When One Tree starts Claude in a worktree it
writes its hooks to that worktree's `.claude/settings.local.json` and adds the file to
`.git/info/exclude`. To also see Claude sessions you start yourself, install the
hooks once for all projects:

```sh
onet install-hooks --global   # writes ~/.claude/settings.json
onet install-hooks [path]     # or just one worktree
```

When One Tree is not running the hooks do nothing and Claude behaves as usual.

One Tree only watches. The hooks report what each agent does and return at once;
they never approve, deny or hold a tool call, so Claude Code's own permission
settings and prompts stay in charge. Each agent shows one of:

- `● WORKING` running a tool or thinking
- `◈ WAITING` asking you something in its own terminal (a permission prompt, a
  question): `⏎` attaches so you can answer
- `○ IDLE` its turn is over

Token use, cost, context and history come from Claude's transcripts in
`~/.claude/projects`.

Codex is tracked from its rollout files in `~/.codex/sessions`, and through its
`notify` hook when One Tree starts it.

### GitHub

One Tree uses the token from `gh auth token`. Polling uses ETags, so an unchanged poll
does not count against the 5,000 requests/hour limit. Pull requests come from
GraphQL and Actions runs, jobs and logs from REST.

## Files

| | |
|---|---|
| `~/.config/onet/config.toml` | settings and the onboarded `repos` (the `,` screen and `a` write it); per-repo overrides in `<repo>/.onet.toml` |
| `~/.onet/onet.sock` | the socket hooks talk to |
| `~/.onet/events.ndjson` | every event, appended (rotates at 20 MB) |
| `~/.onet/state.json` | agents One Tree started, so it finds them again after a restart |

`ONET_HOME`, `ONET_SOCK` and `ONET_CONFIG` override these paths.
`onet emit` forwards NDJSON events from stdin, so scripts can post to the event stream.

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
  not a split inside One Tree.

## Develop

```sh
go test ./...                                   # includes a render check of every screen, size and theme
ONET_DUMP=/tmp/dh go test ./internal/ui -run TestDump   # writes each screen as text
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
