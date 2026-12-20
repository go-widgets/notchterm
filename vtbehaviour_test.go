package notchterm

import (
	"strings"
	"testing"

	"github.com/go-widgets/vt"
)

// rowText is what the text view draws for row y: the spans' text joined, with
// the padding after the last character removed.
func rowText(tm *vt.Term, y int) string {
	var b strings.Builder
	for _, sp := range RowSpans(tm, y, DefaultTheme, false) {
		b.WriteString(sp.Text)
	}
	return strings.TrimRight(b.String(), " ")
}

// These tests pin what a user sees of go-widgets/vt v0.4.0 to v0.6.1; each
// one fails with vt v0.3.0.

// CSI 20 h (LNM) makes a line feed also return the carriage.
func TestRowSpansNewlineMode(t *testing.T) {
	tm := vt.New(8, 3)
	tm.WriteString("\x1b[20hab\ncd")
	if got := rowText(tm, 1); got != "cd" {
		t.Errorf("LNM on: row 1 = %q, want %q", got, "cd")
	}
	tm.WriteString("\x1b[20l\r\nef\ngh")
	if got := rowText(tm, 2); got != "  gh" {
		t.Errorf("LNM off: row 2 = %q, want %q", got, "  gh")
	}
}

// Format characters (bidi isolates, word joiner, tag characters) have no
// width: they take no cell and reach the text view as nothing.
func TestRowSpansFormatCharacters(t *testing.T) {
	tm := vt.New(12, 2)
	tm.WriteString("a\u2066b\u2069c\u2060d\U000E0041e")
	if got := rowText(tm, 0); got != "abcde" {
		t.Errorf("row 0 = %q, want %q", got, "abcde")
	}
}

// Erasing a character erases a wide character whole: its other half is not
// left behind as a stray cell.
func TestRowSpansWideErase(t *testing.T) {
	tm := vt.New(8, 2)
	tm.WriteString("\u4e2d\u6587\x1b[1;2H\x1b[X")
	// The first wide character is gone, the second is intact.
	if got := rowText(tm, 0); !strings.HasSuffix(got, "\u6587") || strings.Contains(got, "\u4e2d") {
		t.Errorf("row 0 = %q, want only the second wide character", got)
	}
	if got := rowText(tm, 0); got != "  \u6587" {
		t.Errorf("row 0 = %q, want %q", got, "  \u6587")
	}
}
