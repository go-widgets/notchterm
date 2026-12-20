//go:build darwin

package notchterm

import (
	"errors"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/go-widgets/vt"
	"golang.org/x/sys/unix"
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
	for _, d := range badSizes {
		if s.Resize(d[0], d[1]) == nil {
			t.Fatalf("%v accepted", d)
		}
	}
	if s.Resize(vt.MaxCols, vt.MaxRows) != nil || s.Resize(1, 1) != nil {
		t.Fatal("limits refused")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("reader did not stop after Close")
	}
	if err := s.Resize(80, 24); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Resize after Close: %v", err)
	}
	if err := s.Close(); err != os.ErrClosed {
		t.Fatalf("second Close: %v", err)
	}
}

// Sizes the model refuses are refused by the session, including the 501..1000
// rows that once passed a copy of the limit and left a nil model.
var badSizes = [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1},
	{vt.MaxCols + 1, 1}, {1, vt.MaxRows + 1}, {80, 501}, {80, 600}, {80, 1000}, {1001, 24},
	{math.MinInt, 1}, {1, math.MinInt}, {math.MaxInt, 1}, {1, math.MaxInt}, {65537, 65537}}

func TestEmptyArgv(t *testing.T) {
	for _, a := range [][]string{nil, {}} {
		s, err := NewSession(a, nil, 80, 24, nil)
		if s != nil || err == nil || err.Error() != "notchterm: empty command" {
			t.Fatalf("%v: %v %v", a, s, err)
		}
	}
}

func TestSetWinsizeGuards(t *testing.T) {
	m, _, err := openPty()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1}, {0x10000, 1}, {1, 0x10000}, {math.MaxInt, 1}} {
		if err := setWinsize(m, d[0], d[1]); !errors.Is(err, syscall.EINVAL) {
			t.Fatalf("%v: %v", d, err)
		}
	}
	if err := setWinsize(nil, 80, 24); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("nil file: %v", err)
	}
	m.Close()
	if err := setWinsize(m, 80, 24); err == nil || err.Error() != "use of closed file" {
		t.Fatalf("closed file: %v", err)
	}
}

func TestRefusedResizeLeavesShellAndModel(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ "}, 80, 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, rows := range []int{501, 600, 1000} {
		if s.Resize(80, rows) == nil {
			t.Fatalf("80x%d accepted", rows)
		}
	}
	s.Write([]byte("stty size\n"))
	waitRow(t, s, "24 80")
	if err := s.Resize(80, vt.MaxRows); err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("stty size\n"))
	waitRow(t, s, "500 80")
}

func TestSessionAtModelLimits(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ "}, vt.MaxCols, vt.MaxRows, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("echo edge\n"))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(s.Row(0)+s.Row(1), "edge") {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(s.Row(0)+s.Row(1), "edge") {
		t.Fatal("no output at the largest size")
	}
	s.Close()
}

// Run with -race: Close used to race Resize and Write on the descriptor.
func TestCloseRacesResizeAndWrite(t *testing.T) {
	for i := 0; i < 20; i++ {
		s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ "}, 80, 24, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s.Resize(80+j%5, 24)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s.Write([]byte("x"))
			}
		}()
		s.Close()
		wg.Wait()
	}
}

func TestNoOnDataAfterClose(t *testing.T) {
	var n atomic.Int64
	s, err := NewSession([]string{"/bin/sh", "-c", "while :; do echo xxxxxxxx; done"}, nil, 80, 24, func() { n.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	for n.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	s.Close()
	at := n.Load()
	time.Sleep(100 * time.Millisecond)
	if n.Load() != at {
		t.Fatal("onData ran after Close returned")
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("reader still running after Close")
	}
}

// Every ioctl of openPty can fail, and each failure closes the descriptor and
// returns its own errno.
func TestEachPtyIoctlFails(t *testing.T) {
	old := ptyIoctl
	defer func() { ptyIoctl = old }()
	for failAt := 0; failAt < 3; failAt++ {
		calls, fdSeen := 0, uintptr(0)
		ptyIoctl = func(fd, req uintptr, arg unsafe.Pointer) syscall.Errno {
			fdSeen = fd
			calls++
			if calls-1 == failAt {
				return syscall.EPERM
			}
			return old(fd, req, arg)
		}
		if _, _, err := openPty(); !errors.Is(err, syscall.EPERM) {
			t.Fatalf("failAt %d: %v", failAt, err)
		}
		if calls != failAt+1 {
			t.Fatalf("failAt %d: %d ioctls ran", failAt, calls)
		}
		if _, err := unix.FcntlInt(fdSeen, unix.F_GETFD, 0); err == nil {
			t.Fatalf("failAt %d: descriptor %d leaked", failAt, fdSeen)
		}
	}
}

func TestBounds(t *testing.T) {
	for _, d := range badSizes {
		if _, err := NewSession([]string{"/bin/sh"}, nil, d[0], d[1], nil); err == nil {
			t.Fatalf("%v accepted", d)
		}
	}
	if _, err := NewSession(nil, nil, 80, 24, nil); err == nil {
		t.Fatal("empty command accepted")
	}
}

// The shell asks for the state of ANSI mode 20 (CSI 20 $ p); the session
// writes the model's answer back on the pty. The tty echoes the answer, so
// the screen shows its tail: the model draws nothing for the answer
// ESC[20;2$y, but the line editor of /bin/sh takes ESC[2 and inserts the rest,
// "0;2$y", which is "mode 20 is known and reset"; vt v0.3.0 answered "0;0$y",
// not recognised.
func TestSessionAnswersModeQuery(t *testing.T) {
	s, err := NewSession([]string{"/bin/sh"}, []string{"PS1=$ ", "TERM=xterm-256color"}, 80, 24, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write([]byte("printf '\\033[20$p'\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for y := 0; y < 24; y++ {
			if strings.Contains(s.Row(y), "0;2$y") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no answer 0;2$y on screen; row1=%q row2=%q", s.Row(1), s.Row(2))
}
