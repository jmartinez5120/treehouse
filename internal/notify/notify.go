// Package notify shows desktop notifications and opens URLs.
package notify

import (
	"github.com/jmartinez5120/treehouse/internal/env"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// Muted says whether Send stays silent: always inside a test binary (test
// fixtures replay "needs your permission" events, which must never reach the
// desktop), and when TH_NOTIFY=off.
func Muted() bool {
	return testing.Testing() || strings.EqualFold(env.Get("NOTIFY"), "off")
}

// Send shows a desktop notification (best effort, never blocks the UI).
func Send(title, body string) {
	if Muted() {
		return
	}
	go func() {
		switch runtime.GOOS {
		case "darwin":
			script := `display notification ` + asString(body) + ` with title ` + asString(title)
			_ = exec.Command("osascript", "-e", script).Run()
		default:
			if _, err := exec.LookPath("notify-send"); err == nil {
				_ = exec.Command("notify-send", title, body).Run()
			}
		}
	}()
}

func asString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Open opens a URL or file with the system handler.
func Open(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("cmd", "/c", "start", "", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}
