package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/update"
)

func TestUpdateBannerAndPopup(t *testing.T) {
	m := fixture(t)
	m.version = "0.1.1"
	rel := update.Release{Tag: "v0.1.2", URL: "https://example.invalid/r", Published: time.Now().Add(-2 * time.Hour),
		Notes: "## Changelog\n* f277e07 Nest subagent worktrees under the worktree that spawned them\n"}

	// An older or equal release shows nothing.
	m.onUpdateMsg(updFoundMsg{rel: update.Release{Tag: "v0.1.1"}})
	if m.upd != nil {
		t.Fatal("same version shown as an update")
	}
	// A failed check is silent.
	m.onUpdateMsg(updFoundMsg{err: errors.New("offline")})
	if m.upd != nil {
		t.Fatal("a failed check shows an update")
	}

	m.onUpdateMsg(updFoundMsg{rel: rel})
	if m.upd == nil {
		t.Fatal("newer release not picked up")
	}
	for _, size := range [][2]int{{184, 45}, {130, 40}, {90, 30}} {
		m.w, m.h = size[0], size[1]
		out := checkFrame(t, m, "bridge with update")
		if size[0] >= 130 && !strings.Contains(strings.Split(out, "\n")[0], "↑ v0.1.2 ready · U") {
			t.Errorf("%dx%d: header has no update banner: %q", size[0], size[1], strings.Split(out, "\n")[0])
		}
	}
	m.w, m.h = 184, 45

	m.onKey(keyMsg("U"))
	if m.ov == nil || m.ov.kind != ovUpdate {
		t.Fatal("U does not open the update pop-up")
	}
	out := checkFrame(t, m, "update pop-up")
	for _, want := range []string{"UPDATE AVAILABLE", "Treehouse v0.1.2 is out · you have v0.1.1", "• Nest subagent worktrees",
		"$ " + m.upd.cmd, "c copy", "u update now", "o release notes", "esc later"} {
		if !strings.Contains(out, want) {
			t.Errorf("pop-up is missing %q", want)
		}
	}
	if strings.Contains(out, "f277e07") {
		t.Error("release notes show the commit hash")
	}
	if m.onKey(keyMsg("c")) == nil {
		t.Error("c does not copy the command")
	}

	// A failed install says so and offers a retry; nothing else changes.
	m.upd.installing = true
	m.onUpdateMsg(updDoneMsg{err: errors.New("cannot write to /usr/local/bin")})
	out = checkFrame(t, m, "update failed")
	for _, want := range []string{"✗ update failed: cannot write to /usr/local/bin", "u try again"} {
		if !strings.Contains(out, want) {
			t.Errorf("failed install is missing %q", want)
		}
	}

	// A good install: the banner and pop-up say restart.
	m.upd.installing = true
	m.onUpdateMsg(updDoneMsg{})
	out = checkFrame(t, m, "installed")
	if !strings.Contains(out, "✓ installed v0.1.2 · restart th") || !strings.Contains(out, "✓ v0.1.2 installed · restart th") {
		t.Error("installed state not shown in the pop-up and header")
	}
	if m.startInstall() != nil {
		t.Error("installs twice")
	}
	m.onKey(keyMsg("esc"))
	if m.ov != nil {
		t.Error("esc does not close the pop-up")
	}
}

func TestUpdateCheckRespectsSettingAndDevBuilds(t *testing.T) {
	m := fixture(t)
	m.version = "dev"
	if m.checkUpdate() != nil {
		t.Error("a dev build checks for updates")
	}
	m.version = "0.1.1"
	m.cfg.GitHub.CheckUpdates = false
	if m.checkUpdate() != nil {
		t.Error("checks with the setting off")
	}
	m.cfg.GitHub.CheckUpdates = true
	if m.checkUpdate() == nil {
		t.Error("does not check with the setting on")
	}
}
