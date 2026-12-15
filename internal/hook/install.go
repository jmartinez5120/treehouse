package hook

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// hookEvents are the Claude Code hook events Treehouse listens to.
var hookEvents = []string{"PreToolUse", "PostToolUse", "PostToolUseFailure", "Notification", "Stop", "UserPromptSubmit", "SessionStart", "SessionEnd", "PreCompact"}

// SelfPath returns the absolute path of the running Treehouse binary.
func SelfPath() string {
	if p, err := os.Executable(); err == nil {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return p
	}
	return "th"
}

// Install merges Treehouse's hooks into a Claude Code settings JSON file,
// replacing earlier Treehouse entries and keeping everything else.
func Install(settingsPath string) error {
	settings := map[string]any{}
	if b, err := os.ReadFile(settingsPath); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &settings); err != nil {
			return err
		}
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	cmd := shellQuote(SelfPath()) + " hook"
	for _, name := range hookEvents {
		var kept []any
		if list, ok := hooks[name].([]any); ok {
			for _, entry := range list {
				if !isOnetEntry(entry, cmd) {
					kept = append(kept, entry)
				}
			}
		}
		// The hook only reports and returns at once; the timeout just bounds a
		// stuck socket so it can never slow Claude down.
		h := map[string]any{"type": "command", "command": cmd, "timeout": 10}
		entry := map[string]any{"hooks": []any{h}}
		if strings.Contains(name, "ToolUse") {
			entry["matcher"] = "*"
		}
		hooks[name] = append(kept, entry)
	}
	settings["hooks"] = hooks
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(settings, "", "  ")
	return os.WriteFile(settingsPath, append(b, '\n'), 0o644)
}

func isOnetEntry(entry any, cmd string) bool {
	m, _ := entry.(map[string]any)
	list, _ := m["hooks"].([]any)
	for _, h := range list {
		hm, _ := h.(map[string]any)
		if c, _ := hm["command"].(string); c == cmd || isHookCmd(c, "th") || isHookCmd(c, "onet") || isHookCmd(c, "deckhand") { // onet, deckhand: Treehouse's old names
			return true
		}
	}
	return false
}

// InstallWorktree writes hooks to <wt>/.claude/settings.local.json and keeps
// that file out of git via the repository's info/exclude.
func InstallWorktree(wt string) error {
	if err := Install(filepath.Join(wt, ".claude", "settings.local.json")); err != nil {
		return err
	}
	out, err := exec.Command("git", "-C", wt, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return nil
	}
	excl := filepath.Join(strings.TrimSpace(string(out)), "info", "exclude")
	b, _ := os.ReadFile(excl)
	if strings.Contains(string(b), ".claude/settings.local.json") {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(excl), 0o755)
	f, err := os.OpenFile(excl, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	defer f.Close()
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		f.WriteString("\n")
	}
	_, err = f.WriteString("# Treehouse hooks\n.claude/settings.local.json\n")
	return err
}

// GlobalSettingsPath is ~/.claude/settings.json.
func GlobalSettingsPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude", "settings.json")
}

func shellQuote(s string) string {
	if !strings.ContainsAny(s, " '\"$\\") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// isHookCmd matches "<…/>name hook" and "'<…/>name' hook".
func isHookCmd(c, name string) bool {
	return strings.HasSuffix(c, "/"+name+" hook") || c == name+" hook" || strings.HasSuffix(c, "/"+name+"' hook")
}
