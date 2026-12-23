package git

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Created is a branch or worktree an agent's command created.
type Created struct {
	Branch   string `json:"branch,omitempty"`   // new branch ("" when only a worktree was added)
	Worktree string `json:"worktree,omitempty"` // path given to git worktree add ("" otherwise)
	Checkout bool   `json:"checkout,omitempty"` // the command also switched to the branch
}

// ParseCreates finds the branches and worktrees a shell command, run in dir,
// creates: git checkout -b / switch -c / branch <name> / worktree add [-b
// name] <path>.
//
// Agents rarely write the path out: it sits in a variable, after a cd, next
// to a quoted --reason. So this reads the command the way a shell would, as
// far as that can be done without running it. A name or path it cannot know
// ($(mktemp -d), a loop variable) is left out, never guessed: deleting a
// worktree also deletes the ones recorded here as made from it.
func ParseCreates(cmd, dir string) []Created {
	p := &shell{src: cmd, vars: map[string]word{}, dir: word{dir, true}}
	p.list(false)
	return p.out
}

// word is a shell word after expansion; !ok when part of it is unknown.
type word struct {
	s  string
	ok bool
}

type shell struct {
	src      string
	i        int
	vars     map[string]word
	dir      word
	heredocs []string // delimiters whose bodies start on the next line
	depth    int
	out      []Created
}

func (p *shell) at(j int) byte {
	if j < len(p.src) {
		return p.src[j]
	}
	return 0
}

// list reads commands to the end, or to the ")" that closes a subshell.
func (p *shell) list(sub bool) {
	var ws []word
	flush := func() {
		p.command(ws)
		ws = nil
	}
	for p.i < len(p.src) {
		switch c := p.src[p.i]; c {
		case ' ', '\t', '\r':
			p.i++
		case '\n':
			flush()
			p.i++
			p.skipHeredocs()
		case ';', '|':
			flush()
			p.i++
		case '&':
			if p.at(p.i+1) != '>' { // &> is a redirection
				flush()
			}
			p.i++
		case '#':
			for p.i < len(p.src) && p.src[p.i] != '\n' {
				p.i++
			}
		case '(':
			flush()
			p.i++
			p.subshell()
		case ')':
			flush()
			p.i++
			if sub {
				return
			}
		case '<', '>':
			p.redirect()
		case '\\':
			if p.at(p.i+1) == '\n' { // the command goes on on the next line
				p.i += 2
				continue
			}
			ws = append(ws, p.word())
		default:
			start := p.i
			w := p.word()
			if n := p.at(p.i); (n == '<' || n == '>') && strings.Trim(p.src[start:p.i], "0123456789") == "" {
				continue // the 2 of 2>&1
			}
			ws = append(ws, w)
		}
	}
	flush()
}

// subshell reads up to its ")"; a cd or a variable in it ends with it.
func (p *shell) subshell() {
	vars, dir := p.vars, p.dir
	p.vars = make(map[string]word, len(vars))
	for k, v := range vars {
		p.vars[k] = v
	}
	p.depth++
	if p.depth > 50 {
		p.i = len(p.src) // no person or agent writes this
	} else {
		p.list(true)
	}
	p.depth--
	p.vars, p.dir = vars, dir
}

func (p *shell) redirect() {
	start := p.i
	for p.i < len(p.src) && strings.IndexByte("<>&|", p.src[p.i]) >= 0 {
		p.i++
	}
	op := p.src[start:p.i]
	if op == "<<" && p.at(p.i) == '-' {
		p.i++
	}
	if p.at(p.i) == '(' { // <(process substitution)
		p.i++
		p.subshell()
		return
	}
	for p.at(p.i) == ' ' || p.at(p.i) == '\t' {
		p.i++
	}
	w := p.word()
	if op == "<<" {
		p.heredocs = append(p.heredocs, w.s)
	}
}

func (p *shell) skipHeredocs() {
	for _, end := range p.heredocs {
		for p.i < len(p.src) {
			l, _, _ := strings.Cut(p.src[p.i:], "\n")
			p.i = min(p.i+len(l)+1, len(p.src))
			if strings.TrimSpace(l) == end {
				break
			}
		}
	}
	p.heredocs = nil
}

// word reads one word, taking off quotes and filling in variables.
func (p *shell) word() word {
	var b strings.Builder
	start, ok := p.i, true
	add := func(w word) {
		b.WriteString(w.s)
		ok = ok && w.ok
	}
	for p.i < len(p.src) && strings.IndexByte(" \t\r\n;|&<>()", p.src[p.i]) < 0 {
		switch c := p.src[p.i]; c {
		case '\\':
			if n := p.at(p.i + 1); n != 0 && n != '\n' {
				b.WriteByte(n)
			}
			p.i = min(p.i+2, len(p.src))
		case '\'':
			s, _, closed := strings.Cut(p.src[p.i+1:], "'")
			add(word{s, closed})
			p.i = min(p.i+len(s)+2, len(p.src))
		case '"':
			add(p.quoted())
		case '$', '`':
			add(p.expand())
		case '~':
			n := p.at(p.i + 1)
			p.i++
			if (p.i-1 == start || p.src[p.i-2] == '=') && (n == '/' || strings.IndexByte("\x00 \t\n;|&)", n) >= 0) {
				add(home())
			} else {
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return word{b.String(), ok}
}

// quoted reads "…".
func (p *shell) quoted() word {
	var b strings.Builder
	ok := true
	for p.i++; p.i < len(p.src); {
		switch c := p.src[p.i]; c {
		case '"':
			p.i++
			return word{b.String(), ok}
		case '\\':
			switch n := p.at(p.i + 1); n {
			case '"', '\\', '$', '`':
				b.WriteByte(n)
			case '\n', 0:
			default:
				b.WriteByte(c)
				b.WriteByte(n)
			}
			p.i = min(p.i+2, len(p.src))
		case '$', '`':
			w := p.expand()
			b.WriteString(w.s)
			ok = ok && w.ok
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return word{b.String(), false} // never closed
}

var reVar = regexp.MustCompile(`^(?:\$([A-Za-z_]\w*)|\$\{([A-Za-z_]\w*)\})`)

// expand reads $name, ${name}, $(command) or `command`. A command it runs
// into is read for what it creates; what it prints is unknown, but for pwd.
func (p *shell) expand() word {
	rest := p.src[p.i:]
	if m := reVar.FindStringSubmatch(rest); m != nil {
		p.i += len(m[0])
		return p.lookup(m[1] + m[2])
	}
	switch {
	case strings.HasPrefix(rest, "$("):
		start := p.i + 2
		p.i = start
		p.subshell()
		if strings.TrimSpace(strings.TrimSuffix(p.src[start:p.i], ")")) == "pwd" {
			return p.dir
		}
	case strings.HasPrefix(rest, "${"):
		s, _, _ := strings.Cut(rest, "}")
		p.i = min(p.i+len(s)+1, len(p.src))
	case rest[0] == '`':
		s, _, _ := strings.Cut(rest[1:], "`")
		p.i = min(p.i+len(s)+2, len(p.src))
	default: // $1, $?, $$, a lone $
		p.i++
	}
	return word{}
}

func (p *shell) lookup(name string) word {
	if w, ok := p.vars[name]; ok {
		return w
	}
	switch name {
	case "HOME":
		return home()
	case "PWD":
		return p.dir
	}
	return word{}
}

func home() word {
	h, err := os.UserHomeDir()
	return word{h, err == nil}
}

// in is a path seen from dir.
func in(dir, w word) word {
	if filepath.IsAbs(w.s) {
		return word{filepath.Clean(w.s), w.ok}
	}
	if dir.s == "" {
		return word{w.s, dir.ok && w.ok}
	}
	return word{filepath.Join(dir.s, w.s), dir.ok && w.ok}
}

var reAssign = regexp.MustCompile(`(?s)^([A-Za-z_]\w*)(\+?)=(.*)$`)

func (p *shell) assign(w word) bool {
	m := reAssign.FindStringSubmatch(w.s)
	if m == nil {
		return false
	}
	p.vars[m[1]] = word{m[3], w.ok && m[2] == ""}
	return true
}

// command acts on one simple command.
func (p *shell) command(ws []word) {
	var env []word
lead:
	for len(ws) > 0 {
		switch ws[0].s {
		case "if", "then", "elif", "else", "while", "until", "do", "!", "{", "time", "command", "exec", "env", "sudo", "nohup":
		default:
			if !reAssign.MatchString(ws[0].s) {
				break lead
			}
			env = append(env, ws[0])
		}
		ws = ws[1:]
	}
	if len(ws) == 0 {
		for _, w := range env { // X=1 on its own; X=1 cmd sets it for cmd only
			p.assign(w)
		}
		return
	}
	args := ws[1:]
	switch name := path.Base(ws[0].s); name {
	case "export", "local", "declare", "typeset", "readonly":
		for _, w := range args {
			p.assign(w)
		}
	case "for", "read", "select":
		for _, w := range args {
			p.vars[w.s] = word{}
			if name != "read" {
				break
			}
		}
	case "cd", "pushd":
		for len(args) > 0 && len(args[0].s) > 1 && args[0].s[0] == '-' {
			args = args[1:]
		}
		switch {
		case len(args) == 0:
			p.dir = home()
		case args[0].s == "-":
			p.dir = word{}
		default:
			p.dir = in(p.dir, args[0])
		}
	case "popd":
		p.dir = word{}
	case "bash", "sh", "zsh":
		for i, w := range args {
			if strings.HasPrefix(w.s, "-") && !strings.HasPrefix(w.s, "--") && strings.HasSuffix(w.s, "c") && i+1 < len(args) {
				if p.depth < 5 && args[i+1].ok {
					q := &shell{src: args[i+1].s, vars: map[string]word{}, dir: p.dir, depth: p.depth + 1}
					q.list(false)
					p.out = append(p.out, q.out...)
				}
				break
			}
		}
	case "git":
		p.git(args)
	}
}

func (p *shell) git(args []word) {
	dir := p.dir
	for len(args) > 0 && strings.HasPrefix(args[0].s, "-") {
		n := 1
		switch args[0].s {
		case "-C":
			if len(args) > 1 {
				dir = in(dir, args[1])
			}
			n = 2
		case "-c", "--git-dir", "--work-tree", "--namespace":
			n = 2
		}
		args = args[min(n, len(args)):]
	}
	if len(args) == 0 {
		return
	}
	sub, args := args[0].s, args[1:]
	switch {
	case sub == "checkout" || sub == "switch":
		for i := 0; i+1 < len(args); i++ {
			switch args[i].s {
			case "-b", "-B", "-c", "-C", "--create", "--force-create":
				if b := args[i+1]; b.ok && b.s != "" {
					p.out = append(p.out, Created{Branch: b.s, Checkout: true})
				}
				return
			}
		}
	case sub == "branch":
		if len(args) > 0 && args[0].ok && args[0].s != "" && args[0].s[0] != '-' {
			p.out = append(p.out, Created{Branch: args[0].s})
		}
	case sub == "worktree" && len(args) > 0 && args[0].s == "add":
		var c Created
		args = args[1:]
		for i := 0; i < len(args); i++ {
			switch a := args[i]; {
			case a.s == "-b" || a.s == "-B":
				if i++; i < len(args) && args[i].ok {
					c.Branch = args[i].s
				}
				continue
			case a.s == "--reason":
				i++
				continue
			case strings.HasPrefix(a.s, "-"):
				continue
			}
			// The first word that is no option is the path.
			if w := in(dir, args[i]); w.ok && args[i].s != "" {
				c.Worktree = w.s
			}
			for i++; i+1 < len(args); i++ { // options may follow it
				if args[i].s == "-b" || args[i].s == "-B" {
					if args[i+1].ok {
						c.Branch = args[i+1].s
					}
				}
			}
		}
		if c != (Created{}) {
			p.out = append(p.out, c)
		}
	}
}
