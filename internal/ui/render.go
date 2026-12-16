package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmartinez5120/treehouse/internal/theme"
)

// Seg is a run of text in one theme token. Views build rows of segments; the
// renderer measures and truncates plain text and only then adds color, so a
// row always fills its width with the right background.
type Seg struct {
	T  string
	FG theme.Tok
	BG theme.Tok // theme.None = row background
	B  bool      // bold
	I  bool      // italic
	K  bool      // blink: critical log lines only
	// Raw text is already styled (e.g. a text input's View); it is measured
	// ANSI-aware and written as is.
	Raw bool
	// Hex overrides FG/BG with a color taken from another theme's tokens
	// (theme cards and the spectrum legend in Settings).
	Hex, HexBG string
	// Z makes the segment clickable: the zone id handled in mouse.go.
	Z string
}

// Row is one line of segments with a background (theme.None = surface).
type Row struct {
	S  []Seg
	BG theme.Tok
	// Right is right-aligned on the same line (e.g. a state badge).
	Right []Seg
	// Z makes the whole row clickable (segment zones inside it win).
	Z string
}

// z returns the segment made clickable as zone id.
func (x Seg) z(id string) Seg { x.Z = id; return x }

func s(t string, fg theme.Tok) Seg         { return Seg{T: oneLine(t), FG: fg, BG: theme.None} }
func sb(t string, fg theme.Tok) Seg        { return Seg{T: oneLine(t), FG: fg, BG: theme.None, B: true} }
func si(t string, fg theme.Tok) Seg        { return Seg{T: oneLine(t), FG: fg, BG: theme.None, I: true} }
func fill(t string, fg, bg theme.Tok) Seg  { return Seg{T: oneLine(t), FG: fg, BG: bg} }
func fillb(t string, fg, bg theme.Tok) Seg { return Seg{T: oneLine(t), FG: fg, BG: bg, B: true} }

// oneLine keeps a segment on one terminal row. A line break inside one makes
// the frame taller than the window, and the terminal scrolls the header away.
// Breaks show as ⏎, tabs as spaces, other control characters are dropped.
func oneLine(t string) string {
	if !strings.ContainsFunc(t, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return t
	}
	t = strings.ReplaceAll(t, "\r\n", "\n")
	var b strings.Builder
	for _, r := range t {
		switch {
		case r == '\n' || r == '\r':
			b.WriteString(" ⏎ ")
		case r == '\t':
			b.WriteString("    ")
		case r == 0x1b:
			// a stray escape would start a sequence and garble the row
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
func row(segs ...Seg) Row                 { return Row{S: segs, BG: theme.None} }
func rowBG(bg theme.Tok, segs ...Seg) Row { return Row{S: segs, BG: bg} }
func blank() Row                          { return Row{BG: theme.None} }
func raw(t string) Seg                    { return Seg{T: t, BG: theme.None, Raw: true} }
func (r Row) right(segs ...Seg) Row       { r.Right = segs; return r }

// R renders rows with the current theme.
type R struct {
	th    theme.Theme
	cache map[string]lipgloss.Style
	zones zoneReg
}

func newR(th theme.Theme) *R { return &R{th: th, cache: map[string]lipgloss.Style{}} }

func (r *R) segStyle(x Seg, bg theme.Tok) lipgloss.Style {
	st := r.style(x.FG, bg, x.B, x.I)
	if x.K {
		st = st.Blink(true)
	}
	if x.Hex != "" {
		st = st.Foreground(lipgloss.Color(x.Hex))
	}
	if x.HexBG != "" {
		st = st.Background(lipgloss.Color(x.HexBG))
	}
	return st
}

func (r *R) style(fg, bg theme.Tok, b, i bool) lipgloss.Style {
	key := fmt.Sprintf("%d/%d/%v/%v", fg, bg, b, i)
	if st, ok := r.cache[key]; ok {
		return st
	}
	st := lipgloss.NewStyle().Foreground(lipgloss.Color(r.th.Hex(fg))).Background(lipgloss.Color(r.th.Hex(bg))).Bold(b).Italic(i)
	r.cache[key] = st
	return st
}

func width(t string) int { return ansi.StringWidth(t) }

func segsWidth(ss []Seg) int {
	n := 0
	for _, x := range ss {
		n += width(x.T)
	}
	return n
}

// truncSegs cuts segments to w cells, ending with … when cut.
func truncSegs(ss []Seg, w int) []Seg {
	if segsWidth(ss) <= w {
		return ss
	}
	var out []Seg
	left := w - 1
	for _, x := range ss {
		if left <= 0 {
			break
		}
		xw := width(x.T)
		if xw <= left {
			out = append(out, x)
			left -= xw
			continue
		}
		x.T = ansi.Truncate(x.T, left, "")
		out = append(out, x)
		left -= width(x.T)
		break
	}
	ell := Seg{T: "…", FG: theme.Dim, BG: theme.None}
	if len(out) > 0 {
		ell.FG, ell.BG = out[len(out)-1].FG, out[len(out)-1].BG
	}
	out = append(out, ell)
	if pad := w - segsWidth(out); pad > 0 {
		out = append(out, Seg{T: strings.Repeat(" ", pad), FG: theme.FG, BG: theme.None})
	}
	return out
}

// line renders a row to exactly w cells on background bg.
func (r *R) line(rw Row, w int, bg theme.Tok) string {
	if w <= 0 {
		return ""
	}
	if rw.BG != theme.None {
		bg = rw.BG
	}
	segs := flatSegs(rw.S)
	rw.Right = flatSegs(rw.Right)
	if len(rw.Right) > 0 {
		rwid := segsWidth(rw.Right)
		if rwid+1 < w {
			segs = truncSegs(segs, w-rwid-1)
			gap := w - rwid - segsWidth(segs)
			segs = append(append(append([]Seg{}, segs...), Seg{T: strings.Repeat(" ", gap), FG: theme.FG, BG: theme.None}), rw.Right...)
		}
	}
	segs = truncSegs(segs, w)
	var b strings.Builder
	used := 0
	for _, x := range segs {
		if x.T == "" {
			continue
		}
		sbg := x.BG
		if sbg == theme.None {
			sbg = bg
		}
		var body string
		if x.Raw {
			body = x.T
		} else {
			body = r.segStyle(x, sbg).Render(x.T)
		}
		b.WriteString(r.zones.wrap(x.Z, body))
		used += width(x.T)
	}
	if used < w {
		b.WriteString(r.style(theme.FG, bg, false, false).Render(strings.Repeat(" ", w-used)))
	}
	return r.zones.wrap(rw.Z, b.String())
}

// flatSegs applies oneLine to segments built without the constructors.
func flatSegs(ss []Seg) []Seg {
	var out []Seg
	for i, x := range ss {
		if x.Raw {
			continue
		}
		if t := oneLine(x.T); t != x.T {
			if out == nil {
				out = append([]Seg(nil), ss...)
			}
			out[i].T = t
		}
	}
	if out == nil {
		return ss
	}
	return out
}

// zoneLines makes every line of a block (a pane) one clickable zone.
func (r *R) zoneLines(id string, lines []string) []string {
	if id == "" {
		return lines
	}
	for i := range lines {
		lines[i] = r.zones.wrap(id, lines[i])
	}
	return lines
}

// pane draws a box with the title set into the top border:
//
//	┌─ TITLE ─────┐
//	│ content     │
//	└─────────────┘
func (r *R) pane(w, h int, border theme.Tok, title []Seg, rows []Row, bg theme.Tok) []string {
	if w < 4 || h < 2 {
		return nil
	}
	out := make([]string, 0, h)
	top := []Seg{fill("┌─ ", border, bg)}
	for _, t := range title {
		if t.BG == theme.None {
			t.BG = bg
		}
		top = append(top, t)
	}
	top = append(top, fill(" ", border, bg))
	top = truncSegs(top, w-2)
	if rest := w - 1 - segsWidth(top); rest > 0 {
		top = append(top, fill(strings.Repeat("─", rest), border, bg))
	}
	top = append(top, fill("┐", border, bg))
	out = append(out, r.line(Row{S: top, BG: bg}, w, bg))
	inner := w - 4
	for i := 0; i < h-2; i++ {
		rw := blank()
		if i < len(rows) {
			rw = rows[i]
		}
		rbg := bg
		if rw.BG != theme.None {
			rbg = rw.BG
		}
		out = append(out,
			r.line(row(fill("│", border, bg), fill(" ", theme.FG, rbg)), 2, bg)+
				r.line(rw, inner, bg)+
				r.line(row(fill(" ", theme.FG, rbg), fill("│", border, bg)), 2, bg))
	}
	out = append(out, r.line(row(fill("└"+strings.Repeat("─", w-2)+"┘", border, bg)), w, bg))
	return out
}

// subBox draws a box inside a pane, returned as rows of width w.
func subBox(w int, border theme.Tok, title []Seg, rows []Row, bg theme.Tok, dashed bool) []Row {
	h, v := "─", "│"
	if dashed {
		h, v = "╌", "╎"
	}
	var out []Row
	top := []Seg{fill("┌", border, bg)}
	if len(title) > 0 {
		top = append(top, fill(h+" ", border, bg))
		top = append(top, title...)
		top = append(top, fill(" ", border, bg))
	}
	if rest := w - 1 - segsWidth(top); rest > 0 {
		top = append(top, fill(strings.Repeat(h, rest), border, bg))
	}
	top = truncSegs(top, w-1)
	top = append(top, fill("┐", border, bg))
	out = append(out, Row{S: top, BG: bg})
	for _, rw := range rows {
		segs := truncSegs(rw.S, w-4)
		if len(rw.Right) > 0 {
			rwid := segsWidth(rw.Right)
			segs = truncSegs(segs, w-4-rwid-1)
			segs = append(segs, fill(strings.Repeat(" ", w-4-rwid-segsWidth(segs)), theme.FG, theme.None))
			segs = append(segs, rw.Right...)
		}
		pad := w - 4 - segsWidth(segs)
		line := []Seg{fill(v+" ", border, bg)}
		line = append(line, segs...)
		if pad > 0 {
			line = append(line, s(strings.Repeat(" ", pad), theme.FG))
		}
		line = append(line, fill(" "+v, border, bg))
		rbg := bg
		if rw.BG != theme.None {
			rbg = rw.BG
		}
		out = append(out, Row{S: line, BG: rbg, Z: rw.Z})
	}
	out = append(out, Row{S: []Seg{fill("└"+strings.Repeat(h, w-2)+"┘", border, bg)}, BG: bg})
	return out
}

// hjoin places columns of equal height side by side.
func hjoin(cols ...[]string) []string {
	h := 0
	for _, c := range cols {
		if len(c) > h {
			h = len(c)
		}
	}
	out := make([]string, h)
	for i := 0; i < h; i++ {
		var b strings.Builder
		for _, c := range cols {
			if i < len(c) {
				b.WriteString(c[i])
			}
		}
		out[i] = b.String()
	}
	return out
}

func rule(w int, tok theme.Tok) Row {
	return row(s(strings.Repeat("╌", w), tok))
}

// --- formatting helpers ---------------------------------------------------

var sparkChars = []rune("▁▂▃▄▅▆▇█")

// spark renders counts as a sparkline; zero buckets are drawn in line color.
func spark(counts []int, on theme.Tok) []Seg {
	mx := 0
	for _, c := range counts {
		if c > mx {
			mx = c
		}
	}
	var out []Seg
	for _, c := range counts {
		if c == 0 || mx == 0 {
			out = appendSeg(out, "▁", theme.Line)
			continue
		}
		lvl := int(math.Ceil(float64(c) / float64(mx) * 7))
		if lvl > 7 {
			lvl = 7
		}
		out = appendSeg(out, string(sparkChars[lvl]), on)
	}
	return out
}

func appendSeg(out []Seg, t string, fg theme.Tok) []Seg {
	if n := len(out); n > 0 && out[n-1].FG == fg && out[n-1].BG == theme.None && !out[n-1].B {
		out[n-1].T += t
		return out
	}
	return append(out, s(t, fg))
}

// ctxBar renders ▓▓▓▓▓▓░░░░ 61%.
func ctxBar(pct int) []Seg {
	if pct < 0 {
		return []Seg{s("—", theme.Dim)}
	}
	if pct > 100 {
		pct = 100
	}
	n := (pct + 5) / 10
	if pct >= 90 {
		return []Seg{s(strings.Repeat("▓", n)+strings.Repeat("░", 10-n)+fmt.Sprintf(" %d%%", pct), theme.Err)}
	}
	return []Seg{s(strings.Repeat("▓", n), theme.FG), s(strings.Repeat("░", 10-n), theme.Line), s(fmt.Sprintf(" %d%%", pct), theme.FG)}
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return dur(time.Since(t))
}

// dur: 14s, 6m, 3h, 2d.
func dur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// clock: 12m04s, 1h02m.
func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d >= time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// mss: 2:02.
func mss(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func waitFor(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprintf("%d", n)
}

func money(f float64) string {
	if f < 0 {
		return "—"
	}
	return fmt.Sprintf("$%.2f", f)
}

func thousands(n int) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return s
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	switch {
	case strings.HasSuffix(w, "ch"), strings.HasSuffix(w, "sh"), strings.HasSuffix(w, "s"), strings.HasSuffix(w, "x"):
		return fmt.Sprintf("%d %ses", n, w)
	case strings.HasSuffix(w, "y") && !strings.ContainsAny(w[len(w)-2:len(w)-1], "aeiou"):
		return fmt.Sprintf("%d %sies", n, strings.TrimSuffix(w, "y"))
	case strings.HasSuffix(w, " is"):
		return fmt.Sprintf("%d %sare", n, strings.TrimSuffix(w, "is"))
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// wrap splits text into lines of at most w cells.
func wrap(t string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(t, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		for width(para) > w {
			cut := ansi.Truncate(para, w, "")
			if i := strings.LastIndexByte(cut, ' '); i > w/2 {
				cut = cut[:i]
			}
			out = append(out, cut)
			para = strings.TrimLeft(para[len(cut):], " ")
		}
		out = append(out, para)
	}
	return out
}
