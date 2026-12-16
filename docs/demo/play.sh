#!/usr/bin/env bash
# Plays three Claude Code agents for the demo: each one is the real
# `th hook` command fed the JSON Claude Code would give it, plus a transcript
# so tokens and cost move. Usage: play.sh <dir> (after setup.sh <dir>)
set -uo pipefail
D=$(cd "$1" && pwd -P)
H=$D/home
TH=${TH:-th}
export HOME=$H TH_NOTIFY=off
W=$H/code/worktrees

# wait for the TUI's socket
for _ in $(seq 100); do [ -S "$H/.th/th.sock" ] && break; sleep 0.1; done

hook() { # hook <session> <cwd> <json fields>
	printf '{"session_id":"%s","cwd":"%s","transcript_path":"%s",%s}' \
		"$1" "$2" "$D/$1.jsonl" "$3" | "$TH" hook
}
usage() { # usage <session> <model> <in> <out>: one more assistant turn in the transcript
	printf '{"type":"assistant","sessionId":"%s","timestamp":"%s","message":{"id":"m%s","model":"%s","role":"assistant","content":[],"usage":{"input_tokens":%s,"cache_read_input_tokens":%s,"output_tokens":%s}}}\n' \
		"$1" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$RANDOM$RANDOM" "$2" "$3" "$(($3 * 3))" "$4" >>"$D/$1.jsonl"
}
start() { # start <session> <cwd> <model> <prompt>
	: >"$D/$1.jsonl"
	usage "$1" "$3" 1200 40
	hook "$1" "$2" '"hook_event_name":"SessionStart","source":"startup"'
	hook "$1" "$2" "\"hook_event_name\":\"UserPromptSubmit\",\"prompt\":\"$4\""
}
tool() { # tool <session> <cwd> <tool> <input json> [response json]
	local resp=${5:-'{}'}
	hook "$1" "$2" "\"hook_event_name\":\"PreToolUse\",\"tool_name\":\"$3\",\"tool_input\":$4"
	hook "$1" "$2" "\"hook_event_name\":\"PostToolUse\",\"tool_name\":\"$3\",\"tool_input\":$4,\"tool_response\":$resp"
}
bash_() { tool "$1" "$2" Bash "{\"command\":\"$3\"}" "{\"stdout\":\"$4\"}"; }

A=$W/payments-api/feat-oauth-pkce
B=$W/payments-api/fix-rate-limit-race
C=$W/web-app/feat-dark-mode
OPUS=claude-opus-5-5 SONNET=claude-sonnet-5-5

start a1 "$A" $OPUS "add PKCE to the OAuth flow and cover it with tests"
start b1 "$B" $SONNET "fix the race in the rate limiter bucket refill"
sleep 1
start c1 "$C" $SONNET "add a dark mode toggle to the settings page"

tool a1 "$A" Read "{\"file_path\":\"$A/auth/oauth.go\"}"
tool b1 "$B" Grep "{\"pattern\":\"refill\",\"path\":\"$B/limits\"}"
sleep 0.8
tool c1 "$C" Read "{\"file_path\":\"$C/src/theme.ts\"}"
usage a1 $OPUS 18000 900
sleep 0.8
tool a1 "$A" Edit "{\"file_path\":\"$A/auth/pkce.go\",\"old_string\":\"a\",\"new_string\":\"a\\nb\\nc\\nd\\ne\\nf\\ng\\nh\\ni\\nj\\nk\\nl\"}"
bash_ b1 "$B" "cd limits && go test -race -run TestBucket ./... 2>&1 | tail -3" "--- FAIL: TestBucketRefill\\nFAIL example.com/payments/limits 0.41s"
sleep 0.8
tool c1 "$C" Write "{\"file_path\":\"$C/src/components/ThemeToggle.tsx\",\"content\":\"1\\n2\\n3\\n4\\n5\\n6\\n7\\n8\\n9\\n10\\n11\\n12\\n13\\n14\\n15\\n16\\n17\\n18\\n19\\n20\\n21\\n22\\n23\\n24\\n25\\n26\\n27\\n28\\n29\\n30\\n31\\n32\\n33\\n34\\n35\\n36\\n37\\n38\"}"
usage b1 $SONNET 22000 1400
sleep 0.8
tool b1 "$B" Edit "{\"file_path\":\"$B/limits/bucket.go\",\"old_string\":\"a\\nb\\nc\",\"new_string\":\"a\\nmu.Lock()\\ndefer mu.Unlock()\\nb\\nc\"}"
bash_ a1 "$A" "go test ./auth/... -run PKCE -v | grep -E 'PASS|FAIL'" "ok  example.com/payments/auth 0.12s"
sleep 0.8
bash_ c1 "$C" "npm test -- --watch=false" "Tests: 14 passed, 14 total"
usage c1 $SONNET 30000 2100
sleep 0.8
bash_ b1 "$B" "go test -race -count=20 ./limits/..." "ok  example.com/payments/limits 3.84s"
tool a1 "$A" Bash "{\"command\":\"git push -u origin feat/oauth-pkce\",\"description\":\"push the branch\"}"
sleep 1
# the waiting agent: Claude Code asks for permission
hook a1 "$A" '"hook_event_name":"Notification","message":"Claude needs your permission to use Bash: git push -u origin feat/oauth-pkce"'
usage a1 $OPUS 64000 4200
bash_ c1 "$C" "git commit -am 'feat: dark mode toggle'" "[feat/dark-mode 3f2a91c] feat: dark mode toggle"
sleep 1
hook b1 "$B" '"hook_event_name":"Stop"'
usage c1 $SONNET 41000 2600

# keep going quietly so the sessions stay live while the tape looks around
files=(src/settings/Page.tsx src/settings/Page.test.tsx src/theme.ts src/hooks/useTheme.ts src/App.tsx)
for i in $(seq 40); do
	sleep 1.6
	f=${files[i % ${#files[@]}]}
	case $((i % 4)) in
	0) tool c1 "$C" Edit "{\"file_path\":\"$C/$f\",\"old_string\":\"a\\nb\",\"new_string\":\"a\\nb\\nc\\nd\\ne\"}" ;;
	1) bash_ c1 "$C" "npx tsc --noEmit && npm run lint -- src/settings" "✓ no problems" ;;
	*) tool c1 "$C" Read "{\"file_path\":\"$C/$f\"}" ;;
	esac
	usage c1 $SONNET 1500 90
done
