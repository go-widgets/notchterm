package notchterm

import (
	"errors"
	"math"
	"strings"
	"syscall"
	"testing"
	"time"
)

func waitRow(t *testing.T, s *Session, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for y := 0; y < 24; y++ {
			if strings.HasPrefix(s.Row(y), want) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no row starting with %q; row0=%q", want, s.Row(0))
}

// The echo round trip of the brief: keys in, pty, shell, pty, vt model.
func TestEchoRoundTrip(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ ", "TERM=xterm-256color"}, 80, 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write([]byte("echo notch$((20+22))\n")); err != nil {
		t.Fatal(err)
	}
	waitRow(t, s, "notch42")
}

func TestResizeReachesShell(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ "}, 80, 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("stty size\n"))
	waitRow(t, s, "30 100")
}

func TestPtyFailures(t *testing.T) {
	old := ptmxPath
	defer func() { ptmxPath = old }()
	for _, p := range []string{"/nonexistent/ptmx", "/dev/null"} {
		ptmxPath = p
		if _, _, err := openPty(); err == nil {
			t.Fatalf("%s accepted as a pty", p)
		}
		if _, err := NewSession([]string{"/bin/sh"}, nil, 80, 24, nil); err == nil {
			t.Fatalf("%s: session started", p)
		}
	}
	// Each refusal must carry its own cause, not a later step's.
	ptmxPath = "/nonexistent/ptmx"
	if _, err := NewSession([]string{"/bin/sh"}, nil, 80, 24, nil); !errors.Is(err, syscall.ENOENT) {
		t.Fatalf("missing ptmx: %v", err)
	}
	ptmxPath = "/dev/null"
	if _, err := NewSession([]string{"/bin/sh"}, nil, 80, 24, nil); !errors.Is(err, syscall.ENODEV) {
		t.Fatalf("non-pty ptmx: %v", err)
	}
	if _, err := startShell("/nonexistent/tty", []string{"/bin/sh"}, nil, 80, 24); !errors.Is(err, syscall.ENOENT) {
		t.Fatalf("missing slave: %v", err)
	}
	// The shell must not even be launched when the window size cannot be set.
	if cmd, err := startShell("/dev/null", []string{"/bin/sh"}, nil, 80, 24); !errors.Is(err, syscall.ENODEV) || cmd != nil {
		t.Fatalf("non-tty slave: %v, %v", cmd, err)
	}
	ptmxPath = old
	if _, err := NewSession([]string{"/nonexistent/shell"}, nil, 80, 24, nil); err == nil {
		t.Fatal("missing shell accepted")
	}
}

func TestResizeBoundsAndClose(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ "}, 80, 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1}, {MaxDim + 1, 1}, {1, MaxDim + 1},
		{math.MinInt, 1}, {1, math.MinInt}, {math.MaxInt, 1}, {1, math.MaxInt}, {65537, 65537}} {
		if s.Resize(d[0], d[1]) == nil {
			t.Fatalf("%v accepted", d)
		}
	}
	if s.Resize(MaxDim, MaxDim) != nil || s.Resize(1, 1) != nil {
		t.Fatal("limits refused")
	}
	s.Close()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("reader did not stop after Close")
	}
}

func TestBounds(t *testing.T) {
	for _, d := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1}, {MaxDim + 1, 1}, {1, MaxDim + 1},
		{math.MinInt, 1}, {1, math.MinInt}, {math.MaxInt, 1}, {1, math.MaxInt}, {65537, 65537}} {
		if _, err := NewSession([]string{"/bin/sh"}, nil, d[0], d[1], nil); err == nil {
			t.Fatalf("%v accepted", d)
		}
	}
	if _, err := NewSession(nil, nil, 80, 24, nil); err == nil {
		t.Fatal("empty command accepted")
	}
}
