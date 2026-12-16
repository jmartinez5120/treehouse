package ui

import (
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

// An agent can end its turn while a command or subagent it started in the
// background still runs: Claude Code picks the work back up when the job
// reports done. Until then the session's turn is over (idle) but it is not
// finished: the lane shows ◷ SCRIPT with what it waits on. The transcript
// says both ends (agent.claudeTail.jobLine): a tool result with the task id,
// then a <task-notification> with its status.

// Job is a background job a session started and is waiting on.
type Job struct {
	ID      string
	Tool    string // Bash | Agent
	Desc    string
	Output  string // the file its output goes to ("" = unknown)
	Started time.Time
	Last    string    // the last line of its output so far
	seen    time.Time // when its output file was last seen
}

const (
	// A job whose output file is gone (deleted, or the machine rebooted)
	// is dropped after this long.
	jobGrace = 30 * time.Second
	// A job with no output for this long, started longer than jobMaxAge
	// ago, is taken to have died without a notification.
	jobQuiet  = time.Hour
	jobMaxAge = 24 * time.Hour
)

// onJob folds a Job event into its session.
func (m *Model) onJob(s *Session, ev event.Event) {
	if ev.State == event.StateStart {
		for _, j := range s.Jobs {
			if j.ID == ev.Task {
				return
			}
		}
		s.Jobs = append(s.Jobs, &Job{ID: ev.Task, Tool: ev.Tool, Desc: firstNonEmpty(ev.Detail, "background job"), Output: ev.File, Started: ev.TS, seen: time.Now()})
		what := "script"
		if ev.Tool == "Agent" {
			what = "subagent"
		}
		ev.Detail = "◷ " + what + " started in the background · " + firstNonEmpty(ev.Detail, ev.Task)
		s.addLog(ev)
		return
	}
	var j *Job
	for i, x := range s.Jobs {
		if x.ID == ev.Task {
			j = x
			s.Jobs = append(s.Jobs[:i:i], s.Jobs[i+1:]...)
			break
		}
	}
	if j == nil {
		return
	}
	glyph := "✓ "
	if ev.State != "completed" {
		glyph = "✗ "
	}
	ev.Detail = glyph + firstNonEmpty(ev.Detail, j.Desc+" "+ev.State) + " · after " + dur(ev.TS.Sub(j.Started))
	s.addLog(ev)
	if time.Since(ev.TS) < time.Minute {
		w := m.wtByPath(s.Worktree)
		branch := ""
		if w != nil {
			branch = w.Branch + " "
		}
		m.pushTicker(tickerItem{TS: ev.TS, Text: branch + ev.Detail, Bad: ev.Failed})
	}
}

// oldestJob is the job the session has waited on longest.
func (s *Session) oldestJob() *Job {
	if len(s.Jobs) == 0 {
		return nil
	}
	return s.Jobs[0]
}

// pollJobs runs every second: it drops jobs that can no longer be running
// and reads the last output line of the rest.
func (m *Model) pollJobs() {
	now := time.Now()
	for _, s := range m.sessions {
		if len(s.Jobs) == 0 {
			continue
		}
		if !s.live() {
			s.Jobs = nil // an exited or errored agent's jobs died with it
			continue
		}
		kept := s.Jobs[:0]
		for _, j := range s.Jobs {
			if j.Output == "" {
				if now.Sub(j.Started) < jobMaxAge {
					kept = append(kept, j)
				}
				continue
			}
			st, err := os.Stat(j.Output)
			switch {
			case err != nil && now.Sub(j.seen) > jobGrace:
				continue
			case err == nil:
				j.seen = now
				if now.Sub(j.Started) > jobMaxAge && now.Sub(st.ModTime()) > jobQuiet {
					continue
				}
				j.Last = lastLine(j.Output, st.Size())
			}
			kept = append(kept, j)
		}
		s.Jobs = kept
	}
}

// lastLine is the last non-empty line of a file, read from its last 4 KB.
func lastLine(path string, size int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	off := size - 4096
	if off < 0 {
		off = 0
	}
	b := make([]byte, size-off)
	if _, err := f.ReadAt(b, off); err != nil && err != io.EOF {
		return ""
	}
	// A progress bar rewrites its line with \r: keep what it shows last.
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if k := strings.LastIndex(l, "\r"); k >= 0 {
			l = l[k+1:]
		}
		if l = strings.TrimSpace(ansi.Strip(l)); l != "" {
			return l
		}
	}
	return ""
}

// jobRows lists a session's background jobs: what each runs, for how long,
// and its last line of output.
func jobRows(sess *Session, inner int) []Row {
	var rows []Row
	for i, j := range sess.Jobs {
		if i == 3 {
			rows = append(rows, row(s("  … and "+plural(len(sess.Jobs)-3, "more job"), theme.Dim)))
			break
		}
		what := "script"
		if j.Tool == "Agent" {
			what = "subagent"
		}
		segs := []Seg{sb("◷ ", theme.Info), s(j.Desc, theme.FG), s(" · "+what+" · "+dur(time.Since(j.Started)), theme.Dim)}
		rows = append(rows, row(truncSegs(segs, inner)...))
		if j.Last != "" {
			rows = append(rows, row(truncSegs([]Seg{s("  └ ", theme.Line), s(j.Last, theme.Bash)}, inner)...))
		}
	}
	return rows
}
