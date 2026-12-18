package notchterm

import (
	"strings"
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

func TestBounds(t *testing.T) {
	for _, d := range [][2]int{{0, 1}, {1, 0}, {MaxDim + 1, 1}, {1, MaxDim + 1}} {
		if _, err := NewSession([]string{"/bin/sh"}, nil, d[0], d[1], nil); err == nil {
			t.Fatalf("%v accepted", d)
		}
	}
	if _, err := NewSession(nil, nil, 80, 24, nil); err == nil {
		t.Fatal("empty command accepted")
	}
}
