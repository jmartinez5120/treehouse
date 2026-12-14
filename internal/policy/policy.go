// Package policy decides whether a tool call is held for approval (◈).
package policy

import (
	"path/filepath"
	"regexp"
	"strings"

	"deckhand/internal/config"
)

// Request describes one pending tool call.
type Request struct {
	Tool         string
	Input        map[string]any
	WorktreeRoot string // absolute
	Cwd          string
}

// Rules are the gates in force for one session.
type Rules struct {
	Gates       config.Gates
	Allowlist   []string
	Policies    []config.Policy
	AlwaysAllow []string
}

var (
	reGitPush = regexp.MustCompile(`(^|[\s;&|(])git\s+(-C\s+\S+\s+)?push\b`)
	reNetwork = regexp.MustCompile(`(^|[\s;&|(])(curl|wget|ssh|scp|sftp|rsync|nc|ncat|telnet|ftp|http|https|gh\s+api|docker\s+(pull|push|login)|npm\s+(install|i|add|publish)|pnpm\s+(install|i|add|publish)|yarn\s+(add|install)|pip3?\s+install|go\s+get|go\s+install|cargo\s+(add|install|publish)|brew\s+install)\b`)
	reSplit   = regexp.MustCompile(`\s*(?:&&|\|\||;|\||\n)\s*`)
	reEnv     = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*=\S*\s+)+`)
)

// Command extracts the Bash command from a tool input.
func Command(in map[string]any) string {
	if s, ok := in["command"].(string); ok {
		return s
	}
	return ""
}

// FilePath extracts the target path of a file tool.
func FilePath(in map[string]any) string {
	for _, k := range []string{"file_path", "notebook_path", "path"} {
		if s, ok := in[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// Evaluate returns the name of the policy that holds the call, or "".
func Evaluate(r Request, rules Rules) string {
	cmd := strings.TrimSpace(Command(r.Input))
	for _, a := range rules.AlwaysAllow {
		if a == r.Tool || (cmd != "" && a == cmd) {
			return ""
		}
	}
	isBash := r.Tool == "Bash"
	path := FilePath(r.Input)

	for _, p := range rules.Policies {
		tools := p.Tools
		if len(tools) == 0 {
			tools = []string{"Bash"}
		}
		if !contains(tools, r.Tool) || p.Match == "" {
			continue
		}
		re, err := regexp.Compile(p.Match)
		if err != nil {
			continue
		}
		subject := cmd
		if !isBash {
			subject = path
		}
		if subject != "" && re.MatchString(subject) {
			return p.Name
		}
	}
	if isBash && rules.Gates.GitPush && reGitPush.MatchString(cmd) {
		return "git-push"
	}
	if rules.Gates.Network {
		if r.Tool == "WebFetch" || r.Tool == "WebSearch" || (isBash && reNetwork.MatchString(cmd)) {
			return "network"
		}
	}
	if rules.Gates.WritesOutsideWorktree && isFileWrite(r.Tool) && path != "" && r.WorktreeRoot != "" {
		if !Inside(r.WorktreeRoot, resolve(r.Cwd, path)) {
			return "outside-worktree"
		}
	}
	if isBash && rules.Gates.BashOutsideAllowlist && cmd != "" && !Allowed(cmd, rules.Allowlist) {
		return "bash-allowlist"
	}
	return ""
}

func isFileWrite(tool string) bool {
	switch tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return true
	}
	return false
}

// Allowed reports whether every segment of a compound command starts with an
// allowlisted prefix (matched on word boundaries).
func Allowed(cmd string, allow []string) bool {
	for _, seg := range reSplit.Split(cmd, -1) {
		seg = strings.TrimSpace(strings.TrimLeft(seg, "("))
		seg = reEnv.ReplaceAllString(seg, "")
		if seg == "" || seg == "cd" || strings.HasPrefix(seg, "cd ") || seg == "true" {
			continue
		}
		ok := false
		for _, a := range allow {
			a = strings.TrimSpace(a)
			if a != "" && (seg == a || strings.HasPrefix(seg, a+" ")) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func resolve(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(cwd, p)
}

// Inside reports whether p is root or below it.
func Inside(root, p string) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if d, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		p = filepath.Join(d, filepath.Base(p))
	}
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
