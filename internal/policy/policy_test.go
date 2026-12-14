package policy

import (
	"testing"

	"deckhand/internal/config"
)

func rules() Rules {
	c := config.Default()
	return Rules{Gates: c.Agents.Gates, Allowlist: c.Agents.BashAllowlist, Policies: c.Agents.Policies}
}

func bash(cmd string) Request {
	return Request{Tool: "Bash", Input: map[string]any{"command": cmd}, WorktreeRoot: "/tmp/wt", Cwd: "/tmp/wt"}
}

func TestEvaluate(t *testing.T) {
	cases := []struct {
		req  Request
		want string
	}{
		{bash("pnpm run migrate:dev"), "db-write"},
		{bash("git push origin feat/x"), "git-push"},
		{bash("git status && git diff"), ""},
		{bash("curl https://example.com"), "network"},
		{bash("pnpm install"), "network"},
		{bash("FOO=1 go test ./..."), ""},
		{bash("cd sub && go test ./... | tail -5"), ""},
		{bash("terraform apply"), "bash-allowlist"},
		{bash("rm -rf node_modules"), "destructive"},
		{Request{Tool: "Write", Input: map[string]any{"file_path": "/etc/hosts"}, WorktreeRoot: "/tmp/wt", Cwd: "/tmp/wt"}, "outside-worktree"},
		{Request{Tool: "Edit", Input: map[string]any{"file_path": "src/a.go"}, WorktreeRoot: "/tmp/wt", Cwd: "/tmp/wt"}, ""},
		{Request{Tool: "WebFetch", Input: map[string]any{"url": "x"}}, "network"},
		{Request{Tool: "Read", Input: map[string]any{"file_path": "/etc/hosts"}}, ""},
	}
	for _, c := range cases {
		if got := Evaluate(c.req, rules()); got != c.want {
			t.Errorf("%s %v: got %q want %q", c.req.Tool, c.req.Input, got, c.want)
		}
	}
}

func TestAlwaysAllow(t *testing.T) {
	r := rules()
	r.AlwaysAllow = []string{"terraform apply"}
	if got := Evaluate(bash("terraform apply"), r); got != "" {
		t.Fatalf("always-allowed command held by %q", got)
	}
}

func TestGatesOff(t *testing.T) {
	r := rules()
	r.Gates = config.Gates{}
	r.Policies = nil
	if got := Evaluate(bash("git push"), r); got != "" {
		t.Fatalf("held with gates off: %q", got)
	}
}
