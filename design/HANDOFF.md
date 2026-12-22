# One Tree — design handoff

A terminal UI (TUI) that is the one place to **create git worktrees, run AI coding
agents in them (Claude Code, Codex), and watch git, GitHub PRs, conflicts and CI**
for all of them at once.

Working name in the mockups: **One Tree**. The repo is `worktree-manager`; rename freely.

Live design canvas (owner only):
https://claude.ai/code/artifact/a139eed8-4bfe-4cfe-a8f7-dc6c4b30707e

---

## 1. How to read the design files

Each `*.dc.html` file in this folder is one screen, drawn at **1440×900** as an
HTML mockup of the terminal. They are not runnable here (they need the design
canvas's runtime), but the markup is plain HTML with inline styles, so read them
for exact **text, layout, glyphs, colors and keybindings**.

- `{{holes}}` and `<sc-if>` / `<sc-for>` are the canvas's template syntax. The
  `<script type="text/x-dc">` block at the bottom holds a few lines of demo
  logic (theme cycling, the autostart toggle in New worktree).
- Colors are CSS variables (`var(--fg)`, `var(--wt)` …). Their values per theme
  are in section 5 below and in the `<style>` block of every file.
- All data in the mockups is **sample data** (`acme/payments-api`, PR numbers,
  timings, people). Nothing in it is real.
- `canvas.json` is the canvas layout; ignore it for implementation.

| File | Screen |
|---|---|
| `Main.dc.html` | **1 · Bridge** — the home screen |
| `Agents.dc.html` | **2 · Agents** — every live agent session at once |
| `PRs.dc.html` | **3 · PRs** — pull requests + conflict resolution |
| `CI.dc.html` | **4 · CI** — workflow runs, live job, failures |
| `NewWorktree.dc.html` | **n** — new worktree dialog |
| `Settings.dc.html` | **,** — settings |
| `Bridge-*.dc.html`, `Agents-spectrum`, `PRs-spectrum` | the same screens in other themes (reference only) |

---

## 2. Screens

### Global chrome (every screen)
- **Header**: `◈ One Tree ▸ <owner/repo>`, view tabs `1 Bridge · 2 Agents · 3 PRs · 4 CI · , Settings`,
  right side: GitHub auth state, last sync age, worktree count, live agent count, clock.
- **Footer**: inverse status bar with the keybindings for the current screen,
  `t theme: <name>` and a mode label (`NORMAL`, `INSERT`, `SETTINGS`).
- Panes are boxes with the title set into the top border (`┌─ TITLE ─`).

### 1 · Bridge (`Main.dc.html`) — three panes + ticker
1. **Worktrees** (left, 430px ≈ 55 cols). One lane per worktree, 4 lines each:
   - branch name + state badge: `◈ APPROVE`, `● RUNNING`, `✗ CONFLICT`, `■ ERROR`, `BASE`,
     `◷ SCRIPT` (the agent's turn is over but a command or subagent it started in the
     background still runs; color `info`; the lane's line 2 reads `waiting on N background
     job(s) · <elapsed>` and line 4 names the job)
   - provider · model · elapsed · tool-call count
   - PR number · checks `2/3` · review state · ahead/behind
   - activity sparkline (`▁▂▅▇█`) + the agent's current action
   - Selected lane: `▶` marker, highlighted background, outline.
2. **Agent** (center, flexible). Selected worktree's session:
   - session meta (provider, session id, pid, path), metrics (elapsed, tokens in/out, cost, context %)
   - activity log: `HH:MM:SS  TAG  detail` with tags `READ THINK EDIT WRITE BASH HOOK WAIT ERROR`;
     edits show `+N −M`.
   - **Approval box** when a hook is holding a tool call: the command, the policy that held it,
     how long it has waited, the agent's stated reason, and actions
     `a approve · A always allow · d deny · e edit command · v view diff`.
   - a one-line input to message the agent (`i`).
3. **Git · GitHub** (right, 400px ≈ 50 cols): branch, base, ahead/behind, last push,
   working-tree file list (`M`, `?`), the PR (title, checks, review, mergeable),
   **Conflict radar**, and a short GitHub event feed.
4. **Events ticker** above the footer: one line of the latest events across all worktrees.

**Conflict radar** = files changed in this worktree that are also changed in another
live worktree (or on the base since the merge-base). Warn before the PR conflicts.

### 2 · Agents (`Agents.dc.html`)
Summary strip (sessions by state, today's tokens / cost / tool calls / commits / PRs)
over a 2×2 grid of session panes. Each pane: provider + state badge, metrics with a
context bar, the last ~7 log lines, and a "now:" line. Errored sessions offer
`r resume with summary · c compact & restart · x discard worktree`.
Keys: arrows move, `⏎` attach (full-screen into that session), `a`, `i`, `s` stop,
`R` restart, `l` full log, `z` zoom pane.

### 3 · PRs (`PRs.dc.html`)
- Table: PR · title · worktree · by (agent or you) · checks · review · merge state · updated.
- **Conflict pane** for the selected PR: what moved on the base, conflicting files with hunk
  counts, a preview of the conflict markers, and actions
  `h hand to agent · r rebase onto main · m merge main in · o open in $EDITOR`.
  "Hand to agent" sends the worktree's agent a pre-written prompt (shown under the buttons).
- **Checks / Review / GitHub sync** pane: jobs with durations, stale-after-rebase warning,
  requested reviewers + CODEOWNERS, poll source, rate limit, watched branches.

### 4 · CI (`CI.dc.html`)
- Summary: running / failing / passed today / queued, median run, Actions minutes used.
- **Workflow runs** table: latest run per worktree branch plus `main` (including scheduled
  workflows): status, workflow file, worktree, PR, trigger (`push · claude-code`, `schedule`,
  `merge · you`), commit, per-job glyphs (`✓✓●○`), duration, start time.
- **Run pane**: jobs as a pipeline (`lint → unit → integration → deploy-preview`), the step list
  of the running job, and a live log tail (`w` watch, `l` full log).
- **Failure pane**: job, step, exit code, failing test output, "no agent has seen this yet",
  flaky-test detection (e.g. failed 3 of the last 20 runs on main), and
  `h hand log to agent · R re-run failed jobs · l full log · o open on GitHub`.

### New worktree (`NewWorktree.dc.html`)
Required: repository (read-only), **base** (branch + last fetch), **branch** (with
availability check), **path** (prefilled from the root dir in Settings; link to change it),
**provider** (Claude Code / Codex / none, shell only).

**"Start working right away" is optional and closed by default.**
- Closed → create the worktree, open a terminal there and start the provider
  **interactively**. Nothing is sent to the agent. Button: `⏎ create & open claude`.
- Open → `task` (first prompt; blank still means interactive), `setup`
  (install, copy `.env*`, open draft PR on first push) and `◈ approve` gates
  (Bash outside allowlist, git push, network, writes outside the worktree).
  Button: `⏎ create & start agent`.
- A preview shows the exact commands that will run (`git worktree add …`, `tmux new-window …`).

### Settings (`Settings.dc.html`)
Saved to `~/.config/onet/config.toml`; per-repo overrides in `.onet.toml`.
- **Worktrees**: root directory (default `~/worktrees`, with existence/size check), path
  template `{root}/{repo}/{branch-slug}` with a live example, branch prefix, after-merge
  behaviour (remove / keep / ask), on-create setup.
- **Agents**: default provider, command per provider, open sessions in (tmux window / tmux
  split / built-in pane), max live agents (extra ones queue), default approval gates.
- **Appearance**: theme picker (5 cards) + the spectrum color legend.
- **GitHub**: auth via `gh`, poll interval, notifications, new PRs as draft/ready,
  **when CI fails**: notify / notify + offer log to agent / send log to agent.

---

## 3. Keybindings

| Key | Action |
|---|---|
| `1` `2` `3` `4` `,` | Bridge · Agents · PRs · CI · Settings |
| `n` | new worktree |
| `⏎` | attach to the selected worktree's session |
| `a` / `A` / `d` / `e` / `v` | approve · always allow · deny · edit command · view diff |
| `i` | message the agent |
| `F` | bring the agent's terminal to the front: the tmux pane, or the tab of the user's own terminal it runs in (found by the agent's folder and tty) |
| `r` / `m` | rebase onto base · merge (context dependent) |
| `p` | open PR |
| `h` | hand conflict / CI log to the agent |
| `R` | re-run failed CI jobs (CI) · restart session (Agents) |
| `x` | kill agent / discard worktree |
| `/` | filter · `s` sort |
| `t` | cycle theme |
| `?` help · `q` quit |

---

## 4. Integrations the UI assumes

**One event stream.** Every source turns into one record type, sent as NDJSON over a
Unix socket (`~/.onet/onet.sock`):

```json
{"ts":"2026-12-12T15:28:15Z","worktree":"feat/oauth-pkce","provider":"claude-code",
 "session":"7f2c91e","kind":"hook","tool":"Bash","detail":"pnpm run migrate:dev",
 "policy":"db-write","state":"held"}
```
`kind`: `read | think | edit | write | bash | hook | wait | error | git | gh | ci | job`.
A `job` is a background job the agent waits on: `state` is `start`, then its final status
(`completed | failed | killed`), with `task` holding its id.

| Source | How |
|---|---|
| Claude Code | hooks (`PreToolUse`, `PostToolUse`, `Notification`, `Stop`) post to the socket; `PreToolUse` **blocks until the TUI answers** for gated tools (this is the `◈` approval). Transcripts under `~/.claude/projects/` for back-fill, tokens and cost, and background jobs: a tool result with `backgroundTaskId` (Bash) or `agentId` + `isAsync` (subagent) starts one; a `<task-notification>` with its `<task-id>` and `<status>` ends it. |
| Codex | App Server (JSON-RPC 2.0): thread / turn / item events, approvals. |
| git | `git worktree list --porcelain`, `git status --porcelain=v2 --branch`, a file watcher per worktree. Conflict prediction: `git merge-tree --write-tree <base> <branch>`; radar: intersect `git diff --name-only <merge-base>...HEAD` (+ working tree) across worktrees. |
| GitHub | `gh` auth token; GraphQL for PRs, reviews and check rollups; REST with ETag polling (default 15s) so unchanged polls don't count against the rate limit. |
| CI | GitHub Actions REST: workflow runs per branch, jobs + steps, job logs (tail for the live view, failing step for the failure pane). Flaky = same test failing intermittently across recent runs on the base. |
| Terminal | Sessions start in tmux (window or split) or a built-in pane, cwd = the worktree. |

---

## 5. Themes

Five themes; every color in the UI is one of these tokens. `t` cycles them; Settings picks one.

**Spectrum** gives each function its own color:
worktrees & branches = teal · agents = violet · local git & file edits = orange ·
GitHub, PRs & CI = blue · `◈` approvals = yellow · conflicts & failures = red ·
passing & clean = green · hooks & radar warnings = pink.
In the single-color themes the function tokens fold into `--fg` / `--hi`.

| token | amber | green | ice | paper | spectrum |
|---|---|---|---|---|---|
| `--bg` | `#0D0B07` | `#060C08` | `#070B0E` | `#F6F1E6` | `#0E0F13` |
| `--panel` | `#110E09` | `#0A140D` | `#0B1318` | `#EDE5D3` | `#14161C` |
| `--sel` | `#2A1F0A` | `#10261A` | `#12232D` | `#E3D6B8` | `#1C2130` |
| `--line` | `#4A3A1C` | `#1F4A2C` | `#23455A` | `#B9AA8C` | `#2D3240` |
| `--line2` | `#2A2112` | `#15301E` | `#16303F` | `#D9CDB4` | `#222632` |
| `--fg` | `#FFB000` | `#4BE37A` | `#7FD8FF` | `#2A2418` | `#D8DEE9` |
| `--hi` | `#FFC94D` | `#A6FFBF` | `#C8F0FF` | `#8A4B00` | `#FFFFFF` |
| `--dim` | `#A8874A` | `#4FA86A` | `#5E9DBA` | `#5E5340` | `#8A93A6` |
| `--on` | `#0D0B07` | `#060C08` | `#070B0E` | `#F6F1E6` | `#0E0F13` |
| `--ok` | `#8BD66B` | `#9BF5B8` | `#7EE2A8` | `#1F5F23` | `#68D391` |
| `--err` | `#FF6B5B` | `#FF7A6B` | `#FF7A7A` | `#A31F14` | `#FC8181` |
| `--warn` | `#FF8A3D` | `#FFB25B` | `#FFB067` | `#8A3F05` | `#F687B3` |
| `--info` | `#6CC4FF` | `#6CD8FF` | `#B9A6FF` | `#1559B0` | `#90CDF4` |
| `--approve` | `#FFC94D` | `#F4E76B` | `#FFE27A` | `#6B5000` | `#F6E05E` |
| `--bash` | `#F2E6C9` | `#D8FFE2` | `#E4F6FF` | `#3B3326` | `#E2E8F0` |
| `--edit` | `#FFC94D` | `#A6FFBF` | `#C8F0FF` | `#8A4B00` | `#F6AD55` |
| `--wt` | `#FFC94D` | `#A6FFBF` | `#C8F0FF` | `#8A4B00` | `#4FD1C5` |
| `--agent` | `#FFB000` | `#4BE37A` | `#7FD8FF` | `#2A2418` | `#B794F6` |
| `--git` | `#FFB000` | `#4BE37A` | `#7FD8FF` | `#2A2418` | `#F6AD55` |
| `--gh` | `#FFC94D` | `#A6FFBF` | `#C8F0FF` | `#8A4B00` | `#63B3ED` |
| `--bwt` | `#4A3A1C` | `#1F4A2C` | `#23455A` | `#B9AA8C` | `#4FD1C5` |
| `--bagent` | `#FFB000` | `#4BE37A` | `#7FD8FF` | `#2A2418` | `#B794F6` |
| `--bgit` | `#4A3A1C` | `#1F4A2C` | `#23455A` | `#B9AA8C` | `#F6AD55` |
| `--bgh` | `#4A3A1C` | `#1F4A2C` | `#23455A` | `#B9AA8C` | `#63B3ED` |
| `--merged` | `#C792FF` | `#C792FF` | `#D08CFF` | `#6F2DA8` | `#C77DFF` |

Token meanings: `bg` screen · `panel` raised surface · `sel` selection / callouts ·
`line` borders · `line2` faint rules · `fg` text · `hi` emphasis · `dim` secondary text ·
`on` text on filled bars/buttons · `ok` `err` `warn` `info` status · `approve` `◈` ·
`bash` shell text · `edit` file changes · `wt` `agent` `git` `gh` function colors ·
`bwt` `bagent` `bgit` `bgh` pane borders per function ·
`merged` a merged PR (`PR #90 MERGED`; an open PR's label is `ok`, a draft's is `approve`, all bold).

Every text color passes WCAG 4.5:1 on `bg` and on `sel` in all five themes. Keep it that way.
Status is never color-only: always pair with a glyph (`✓ ✗ ● ○ ◈ ◷ ■ ⚠`).

---

## 6. Open decisions (not designed yet)

- Language / TUI framework (e.g. Go + Bubble Tea, Rust + Ratatui).
- Behaviour below ~140 columns (stack the right pane under the center one?).
- Attach mode: hand the whole terminal to the agent's TTY, or embed it in a pane.
- Persistence of event history between runs.
