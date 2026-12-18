package notchterm

import (
	"os"
	"testing"

	"github.com/go-macos/hotkey"
)

// A combination the library already reads is parsed once: the grave fallback
// must not run (nor re-parse) for it.
func TestParseHotkeyFastPathParsesOnce(t *testing.T) {
	orig := parseCombo
	defer func() { parseCombo = orig }()
	calls := 0
	parseCombo = func(s string) (hotkey.Combo, error) { calls++; return orig(s) }
	if _, err := ParseHotkey("option+command+space"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("ParseCombo called %d times for a plain combination, want 1", calls)
	}
}

// An empty encoding (a key the model does not report) must not touch the
// master: with the master already closed, a real write fails and an empty one
// must not even be attempted.
func TestWriteAllEmptyDoesNotWrite(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	w.Close()
	s := &Session{master: w}
	if err := s.writeAll(nil); err != nil {
		t.Fatalf("empty write reached the master: %v", err)
	}
	if err := s.writeAll([]byte("x")); err == nil {
		t.Fatal("non-empty write to a closed master must fail")
	}
}
