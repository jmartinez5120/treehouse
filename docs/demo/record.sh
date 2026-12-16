#!/usr/bin/env bash
# Records docs/assets/demo.gif: the real th binary in a throwaway world
# (setup.sh) with scripted agents (play.sh). Needs vhs (brew install vhs).
# Run from anywhere: docs/demo/record.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$here/../.." && pwd -P)
# resolved (pwd -P): on macOS $TMPDIR sits behind the /var → /private/var
# link, and git reports resolved paths, so HOME must match them for ~ to show.
export DEMO=$(cd "$(mktemp -d "${TMPDIR:-/tmp}/th-demo.XXXXXX")" && pwd -P)
trap 'TMUX_TMPDIR=$DEMO/tmux tmux -L default kill-server 2>/dev/null; pkill -f "$DEMO" 2>/dev/null; rm -rf "$DEMO"' EXIT
mkdir -p "$DEMO/bin" "$DEMO/tmux"
(cd "$root" && go build -o "$DEMO/bin/th" ./cmd/th)
cp "$here/play.sh" "$DEMO/bin/play"
"$here/setup.sh" "$DEMO"
cd "$root" && vhs "$here/demo.tape"
