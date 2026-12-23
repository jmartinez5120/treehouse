<p align="center">
  <img src="docs/assets/banner-treehouse.svg" alt="Treehouse: mission control for AI coding agents across git worktrees" width="100%">
</p>

<p align="center">
  <img alt="Go 1.24+" src="https://img.shields.io/badge/Go-1.24%2B-4FD1C5?style=for-the-badge&logo=go&logoColor=white&labelColor=0E0F13">
  <img alt="macOS and Linux" src="https://img.shields.io/badge/macOS%20%C2%B7%20Linux-terminal-63B3ED?style=for-the-badge&labelColor=0E0F13">
  <img alt="11 AI CLIs" src="https://img.shields.io/badge/AI%20CLIs-11-B794F6?style=for-the-badge&labelColor=0E0F13">
  <img alt="34 terminal themes" src="https://img.shields.io/badge/terminal%20themes-34-F6AD55?style=for-the-badge&labelColor=0E0F13">
  <a href="https://github.com/jmartinez5120/treehouse/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/jmartinez5120/treehouse?style=for-the-badge&color=68D391&labelColor=0E0F13"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/license-MIT-F6E05E?style=for-the-badge&labelColor=0E0F13"></a>
</p>

<p align="center">
  <b>Treehouse</b> (<code>th</code>) is a terminal app for running AI coding agents in parallel,<br>
  one <b>git worktree</b> each, across all your repositories, and watching every one of them from a single screen.
</p>

<p align="center">
  <a href="#-why-worktrees">Why worktrees</a> ·
  <a href="#-what-treehouse-adds">Features</a> ·
  <a href="#-supported-ai-agents">AI agents</a> ·
  <a href="#-install">Install</a> ·
  <a href="#-quick-start">Quick start</a> ·
  <a href="#%EF%B8%8F-keys">Keys</a> ·
  <a href="#-how-it-works">How it works</a>
</p>

<br>

<p align="center">
  <img src="docs/assets/demo.gif" alt="Treehouse running three Claude Code agents: one waits for permission and jumps to the top, a failed test shows in red, the worktree menu, terminal themes, and the Agents screen" width="100%">
</p>

---

## ⟁ Why worktrees

An AI agent edits files, runs tests, switches branches and installs packages. Put two of them in one checkout and they trip over each other. Put each in its own **git worktree** and they can't.

<p align="center">
  <img src="docs/assets/why-worktrees.svg" alt="One checkout with many agents collides; one worktree per agent stays isolated" width="100%">
</p>

These advantages come from git itself. They hold whichever editor, terminal, AI model or vendor you use, with or without Treehouse:

| | Advantage | What it means day to day |
|---|---|---|
| ⚡ | **Real parallelism** | Three agents on three tasks at the same time, each in its own folder on its own branch. No queueing, no "wait until it's done". |
| 🧘 | **No context-switch tax** | No `stash`, `checkout`, `stash pop`. Your own checkout stays exactly where you left it while agents work beside it. |
| 🪶 | **Cheap and fast** | Worktrees share one `.git` object store. Creating one takes seconds and costs only the working files, not a second clone. |
| 🧪 | **Isolated builds and tests** | Each worktree has its own files, index and build output, so a test run sees one agent's changes, never another's half-done edit. |
| 🔍 | **One task, one branch, one PR** | Every change set is reviewable on its own, and CI results belong to exactly one task. |
| 🎲 | **Safe experiments** | Try a risky refactor, or give the same task to two agents and keep the better result. Deleting the worktree throws the attempt away. |
| 🚑 | **Hotfixes never wait** | A long agent run doesn't block an urgent fix: open another worktree off `main` and ship it. |
| 🔓 | **No lock-in** | It's plain `git worktree`. `git worktree list` shows everything, any editor opens it, and any CLI runs in it. Remove Treehouse and every worktree, branch and commit is still there. |

The catch: with five agents in five folders across three repositories, **you lose track**. Who is waiting on a permission prompt? Which PR is red? Which branch conflicts with `main`? That's what Treehouse is for.

---

## ◈ What Treehouse adds

<table>
<tr>
<td width="50%" valign="top">

### 🛰️ The Bridge
Every worktree of every repository in one list. Each lane shows its agent's state, model, elapsed time, PR, checks, ahead/behind and live activity. **Anything waiting on you sorts to the top**, whichever repository it's in.

### ◈ Live agent state
`● WORKING` · `◈ WAITING` · `◷ SCRIPT` · `○ IDLE` · `■ ERROR`. The state comes from the agent's own hooks, so the moment Claude asks for a permission you see it, get a desktop notification, and press `⏎ a` to answer. **`◷ SCRIPT`** means the agent's turn is over but it's waiting on a command or subagent it started in the background: the lane names the job and how long it has run, the Agent pane shows its latest output line, and the agent picks up on its own when the job finishes.

### 🌳 One-key worktrees
`n` → pick a repository from a list → name the branch → done. Treehouse checks the branch name, runs `.th/setup.sh`, copies `.env*`, and can start an agent with a task right away.

### 🧭 The worktree menu
`⏎` on any lane: attach or start its agent (or bring the terminal it runs in to the front, `F`), message it, open a **new terminal** with a shell or any installed AI CLI, resume an old session, open the editor, Finder or PR, rebase, merge, or delete the worktree with or without its branch.

### ⏮️ Resume any session
The last sessions that ran in a worktree, read from Claude Code's and Codex's own files (including sessions from before Treehouse), with id, model, age and first prompt. `c` continues the latest, in a new terminal or right there.

</td>
<td width="50%" valign="top">

### ⑂ Branches agents make
Agents create branches on the fly, and dynamic workflows spawn sub-worktrees. Treehouse tracks them from each worktree's reflog and the agent's own commands, credits the agent that made them, and nests sub-worktrees under their parent `↳` (a subagent's worktree under the worktree whose session spawned it). Deleting a worktree deletes its sub-worktrees too: the confirmation lists each one with what would be lost (uncommitted files, commits not pushed or merged; a squash merge that names the commits counts as merged) and any lock another tool put on it, which deleting overrides, and `D` drops their branches as well. This covers worktrees an agent adds anywhere with `git worktree add`, detached ones included, as long as the path can be read from its command. A sub-worktree whose parent was deleted outside Treehouse is marked `⚠ its parent worktree was deleted` instead of moving under the base checkout.

### 🐙 GitHub, built in
PRs, review state, checks and Actions runs for every repository, polled with ETags so idle polling doesn't use up your API limit. Open or check out PRs, request reviews, **hand a failing CI log or a conflict straight to the agent**, re-run failed jobs, spot flaky workflows.

### ✗ Conflict radar
`git merge-tree` predicts conflicts with the base branch **before** you merge, and names the files on the lane and in the PR view.

### 🎨 A theme for every worktree
34 terminal themes (sci-fi movies, AI, developer tools). Each worktree's terminal windows and tmux panes take its colors, and its lane's `▎` bar matches. Ten windows open, and you know at a glance which is which.

### 🖱️ Keyboard *and* mouse
Everything has a key, and everything is clickable. `M` hands the mouse back to your terminal to select and copy text. There are five UI themes, including a light one.

</td>
</tr>
</table>

<p align="center">
  <img src="docs/assets/states.svg" alt="An agent's lane cycling through WORKING, WAITING, SCRIPT and IDLE" width="100%">
</p>

<p align="center">
  <img src="docs/assets/screen-menu.svg" alt="The worktree menu: agent, resume a session, open in a new terminal, worktree actions" width="100%">
</p>

---

## 🤖 Supported AI agents

Treehouse works with any agent you can run in a terminal. How much it can see depends on what the agent reports:

| Agent | Launch in a worktree | Live state | Activity feed | Tokens · cost · context | Resume sessions |
|---|:---:|:---:|:---:|:---:|:---:|
| **Claude Code** (pick default, Opus, Sonnet or Haiku) | ✅ | ✅ hooks | ✅ every tool call | ✅ | ✅ `claude --resume` |
| **Codex** | ✅ | ✅ notify hook + rollouts | ✅ | — | ✅ `codex resume` |
| **Gemini CLI** | ✅ | — | — | — | — |
| **GitHub Copilot CLI** | ✅ | — | — | — | — |
| **Cursor Agent** | ✅ | — | — | — | — |
| **opencode** | ✅ | — | — | — | — |
| **Amp** | ✅ | — | — | — | — |
| **Aider** | ✅ | — | — | — | — |
| **Qwen Code** | ✅ | — | — | — | — |
| **Goose** | ✅ | — | — | — | — |
| **Crush** | ✅ | — | — | — | — |
| **any shell** | ✅ | — | — | — | — |

The worktree menu lists every CLI it finds on your `PATH` (keys `1`–`9`). Git, PR, CI and conflict tracking work for **every** worktree, whichever agent runs in it or whether any does.

### Terminals

New windows open in the terminal Treehouse runs in, or one you choose:

**Terminal.app** · **iTerm2** · **Ghostty** · **WezTerm** · **kitty** · **Alacritty** · **tmux** (windows or splits) · **Linux:** x-terminal-emulator, GNOME Terminal, Konsole, xterm · or any terminal through a command template, e.g. `terminal = "my-term --cwd {dir} -e sh -c {cmd}"`

---

## 🎨 Terminal themes

<p align="center">
  <img src="docs/assets/themes.svg" alt="34 terminal themes" width="100%">
</p>

| | |
|---|---|
| 🎬 **Sci-fi** | Matrix · Blade Runner · Tron · Dune · HAL 9000 · Interstellar · Nostromo · Ghost in the Shell · Her · Ex Machina · Akira · Arrival |
| 🧠 **AI** | Neural Net · Deep Blue · AlphaGo · Transformer · Claude · Copilot · Codex · Gemini · Turing |
| 💾 **Dev tools** | Commodore 64 · VT100 · Solarized · Windows 95 · VS Code · GitHub · Darcula · Dracula · Nord · Monokai · Xcode · Sublime Text · Game Boy |

Themes are handed out automatically, least used first, so neighbors always look different. Change one with `⏎` → `T`, or in the New worktree form. Every theme is checked for readable text, and every background is tinted so a themed window never passes for a plain black terminal. You can turn themes off in Settings (`color_terminals = false`).

---

## 📦 Install

**Requirements:** git 2.38+ (for `git merge-tree --write-tree`), on macOS or Linux. **Recommended:** tmux, and the GitHub CLI signed in (`gh auth login`).

**Prebuilt binary** (no Go needed). Download it from [Releases](https://github.com/jmartinez5120/treehouse/releases/latest), or:

```sh
os=$(uname -s | tr A-Z a-z); arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
v=$(curl -fsSL https://api.github.com/repos/jmartinez5120/treehouse/releases/latest | sed -n 's/.*"tag_name": "v\(.*\)".*/\1/p')
curl -fsSL "https://github.com/jmartinez5120/treehouse/releases/download/v$v/treehouse_${v}_${os}_${arch}.tar.gz" | tar -xz th
mkdir -p ~/.local/bin && mv th ~/.local/bin/
```

On macOS, a binary downloaded through a browser is quarantined; clear it with `xattr -d com.apple.quarantine ~/.local/bin/th`.

**With Go 1.24+:**

```sh
go install github.com/jmartinez5120/treehouse/cmd/th@latest
```

or from a clone:

```sh
git clone https://github.com/jmartinez5120/treehouse.git
cd treehouse && go build -o ~/.local/bin/th ./cmd/th
```

**Updating.** When a new release is out, the header shows `↑ v… ready · U`. Press `U` for what's new, the command to paste in a terminal (`c` copies it), or `u` to update in place. From a shell, `th update` does the same. Either way, the download is checked against the release's `checksums.txt` before it replaces `th`. Turn the check off under Settings › GitHub › updates.

## 🚀 Quick start

```sh
cd ~/code/my-repo && th      # adds this repository and opens the Bridge
th                           # anywhere else: every repository you've added
```

1. Press **`a`** and point Treehouse at your projects folder (say `~/git`). Add repositories with `space`, or all of them with `A`.
2. Press **`n`** for a new worktree: pick the repository, name the branch, choose the agent.
3. Watch the Bridge. When a lane turns **`◈ WAITING`**, press **`⏎`** then **`a`** to answer it.
4. Optional: see Claude sessions you start yourself, too:

```sh
th install-hooks --global
```

---

## ⌨️ Keys

| Key | | Key | |
|---|---|---|---|
| `1` `2` `3` `4` `,` | Bridge · Agents · PRs · CI · Settings | `n` | new worktree |
| `⏎` | the worktree's menu | `a` / `O` | add repositories / list them |
| `i` | message the agent | `x` | stop the agent |
| `r` / `m` | rebase onto base / merge base in | `p` | open the PR (pushes and creates it if needed) |
| `h` | hand a conflict or CI failure to the agent | `R` | re-run failed CI · restart session · request review |
| `/` / `s` | filter / sort (activity · name · state · repo) | `t` | cycle UI theme |
| `M` | select mode, to copy text with the mouse | `?` / `q` | help / quit |
| `F` | bring the agent's terminal to the front | | |

**Which terminal is which?** With many tabs open, select the worktree and press `F`: Treehouse finds the tab its agent runs in (by the agent's folder and tty), selects it and raises its window. It works for Terminal, iTerm2, WezTerm, kitty (with `allow_remote_control`) and tmux (it also raises the tab tmux is attached in). Ghostty, Alacritty and editor terminals can't be told which tab, so Treehouse brings the app forward and names the tty to look for. With two agents in one worktree, the first `F` goes to the lane's own session, else the one you can see and used last (Claude Code's own record of each process says which), and `F` again goes to the next. When no terminal shows the agent (no agent runs there, its tab was closed, or it sits in a tmux session nobody has open), a **No terminal found** pop-up says so; for tmux it gives the `tmux attach` command and offers to open it in a new window (`y`). The first time, macOS asks whether Treehouse may control your terminal.

**In the worktree menu:** `a` attach (or show its terminal) · `i` message · `x` stop · `Y` copy session id · `c` resume latest · `t` shell in a new terminal · `1`–`9` AI CLI in a new terminal · `T` terminal theme · `o` editor · `f` Finder · `y` copy path · `p` PR · `r` rebase · `m` merge · `R` remove repository · `d` / `D` delete worktree and its sub-worktrees (keep / drop branches)

**Agents** `s` stop the turn · `l` full log · `z` zoom · `r` resume with summary · `c` compact & restart  
**PRs** `c` check out into a worktree · `d` diff · `o` `$EDITOR` · `f` all PRs  
**CI** `w` watch · `l` full job log · `o` open on GitHub

---

## 🧬 How it works

<p align="center">
  <img src="docs/assets/diagram-flow.svg" alt="Repositories, worktrees, agents and signals flowing into the Bridge" width="100%">
</p>

- **Claude Code** reports through **hooks**. When Treehouse starts Claude in a worktree, it writes the hooks into that worktree's `.claude/settings.local.json`, which it also lists in `.git/info/exclude`. Each hook sends one line to a Unix socket and returns immediately. Token use, cost, context and history come from Claude's transcripts.
- **Codex** is tracked from its rollout files in `~/.codex/sessions`, and through its `notify` hook when Treehouse starts it.
- **git** is polled every few seconds and right after an agent edits, writes or runs a command. Remotes are fetched every 90 seconds, and the reflog shows which branches each worktree made.
- **GitHub** comes through your `gh` token: pull requests via GraphQL, Actions via REST, with ETags so an unchanged poll doesn't count against your 5,000 requests per hour.

> **🛡️ Treehouse only watches.** Hooks report and return. They never approve, deny or hold a tool call, so Claude Code's own permission prompts and settings stay in charge. When Treehouse isn't running, the hooks do nothing.

---

## 📚 Reference

<details>
<summary><b>Repositories</b>: add, remove, filter, per-repo settings</summary>

<br>

- **Add** with `a`. The first time, Treehouse asks where your repositories live (tab completes) and remembers it (`repos_dir`). Then `a` lists every repository there with its branch: `space` adds or removes one, `A` adds all, `→`/`←` walk into folders and back, `c` changes the location. Linked worktrees show as "worktree of …". From the shell: `th add ~/src/api ~/src/web`.
- **Remove** from a lane's `⏎` menu (`R`), the add list (`space` again), `O` then `d`, or `th remove <dir>`. This only stops watching; nothing on disk changes.
- **Agents anywhere**: when an agent reports from a repository you haven't added, Treehouse starts watching it (marked `◌` in `O`; `k` keeps it).
- `s` sorts by activity, name, state or **repo**; `/` filters by repository, branch or path.
- Each repository can override settings in its own `<repo>/.th.toml`.

</details>

<details>
<summary><b>New worktrees</b>: the form, setup, first task</summary>

<br>

- **Repository:** `⏎` opens a filterable list with paths and worktree counts.
- **Branch and path:** the branch name is checked as you type, and the path follows your `path_template`.
- **Agent:** Claude Code (with your model), Codex, or a plain shell.
- **Terminal theme:** pick one, or keep the automatic choice.
- **Start working right away:** send a first task, run `.th/setup.sh`, copy `.env*` from the base.
- New PRs can open as drafts, and after a PR merges, Treehouse can remove the worktree and branch, keep them, or ask.

</details>

<details>
<summary><b>Resuming sessions</b></summary>

<br>

The `⏎` menu lists the last five Claude Code and Codex sessions that ran in the worktree, read from the CLIs' own files, so sessions from before Treehouse count too. Each shows the session id, model, age and first prompt. `c` continues the latest, and `←→` chooses a new terminal or *here* (Treehouse's tmux). A session that's still running isn't offered, and one active a few minutes ago that Treehouse isn't tracking is flagged. The menu header shows the current session's full id and model, and `Y` copies it.

</details>

<details>
<summary><b>Branches agents make</b></summary>

<br>

- **Bridge:** each gets a `⑂` line under its worktree with its PR's state, checks and review, or its push state (`⑂ feat/x-tests PR #91 · ✓ 13/13 · ✓ approved`, `⑂ spike/y ↑2 local`). The Git pane shows who made each branch and when. A worktree created inside another (`.claude/worktrees/…`) is drawn as a `↳` sub-lane under its parent.
- **Agents:** each pane shows `on <branch> · ⑂ …` and logs `⑂ new branch …`.
- **PRs:** a PR from such a branch shows `⑂ branch ← worktree` and the agent that made it, and is listed even if you didn't open it.

</details>

<details>
<summary><b>Notifications</b></summary>

<br>

Desktop notifications fire when an agent waits on you, and, if you choose in Settings, when checks fail, a review is requested, a new conflict appears or a branch is pushed. Set `TH_NOTIFY=off` to silence them all.

</details>

<details>
<summary><b>Command line</b></summary>

<br>

```text
th [-C dir]                 open the TUI; inside a repository (or -C dir), add it too
th add <dir>...             add repositories
th remove <dir>...          stop watching repositories (nothing on disk is touched)
th repos                    list repositories
th install-hooks [--global | <worktree>]
th emit                     forward NDJSON events from stdin to the running TUI
th hook, th codex-notify   entry points the agents call
th version
```

</details>

<details>
<summary><b>Files and configuration</b></summary>

<br>

| Path | |
|---|---|
| `~/.config/th/config.toml` | settings and the `repos` list (the `,` screen writes it). Per-repo overrides go in `<repo>/.th.toml` |
| `~/.th/th.sock` | the socket hooks report to |
| `~/.th/events.ndjson` | every event, appended (rotates at 20 MB) |
| `~/.th/state.json` | agents Treehouse started, and each worktree's terminal theme |

`TH_HOME`, `TH_SOCK` and `TH_CONFIG` override these paths. Model prices for the cost column are built in, and can be overridden under `[pricing."<model-prefix>"]` with `input`, `output`, `cache_read`, `cache_write` (USD per million tokens) and `context`.

</details>

<details>
<summary><b>Known limits</b></summary>

<br>

- **In-progress CI logs:** GitHub only serves a job's log once the job finishes, so a running job shows its steps and timing, and `o` opens the live log on GitHub.
- **Flaky detection** works per run: it counts how often the same workflow failed on the base branch recently, not individual tests.
- **Live state** needs hooks, which only Claude Code and Codex provide. Other CLIs launch and get git, PR and CI tracking.
- **Terminal colors** apply to windows Treehouse opens. Windows that are already open keep theirs, though tmux panes change immediately. CLIs that set their own window title (like Claude Code) replace Treehouse's.
- **The built-in pane** hands the whole terminal to the agent until it exits; it isn't a split inside Treehouse.
- **Platforms:** macOS and Linux.

</details>

<details>
<summary><b>Coming from One Tree (onet) or deckhand</b></summary>

<br>

Treehouse used to be called One Tree (command `onet`), and before that deckhand. Running `th` once moves an existing install over: `~/.onet` (or `~/.deckhand`) → `~/.th`, `~/.config/onet` → `~/.config/th`, the Claude Code hooks in your worktrees and in `~/.claude/settings.json`, and the tmux session. A repository's `.onet.toml`, `.onet/setup.sh` and their deckhand versions are still read, and `ONET_*` environment variables still work.

</details>

---

## 🛠️ Develop

```sh
go test ./...                                      # includes a render check of every screen, size and theme
TH_DUMP=/tmp/th go test ./internal/ui -run TestDump # writes each screen as text
docs/demo/record.sh                                 # re-records docs/assets/demo.gif (needs vhs)
```

The demo is the real `th` binary in a throwaway HOME ([`docs/demo/setup.sh`](docs/demo/setup.sh)), with agents played by feeding Claude Code hook events to `th hook` ([`docs/demo/play.sh`](docs/demo/play.sh)).

Releases: pushing a `v*` tag runs [GoReleaser](https://goreleaser.com) ([`.goreleaser.yaml`](.goreleaser.yaml)), which tests, builds macOS and Linux binaries for amd64 and arm64, and publishes them with checksums.

Written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss). The product spec is [`design/HANDOFF.md`](design/HANDOFF.md), and the screen mockups are `design/*.dc.html`.

## 📄 License

[MIT](LICENSE) © jmartinez5120

<p align="center"><sub>◈ one tree · many branches · every agent in sight ◈</sub></p>
