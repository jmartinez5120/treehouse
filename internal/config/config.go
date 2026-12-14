// Package config loads and saves ~/.config/deckhand/config.toml, with per-repo
// overrides from <repo>/.deckhand.toml.
package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type Worktrees struct {
	Root           string `toml:"root"`
	PathTemplate   string `toml:"path_template"`
	BranchPrefix   string `toml:"branch_prefix"`
	AfterMerge     string `toml:"after_merge"` // remove | keep | ask
	RunSetupScript bool   `toml:"run_setup_script"`
	CopyEnv        bool   `toml:"copy_env"`
}

type Policy struct {
	Name  string   `toml:"name"`
	Match string   `toml:"match"` // regexp over the Bash command (or file path for file tools)
	Tools []string `toml:"tools"` // empty = Bash
}

type Gates struct {
	BashOutsideAllowlist  bool `toml:"bash_outside_allowlist"`
	GitPush               bool `toml:"git_push"`
	Network               bool `toml:"network"`
	WritesOutsideWorktree bool `toml:"writes_outside_worktree"`
}

type Agents struct {
	DefaultProvider string   `toml:"default_provider"` // claude-code | codex | shell
	ClaudeCommand   string   `toml:"claude_command"`
	CodexCommand    string   `toml:"codex_command"`
	OpenIn          string   `toml:"open_in"` // tmux-window | tmux-split | built-in
	MaxLive         int      `toml:"max_live"`
	Gates           Gates    `toml:"gates"`
	BashAllowlist   []string `toml:"bash_allowlist"`
	Policies        []Policy `toml:"policies"`
	// AlwaysAllow is keyed by repository root path; entries are exact Bash
	// commands or tool names that "A always allow" added.
	AlwaysAllow map[string][]string `toml:"always_allow"`
}

type GitHub struct {
	Poll                  string `toml:"poll"`
	NotifyChecksFail      bool   `toml:"notify_checks_fail"`
	NotifyReviewRequested bool   `toml:"notify_review_requested"`
	NotifyConflict        bool   `toml:"notify_conflict"`
	NotifyPush            bool   `toml:"notify_push"`
	NewPR                 string `toml:"new_pr"`     // draft | ready
	OnCIFail              string `toml:"on_ci_fail"` // notify | offer | send
}

// Price is USD per million tokens.
type Price struct {
	Input      float64 `toml:"input"`
	Output     float64 `toml:"output"`
	CacheRead  float64 `toml:"cache_read"`
	CacheWrite float64 `toml:"cache_write"`
	Context    int     `toml:"context"`
}

type Config struct {
	Theme     string           `toml:"theme"`
	Base      string           `toml:"base"` // base branch; empty = remote default
	Worktrees Worktrees        `toml:"worktrees"`
	Agents    Agents           `toml:"agents"`
	GitHub    GitHub           `toml:"github"`
	Pricing   map[string]Price `toml:"pricing"` // key: substring of the model id
}

// Default returns the settings shown in the Settings mockup.
func Default() Config {
	return Config{
		Theme: "amber",
		Worktrees: Worktrees{
			Root:           "~/worktrees",
			PathTemplate:   "{root}/{repo}/{branch-slug}",
			BranchPrefix:   "feat/",
			AfterMerge:     "ask",
			RunSetupScript: true,
			CopyEnv:        true,
		},
		Agents: Agents{
			DefaultProvider: "claude-code",
			ClaudeCommand:   "claude",
			CodexCommand:    "codex",
			OpenIn:          "tmux-window",
			MaxLive:         4,
			Gates:           Gates{true, true, true, true},
			BashAllowlist: []string{
				"ls", "cat", "head", "tail", "wc", "pwd", "echo", "grep", "rg", "find", "fd", "sed -n", "jq", "tree", "diff",
				"git status", "git diff", "git log", "git show", "git branch", "git add", "git commit", "git checkout", "git switch",
				"git stash", "git rev-parse", "git restore", "git fetch", "git merge-base",
				"go build", "go test", "go vet", "go run", "gofmt", "cargo build", "cargo test", "cargo check", "cargo clippy",
				"npm test", "npm run", "pnpm test", "pnpm run test", "pnpm lint", "pnpm build", "pnpm typecheck", "pnpm exec", "yarn test",
				"npx tsc", "npx vitest", "npx jest", "pytest", "python -m pytest", "make", "mkdir", "touch",
			},
			Policies: []Policy{
				{Name: "db-write", Match: `migrat(e|ion)|psql|prisma (db|migrate)|DROP |TRUNCATE `},
				{Name: "destructive", Match: `rm -rf|git reset --hard|git clean -[a-z]*f|git push .*--force`},
			},
			AlwaysAllow: map[string][]string{},
		},
		GitHub: GitHub{
			Poll:                  "15s",
			NotifyChecksFail:      true,
			NotifyReviewRequested: true,
			NotifyConflict:        true,
			NewPR:                 "draft",
			OnCIFail:              "offer",
		},
		Pricing: map[string]Price{},
	}
}

// Path is the global config file.
func Path() string {
	if p := os.Getenv("DECKHAND_CONFIG"); p != "" {
		return p
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "deckhand", "config.toml")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "deckhand", "config.toml")
}

// Load reads the global config and then the repo override (if repoRoot != "").
func Load(repoRoot string) (Config, error) {
	c := Default()
	if _, err := os.Stat(Path()); err == nil {
		if _, err := toml.DecodeFile(Path(), &c); err != nil {
			return c, err
		}
	}
	if repoRoot != "" {
		p := filepath.Join(repoRoot, ".deckhand.toml")
		if _, err := os.Stat(p); err == nil {
			if _, err := toml.DecodeFile(p, &c); err != nil {
				return c, err
			}
		}
	}
	if c.Agents.AlwaysAllow == nil {
		c.Agents.AlwaysAllow = map[string][]string{}
	}
	if c.Agents.MaxLive <= 0 {
		c.Agents.MaxLive = 4
	}
	return c, nil
}

// Save writes the global config file.
func Save(c Config) error {
	if err := os.MkdirAll(filepath.Dir(Path()), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.WriteString("# deckhand settings · per-repo overrides go in <repo>/.deckhand.toml\n")
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return err
	}
	tmp := Path() + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, Path())
}

// PollInterval parses GitHub.Poll (default 15s, minimum 5s).
func (c Config) PollInterval() time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(c.GitHub.Poll))
	if err != nil || d <= 0 {
		return 15 * time.Second
	}
	if d < 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

// ExpandHome turns a leading ~ into the home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, strings.TrimPrefix(p, "~"))
	}
	return p
}

// Tilde shortens a path under the home directory to ~/...
func Tilde(p string) string {
	h, _ := os.UserHomeDir()
	if h != "" && (p == h || strings.HasPrefix(p, h+"/")) {
		return "~" + strings.TrimPrefix(p, h)
	}
	return p
}

// BranchSlug turns feat/oauth-pkce into feat-oauth-pkce.
func BranchSlug(b string) string {
	r := strings.NewReplacer("/", "-", " ", "-", "\\", "-", ":", "-")
	return strings.Trim(r.Replace(b), "-.")
}

// WorktreePath renders the path template.
func (c Config) WorktreePath(repo, branch string) string {
	t := c.Worktrees.PathTemplate
	if t == "" {
		t = "{root}/{repo}/{branch-slug}"
	}
	t = strings.ReplaceAll(t, "{root}", strings.TrimRight(c.Worktrees.Root, "/"))
	t = strings.ReplaceAll(t, "{repo}", repo)
	t = strings.ReplaceAll(t, "{branch-slug}", BranchSlug(branch))
	t = strings.ReplaceAll(t, "{branch}", branch)
	return filepath.Clean(ExpandHome(t))
}

// PriceFor finds the price for a model id (longest matching key wins).
func (c Config) PriceFor(model string) (Price, bool) {
	m := strings.ToLower(model)
	best, bestLen, ok := Price{}, -1, false
	for k, p := range c.Pricing {
		if strings.Contains(m, strings.ToLower(k)) && len(k) > bestLen {
			best, bestLen, ok = p, len(k), true
		}
	}
	if ok {
		return best, true
	}
	for _, d := range defaultPrices {
		if strings.Contains(m, d.key) {
			return d.p, true
		}
	}
	return Price{}, false
}

// defaultPrices: Anthropic first-party API list prices (USD / MTok), most
// specific key first. Cache writes are billed at 1.25x input. Override any of
// these under [pricing] in config.toml.
var defaultPrices = []struct {
	key string
	p   Price
}{
	{"fable-5-2", Price{8, 40, 0.20, 10, 1_000_000}},
	{"mythos-5-2", Price{8, 40, 0.20, 10, 1_000_000}},
	{"fable", Price{10, 50, 1.0, 12.5, 1_000_000}},
	{"mythos", Price{10, 50, 1.0, 12.5, 1_000_000}},
	{"opus-5-5", Price{4, 20, 0.20, 5, 1_000_000}},
	{"opus", Price{5, 25, 0.50, 6.25, 1_000_000}},
	{"sonnet-5-5", Price{2, 10, 0.10, 2.5, 1_000_000}},
	{"sonnet-5", Price{2, 10, 0.20, 2.5, 1_000_000}},
	{"sonnet", Price{3, 15, 0.30, 3.75, 1_000_000}},
	{"haiku-5-5", Price{0.10, 0.50, 0.01, 0.125, 1_000_000}},
	{"haiku", Price{1, 5, 0.10, 1.25, 200_000}},
}
