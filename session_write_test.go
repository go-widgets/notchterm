package notchterm

import (
	"errors"
	"os"
	"testing"
	"time"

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
	s := &Session{out: make(chan []byte, 1)}
	if err := s.writeAll(nil); err != nil || len(s.out) != 0 {
		t.Fatalf("an empty write was queued: %v", err)
	}
	if err := s.writeAll([]byte("x")); err != nil || len(s.out) != 1 {
		t.Fatalf("a write was not queued: %v", err)
	}
}

// The input queue never blocks the caller: a full queue, an oversized chunk
// and a closed session are refused with their own errors.
func TestWriteAllRefusals(t *testing.T) {
	s := &Session{out: make(chan []byte, 1)}
	if err := s.writeAll([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := s.writeAll([]byte("b")); !errors.Is(err, errInputFull) {
		t.Fatalf("full queue: %v", err)
	}
	if err := s.writeAll(make([]byte, maxInputChunk+1)); !errors.Is(err, errTooLarge) {
		t.Fatalf("oversized chunk: %v", err)
	}
	if err := s.writeAll(make([]byte, maxInputChunk)); errors.Is(err, errTooLarge) {
		t.Fatal("a chunk of exactly the limit was refused as too large")
	}
	s.closed = true
	if err := s.writeAll([]byte("c")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed session: %v", err)
	}
}

// A shell that is not reading must not block Paste: the main thread feeds it.
func TestPasteToANonReadingShellReturns(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh", "-c", "stty raw -echo; sleep 5"}, HostEnv(), 80, 24, nil)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("no pty on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	done := make(chan error, 1)
	go func() {
		var e error
		for i := 0; i < 8; i++ {
			e = s.Paste(make([]byte, 64<<10))
		}
		done <- e
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Paste blocked on a shell that does not read")
	}
}
