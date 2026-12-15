// Package server is the TUI side of the event socket.
package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jmartinez5120/treehouse/internal/event"
)

// Pending is an awaiting event: call Reply exactly once. Gone closes when the
// sender hung up (e.g. the agent was interrupted).
type Pending struct {
	once sync.Once
	conn net.Conn
	Gone chan struct{}
	ID   string
}

// Reply sends the decision and closes the connection.
func (p *Pending) Reply(d event.Decision) {
	p.once.Do(func() {
		b, _ := json.Marshal(d)
		_ = p.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_, _ = p.conn.Write(append(b, '\n'))
		_ = p.conn.Close()
	})
}

// Handler receives every event; p is non-nil when the sender awaits a decision.
type Handler func(ev event.Event, p *Pending)

// Server listens on the Unix socket.
type Server struct {
	ln   net.Listener
	path string
}

// ErrRunning means another Treehouse already owns the socket.
var ErrRunning = errors.New("another Treehouse is already running")

// Listen opens the socket, clearing a stale one.
func Listen(path string) (*Server, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
			c.Close()
			return nil, ErrRunning
		}
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	return &Server{ln: ln, path: path}, nil
}

var seq int64
var seqMu sync.Mutex

func nextID() string {
	seqMu.Lock()
	defer seqMu.Unlock()
	seq++
	return time.Now().Format("150405") + "-" + itoa(seq)
}

func itoa(n int64) string {
	b := []byte{}
	if n == 0 {
		return "0"
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Serve accepts connections until Close.
func (s *Server) Serve(h Handler) {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(c, h)
	}
}

func (s *Server) handle(c net.Conn, h Handler) {
	r := bufio.NewReader(c)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var ev event.Event
			if json.Unmarshal(line, &ev) == nil {
				if ev.TS.IsZero() {
					ev.TS = time.Now().UTC()
				}
				if ev.Await {
					p := &Pending{conn: c, Gone: make(chan struct{}), ID: nextID()}
					go func() {
						// The sender writes nothing more; a read returning means it hung up.
						buf := make([]byte, 1)
						_, _ = r.Read(buf)
						close(p.Gone)
					}()
					h(ev, p)
					return
				}
				h(ev, nil)
			}
		}
		if err != nil {
			c.Close()
			return
		}
	}
}

// Close stops listening and removes the socket file.
func (s *Server) Close() {
	_ = s.ln.Close()
	_ = os.Remove(s.path)
}
