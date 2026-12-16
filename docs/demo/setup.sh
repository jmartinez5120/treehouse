#!/usr/bin/env bash
# Builds a throwaway world for the demo recording: a fake HOME with two
# repositories, a few worktrees and a Treehouse config. Nothing outside $1 is
# touched. Usage: setup.sh <dir>
set -euo pipefail
D=$(cd "$1" && pwd -P)
H=$D/home
rm -rf "$H"
mkdir -p "$H/code" "$H/.config/th"

g() { git -c user.name=demo -c user.email=demo@example.com -c init.defaultBranch=main "$@"; }

repo() { # repo <name> <file:content>...
	local r=$H/code/$1; shift
	mkdir -p "$r"
	g -C "$r" init -q
	for fc in "$@"; do
		mkdir -p "$r/$(dirname "${fc%%:*}")"
		printf '%s\n' "${fc#*:}" >"$r/${fc%%:*}"
	done
	g -C "$r" add -A && g -C "$r" commit -qm "initial import"
	g -C "$r" commit -q --allow-empty -m "ci: cache go modules (#211)"
}
wt() { # wt <repo> <branch> <commits>
	local r=$H/code/$1 p=$H/code/worktrees/$1/${2//\//-}
	g -C "$r" worktree add -q -b "$2" "$p"
	for ((i = 1; i <= $3; i++)); do
		echo "// change $i" >>"$p/README.md"
		g -C "$p" commit -qam "wip $i"
	done
}

repo payments-api \
	"go.mod:module example.com/payments" \
	"README.md:# payments-api" \
	"auth/oauth.go:package auth" \
	"auth/pkce.go:package auth" \
	"limits/bucket.go:package limits"
repo web-app \
	"package.json:{\"name\":\"web-app\"}" \
	"README.md:# web-app" \
	"src/theme.ts:export const theme = {}"

wt payments-api feat/oauth-pkce 3
wt payments-api fix/rate-limit-race 1
wt web-app feat/dark-mode 2
# an agent's own worktree inside another one: shown nested under its parent
g -C "$H/code/worktrees/payments-api/feat-oauth-pkce" worktree add -q -b agent/pkce-tests \
	"$H/code/worktrees/payments-api/feat-oauth-pkce/.claude/worktrees/pkce-tests"
echo "dirty" >>"$H/code/worktrees/web-app/feat-dark-mode/src/theme.ts"

cat >"$H/.config/th/config.toml" <<TOML
theme = "spectrum"
repos = ["~/code/payments-api", "~/code/web-app"]
repos_dir = "~/code"

[worktrees]
  root = "~/code/worktrees"

[agents]
  open_in = "tmux-window"
  color_terminals = true

[github]
  poll = "1h"
TOML
echo "demo world ready in $H"
