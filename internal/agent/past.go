package agent

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Past is an agent session that ran in a worktree, read from the provider's
// own files: what's needed to show it and resume it where it left off.
type Past struct {
	Provider   string // claude-code | codex
	ID         string // the id the CLI resumes by
	Model      string
	Title      string // its first prompt
	Last       time.Time
	Transcript string
}

const peek = 256 << 10

var reModel = regexp.MustCompile(`"model"\s*:\s*"([^"]+)"`)

// PastSessions lists the Claude Code and Codex sessions that ran in cwd within
// maxAge, newest first, at most n.
func PastSessions(cwd string, maxAge time.Duration, n int) []Past {
	var out []Past
	// Claude Code: ~/.claude/projects/<cwd>/<session-id>.jsonl
	files, _ := filepath.Glob(filepath.Join(ClaudeProjectDir(cwd), "*.jsonl"))
	type fm struct {
		p string
		t time.Time
	}
	var fs []fm
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) < maxAge {
			fs = append(fs, fm{f, st.ModTime()})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].t.After(fs[j].t) })
	for i, f := range fs {
		if i >= n {
			break
		}
		head, tail := headTail(f.p)
		p := Past{Provider: "claude-code", ID: strings.TrimSuffix(filepath.Base(f.p), ".jsonl"), Last: f.t, Transcript: f.p}
		p.Model = lastModel(tail, head)
		p.Title = claudeTitle(head)
		out = append(out, p)
	}
	// Codex: rollouts whose session_meta cwd is this worktree.
	for _, r := range codexRollouts(maxAge) {
		id, rc, _, ok := peekCodexMeta(r)
		if !ok || filepath.Clean(rc) != filepath.Clean(cwd) || id == "" {
			continue
		}
		st, err := os.Stat(r)
		if err != nil {
			continue
		}
		head, tail := headTail(r)
		out = append(out, Past{Provider: "codex", ID: id, Last: st.ModTime(), Transcript: r,
			Model: lastModel(tail, head), Title: codexTitle(head)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// headTail reads the first and last 256 KB of a file (transcripts get big).
func headTail(p string) (head, tail []byte) {
	f, err := os.Open(p)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	head = make([]byte, peek)
	k, _ := io.ReadFull(f, head)
	head = head[:k]
	st, err := f.Stat()
	if err != nil || st.Size() <= peek {
		return head, head
	}
	tail = make([]byte, peek)
	k, _ = f.ReadAt(tail, st.Size()-peek)
	return head, tail[:k]
}

func lastModel(tail, head []byte) string {
	for _, b := range [][]byte{tail, head} {
		if all := reModel.FindAllSubmatch(b, -1); len(all) > 0 {
			for i := len(all) - 1; i >= 0; i-- {
				if m := string(all[i][1]); m != "<synthetic>" {
					return m
				}
			}
		}
	}
	return ""
}

// claudeTitle is the first prompt the user typed (not a command or tag).
func claudeTitle(head []byte) string {
	for _, line := range strings.Split(string(head), "\n") {
		if !strings.Contains(line, `"type":"user"`) {
			continue
		}
		var l struct {
			IsMeta  bool `json:"isMeta"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &l) != nil || l.IsMeta {
			continue
		}
		var text string
		if json.Unmarshal(l.Message.Content, &text) != nil {
			var parts []struct {
				Type, Text string
			}
			_ = json.Unmarshal(l.Message.Content, &parts)
			for _, p := range parts {
				if p.Type == "text" {
					text = p.Text
					break
				}
			}
		}
		if t := strings.TrimSpace(text); t != "" && !strings.HasPrefix(t, "<") {
			return oneLine(t)
		}
	}
	return ""
}

func codexTitle(head []byte) string {
	for _, line := range strings.Split(string(head), "\n") {
		if !strings.Contains(line, `"user_message"`) {
			continue
		}
		var l struct {
			Payload struct {
				Type, Message string
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(line), &l) == nil && l.Payload.Type == "user_message" {
			if t := strings.TrimSpace(l.Payload.Message); t != "" && !strings.HasPrefix(t, "<") {
				return oneLine(t)
			}
		}
	}
	return ""
}
