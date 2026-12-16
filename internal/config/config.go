// Package config loads and saves ~/.config/th/config.toml, with per-repo
// overrides from <repo>/.th.toml.
package config

import (
	"bytes"
	"github.com/jmartinez5120/treehouse/internal/env"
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

type Agents struct {
	DefaultProvider string `toml:"default_provider"` // claude-code | codex | shell
	ClaudeCommand   string `toml:"claude_command"`
	CodexCommand    string `toml:"codex_command"`
	OpenIn          string `toml:"open_in"` // tmux-window | tmux-split | built-in
	// Terminal is where "open in a new terminal" opens a window: auto (the
	// one Treehouse runs in), terminal, iterm, ghostty, wezterm, kitty,
	// alacritty, tmux, or a command template with {dir} and {cmd}.
	Terminal string `toml:"terminal"`
	MaxLive  int    `toml:"max_live"`
	// ColorTerminals gives each worktree's terminal windows and tmux panes
	// its own theme (picked per worktree), matching its lane's swatch.
	ColorTerminals bool `toml:"color_terminals"`
}

type GitHub struct {
	Poll                  string `toml:"poll"`
	NotifyChecksFail      bool   `toml:"notify_checks_fail"`
	NotifyReviewRequested bool   `toml:"notify_review_requested"`
	NotifyConflict        bool   `toml:"notify_conflict"`
	NotifyPush            bool   `toml:"notify_push"`
	NewPR                 string `toml:"new_pr"`     // draft | ready
	OnCIFail              string `toml:"on_ci_fail"` // notify | offer | send
	// CheckUpdates asks GitHub for a newer Treehouse release at start and
	// every 6 hours, and shows it in the header.
	CheckUpdates bool `toml:"check_updates"`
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
	Theme string `toml:"theme"`
	// Repos are the onboarded repositories (their main checkouts), shown
	// together on the Bridge. Stored with ~ for the home directory.
	Repos []string `toml:"repos"`
	// ReposDir is the folder the repository browser (b) opens in.
	ReposDir  string           `toml:"repos_dir"`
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
			Terminal:        "auto",
			ColorTerminals:  true,
			MaxLive:         4,
		},
		GitHub: GitHub{
			Poll:                  "15s",
			NotifyChecksFail:      true,
			NotifyReviewRequested: true,
			NotifyConflict:        true,
			NewPR:                 "draft",
			OnCIFail:              "offer",
			CheckUpdates:          true,
		},
		Pricing: map[string]Price{},
	}
}

// Path is the global config file.
func Path() string {
	if p := env.Get("CONFIG"); p != "" {
		return p
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "th", "config.toml")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "th", "config.toml")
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
		// .th.toml, or the names Treehouse had before (One Tree, deckhand).
		p := ""
		for _, n := range []string{".th.toml", ".onet.toml", ".deckhand.toml"} {
			if _, err := os.Stat(filepath.Join(repoRoot, n)); err == nil {
				p = filepath.Join(repoRoot, n)
				break
			}
		}
		if p != "" {
			if _, err := toml.DecodeFile(p, &c); err != nil {
				return c, err
			}
		}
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
	buf.WriteString("# Treehouse settings · per-repo overrides go in <repo>/.th.toml\n")
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return err
	}
	tmp := Path() + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, Path())
}

// HasRepo reports whether root is onboarded.
func (c Config) HasRepo(root string) bool {
	root = filepath.Clean(ExpandHome(root))
	for _, r := range c.Repos {
		if filepath.Clean(ExpandHome(r)) == root {
			return true
		}
	}
	return false
}

// AddRepo onboards root (no-op when already there). It reports whether the
// list changed.
func (c *Config) AddRepo(root string) bool {
	if c.HasRepo(root) {
		return false
	}
	c.Repos = append(c.Repos, Tilde(filepath.Clean(ExpandHome(root))))
	return true
}

// RemoveRepo drops root from the onboarded list.
func (c *Config) RemoveRepo(root string) bool {
	root = filepath.Clean(ExpandHome(root))
	var kept []string
	for _, r := range c.Repos {
		if filepath.Clean(ExpandHome(r)) != root {
			kept = append(kept, r)
		}
	}
	changed := len(kept) != len(c.Repos)
	c.Repos = kept
	return changed
}

// RepoRoots returns the onboarded repositories as absolute paths.
func (c Config) RepoRoots() []string {
	var out []string
	for _, r := range c.Repos {
		out = append(out, filepath.Clean(ExpandHome(r)))
	}
	return out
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
