package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromOnetAndDeckhand(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("TMUX_TMPDIR", t.TempDir()) // an empty tmux server: never the real one
	for _, k := range []string{"TH_HOME", "ONET_HOME", "TH_CONFIG", "ONET_CONFIG"} {
		t.Setenv(k, "")
	}
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(h, ".onet", "state.json"), `{"made":{}}`)
	write(filepath.Join(h, ".deckhand", "state.json"), `{}`) // older: left alone
	write(filepath.Join(h, ".config", "onet", "config.toml"), "theme = \"ice\"\n")
	write(filepath.Join(h, ".claude", "settings.json"),
		`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/Users/x/.local/bin/onet hook"}]}]}}`)

	notes := migrate("")

	if _, err := os.Stat(filepath.Join(h, ".th", "state.json")); err != nil {
		t.Errorf("~/.onet was not moved to ~/.th: %v", notes)
	}
	if b, _ := os.ReadFile(filepath.Join(h, ".config", "th", "config.toml")); !strings.Contains(string(b), "ice") {
		t.Errorf("~/.config/onet was not moved to ~/.config/th: %v", notes)
	}
	if _, err := os.Stat(filepath.Join(h, ".deckhand")); err != nil {
		t.Error("the older ~/.deckhand should be left in place once ~/.onet moved")
	}
	b, _ := os.ReadFile(filepath.Join(h, ".claude", "settings.json"))
	if strings.Contains(string(b), "onet hook") || !strings.Contains(string(b), " hook") {
		t.Errorf("global hooks not replaced: %s", b)
	}
	// A second run changes nothing.
	if again := migrate(""); len(again) != 0 {
		t.Errorf("second run did something: %v", again)
	}
}

func TestUpdateArgsNeverUpdateOnHelpOrTypos(t *testing.T) {
	if msg, ok := updateArgs(nil); !ok || msg != "" {
		t.Fatalf("no args should update: %q %v", msg, ok)
	}
	for _, a := range []string{"-h", "--help", "help"} {
		if msg, ok := updateArgs([]string{a}); !ok || msg == "" {
			t.Errorf("%s should print usage: %q %v", a, msg, ok)
		}
	}
	if _, ok := updateArgs([]string{"--frobnicate"}); ok {
		t.Error("an unknown argument should fail")
	}
}
