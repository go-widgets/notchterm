package notchterm

import (
	"testing"
	"unicode/utf8"

	"github.com/go-widgets/vt"
)

// grid renders the visible model as text, one line per row.
func grid(t *vt.Term) string {
	var out []rune
	for y := 0; y < t.Rows(); y++ {
		for x := 0; x < t.Cols(); x++ {
			out = append(out, t.Cell(y, x).R)
		}
		out = append(out, '\n')
	}
	return string(out)
}

func checkTerm(t *testing.T, term *vt.Term) {
	t.Helper()
	if !validSize(term.Cols(), term.Rows()) {
		t.Fatalf("size escaped its bounds: %dx%d", term.Cols(), term.Rows())
	}
	x, y, _ := term.Cursor()
	if x < 0 || y < 0 || x > term.Cols() || y >= term.Rows() {
		t.Fatalf("cursor (%d,%d) outside %dx%d", x, y, term.Cols(), term.Rows())
	}
	for r := 0; r < term.Rows(); r++ {
		for _, s := range RowSpans(term, r, DefaultTheme, true) {
			if !utf8.ValidString(s.Text) {
				t.Fatalf("row %d: span text is not valid UTF-8", r)
			}
		}
	}
	term.TakeDirty()
}

// FuzzStream feeds arbitrary shell output through the same path as the pty
// pump (vt.Term.Write, then the span builder the panel draws from), cut into
// chunks the way read(2) would, with a resize in the middle. Invariants: no
// panic, size and cursor stay inside their bounds, replies stay bounded, and
// the final screen does not depend on where the reads were cut.
func FuzzStream(f *testing.F) {
	for _, s := range []string{
		"",
		"hello\r\nworld\r\n",
		"\x1b[31mred\x1b[0m \x1b[1;4;38;2;1;2;3mx\x1b[m",
		"\x1b[2J\x1b[H\x1b[10;10Hat\x1b[K\x1b[1J",
		"\x1b]0;title\x07\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\",
		"\x1b[?1049h\x1b[?25l\x1b[?2004h\x1b[?1000;1006h\x1b[?1049l",
		"\x1b[c\x1b[6n\x1b[>c\x1b[5n\x1b[?6n\x1bZ",
		"\x1b[999999999;999999999H\x1b[-1A\x1b[99999999999999999999m",
		"\x1bP1$r\x1b\\\x1b_apc\x1b\\\x1bX sos\x1b\\\x1b^pm\x1b\\",
		"\xc3\x28\xe2\x82\xff\xf0\x9f\x98\x80 \u00e9\u0301 \u4e2d\u6587\u200d\U0001f468",
		"\x1b[1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1m",
		"\x1b[3@\x1b[2P\x1b[4L\x1b[2M\x1b[5S\x1b[5T\x1b[3X\x1b[2b\x1bc\x1b7\x1b8\x1bM\x1bD\x1bE",
		"\x1b(0lqk\x1b(B\x0e\x0f\t\b\x00\x7f",
	} {
		f.Add([]byte(s), uint8(3), uint8(80), uint8(24))
	}
	f.Fuzz(func(t *testing.T, data []byte, chunk, cols, rows uint8) {
		c, r := int(cols)%200+1, int(rows)%80+1
		whole, split := vt.New(c, r), vt.New(c, r)
		if whole == nil || split == nil {
			t.Skip()
		}
		replies := 0
		count := func([]byte) { replies++ }
		whole.SetReply(count)
		split.SetReply(count)

		whole.Write(data)
		n := int(chunk)%17 + 1
		for i := 0; i < len(data); i += n {
			j := min(i+n, len(data))
			split.Write(data[i:j])
			checkTerm(t, split)
		}
		checkTerm(t, whole)
		if replies > 2*len(data)+2 {
			t.Fatalf("%d replies to %d bytes", replies, len(data))
		}
		if grid(whole) != grid(split) {
			t.Fatalf("screen depends on read boundaries (chunk %d)", n)
		}

		// the panel resizes, pastes and types into whatever the stream left
		whole.Resize(int(rows)%150+1, int(cols)%60+1)
		checkTerm(t, whole)
		whole.Write(data)
		checkTerm(t, whole)
		if p := whole.EncodePaste(data); len(p) > 2*len(data)+16 {
			t.Fatalf("paste of %d bytes became %d", len(data), len(p))
		}
		for k := vt.Key(0); k < 40; k++ {
			whole.EncodeKey(k, vt.ModShift|vt.ModCtrl)
		}
	})
}

// FuzzKeys covers the AppKit event path: key codes, flags and characters come
// from the system but the strings are arbitrary text.
func FuzzKeys(f *testing.F) {
	f.Add(uint16(0), uint64(0), "a", "a")
	f.Add(uint16(36), uint64(1<<17), "\r", "\r")
	f.Add(uint16(8), uint64(1<<20), "c", "c")
	f.Add(uint16(0), uint64(1<<19), "a", "\u00e5")
	f.Add(uint16(0), ^uint64(0), "\xff\xf7\x00", "\uf700")
	f.Fuzz(func(t *testing.T, code uint16, flags uint64, ignoring, composed string) {
		text, fl := Composed(code, flags, ignoring, composed)
		a := Translate(code, text, fl)
		if a.Kind == SendText && !utf8.ValidRune(a.Rune) {
			t.Fatalf("invalid rune %U", a.Rune)
		}
		vt.EncodeText(a.Rune, a.Mod)
		ModFromFlags(flags)
	})
}
