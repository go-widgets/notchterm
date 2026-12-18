package notchterm

import "github.com/go-widgets/vt"

// RGB is an 8-bit colour.
type RGB struct{ R, G, B uint8 }

// Span is a stretch of text in one style, ready for a native text view.
type Span struct {
	Text      string
	FG, BG    RGB
	Bold      bool
	Underline bool
	Italic    bool
}

// Theme holds the default colours; Palette16 is the base of the 256 table.
type Theme struct {
	FG, BG RGB
}

// DefaultTheme is light text on a near-black ground.
var DefaultTheme = Theme{FG: RGB{0xe6, 0xe6, 0xe6}, BG: RGB{0x12, 0x12, 0x14}}

var palette16 = [16]RGB{
	{0x00, 0x00, 0x00}, {0xcd, 0x31, 0x31}, {0x0d, 0xbc, 0x79}, {0xe5, 0xe5, 0x10},
	{0x24, 0x72, 0xc8}, {0xbc, 0x3f, 0xbc}, {0x11, 0xa8, 0xcd}, {0xe5, 0xe5, 0xe5},
	{0x66, 0x66, 0x66}, {0xf1, 0x4c, 0x4c}, {0x23, 0xd1, 0x8b}, {0xf5, 0xf5, 0x43},
	{0x3b, 0x8e, 0xea}, {0xd6, 0x70, 0xd6}, {0x29, 0xb8, 0xdb}, {0xff, 0xff, 0xff},
}

// Indexed resolves an xterm 256-colour index: 16 base colours, the 6x6x6 cube
// (levels 0, 95, 135, 175, 215, 255) and 24 greys (8 + 10 i).
func Indexed(n int) RGB {
	switch {
	case n < 0:
		return palette16[0]
	case n < 16:
		return palette16[n]
	case n < 232:
		n -= 16
		lv := func(i int) uint8 {
			if i == 0 {
				return 0
			}
			return uint8(55 + 40*i)
		}
		return RGB{lv(n / 36), lv(n / 6 % 6), lv(n % 6)}
	case n < 256:
		g := uint8(8 + 10*(n-232))
		return RGB{g, g, g}
	}
	return palette16[0]
}

// Resolve maps a cell colour to RGB; the default colour becomes def.
func Resolve(c vt.Color, def RGB) RGB {
	if r, g, b, ok := c.Direct(); ok {
		return RGB{r, g, b}
	}
	if n, ok := c.Index(); ok {
		return Indexed(n)
	}
	return def
}

// RowSpans turns row y of t into spans of one style each. A blank tail is
// padded to cols so a background colour reaches the edge. The cursor cell, when
// cursorOn, is drawn reversed (and made a space if it is past the text).
func RowSpans(t *vt.Term, y int, th Theme, cursorOn bool) []Span {
	cols := t.Cols()
	cx, cy, vis := t.Cursor()
	showCursor := cursorOn && vis && cy == y
	var out []Span
	add := func(text string, fg, bg RGB, a vt.Attr) {
		sp := Span{Text: text, FG: fg, BG: bg, Bold: a&vt.Bold != 0, Underline: a&vt.Underline != 0, Italic: a&vt.Italic != 0}
		if n := len(out); n > 0 && out[n-1].FG == fg && out[n-1].BG == bg &&
			out[n-1].Bold == sp.Bold && out[n-1].Underline == sp.Underline && out[n-1].Italic == sp.Italic {
			out[n-1].Text += text
			return
		}
		out = append(out, sp)
	}
	for x := 0; x < cols; x++ {
		c := t.Cell(y, x)
		if c.Wide == 2 {
			continue // the tail of a wide character holds nothing
		}
		fg, bg := Resolve(c.FG, th.FG), Resolve(c.BG, th.BG)
		if c.A&vt.Inverse != 0 {
			fg, bg = bg, fg
		}
		if showCursor && x == cx {
			fg, bg = bg, fg
		}
		r := c.R
		if r == 0 {
			r = ' '
		}
		add(string(r), fg, bg, c.A)
	}
	return out
}

// GridFor is how many columns and rows fit in w x h points for a cell of
// cw x ch points, never less than 1x1 and never above the model's limits.
func GridFor(w, h, cw, ch float64) (cols, rows int) {
	if cw <= 0 || ch <= 0 {
		return 1, 1
	}
	cols, rows = int(w/cw), int(h/ch)
	cols = max(1, min(cols, vt.MaxCols))
	rows = max(1, min(rows, vt.MaxRows))
	return cols, rows
}
