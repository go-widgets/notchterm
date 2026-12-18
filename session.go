// Package notchterm is the core of a Quake-style drop-down terminal: a pty
// running the user's login shell, modelled by go-widgets/vt, plus the
// show/hide state machine of the panel. The window, hotkey and notchd ear
// are platform layers around it.
package notchterm

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/go-widgets/vt"
)

var errSize = errors.New("notchterm: size out of range")

// validSize bounds the terminal by the model's own limits (vt.MaxCols,
// vt.MaxRows), so a hostile or buggy size request cannot allocate an
// unbounded grid and the model and the pty always agree.
func validSize(cols, rows int) bool {
	return cols >= 1 && rows >= 1 && cols <= vt.MaxCols && rows <= vt.MaxRows
}

// Session is a shell on a pty whose output is parsed into a vt.Term.
type Session struct {
	mu     sync.Mutex // the model and closed
	closed bool
	term   *vt.Term
	master *os.File
	cmd    *exec.Cmd
	done   chan struct{}
	onData func()

	cb  sync.RWMutex // held for reading around onData; Close takes it to fence
	off bool         // no more onData, under cb
}

// NewSession starts argv (e.g. the login shell, "-l") on a new pty of
// cols x rows. onData, if non-nil, is called after each chunk of output was
// applied to the model (from the reader goroutine).
func NewSession(argv, env []string, cols, rows int, onData func()) (*Session, error) {
	if len(argv) == 0 {
		return nil, errors.New("notchterm: empty command")
	}
	term := vt.New(cols, rows)
	if !validSize(cols, rows) || term == nil {
		return nil, errSize
	}
	master, slave, err := openPty()
	if err != nil {
		return nil, err
	}
	cmd, err := startShell(slave, argv, env, cols, rows)
	if err != nil {
		master.Close()
		return nil, err
	}
	s := &Session{term: term, master: master, cmd: cmd, done: make(chan struct{}), onData: onData}
	go s.pump()
	go func() { cmd.Wait() }()
	return s, nil
}

func (s *Session) pump() {
	defer close(s.done)
	buf := make([]byte, 32<<10)
	for {
		n, err := s.master.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.term.Write(buf[:n])
			s.mu.Unlock()
			s.cb.RLock()
			if !s.off && s.onData != nil {
				s.onData()
			}
			s.cb.RUnlock()
		}
		if err != nil {
			return
		}
	}
}

// Write sends keyboard input to the shell.
func (s *Session) Write(p []byte) (int, error) { return s.master.Write(p) }

// Resize changes the model, and only if that succeeded the pty size
// (TIOCSWINSZ), so the two never disagree. It fails after Close.
func (s *Session) Resize(cols, rows int) error {
	if !validSize(cols, rows) {
		return errSize
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return os.ErrClosed
	}
	ok := s.term.Resize(cols, rows)
	s.mu.Unlock()
	if !ok {
		return errSize
	}
	return setWinsize(s.master, cols, rows)
}

// Row returns row y of the model as text (trailing blanks trimmed).
func (s *Session) Row(y int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []rune
	for x := 0; x < s.term.Cols(); x++ {
		out = append(out, s.term.Cell(y, x).R)
	}
	for len(out) > 0 && (out[len(out)-1] == ' ' || out[len(out)-1] == 0) {
		out = out[:len(out)-1]
	}
	return string(out)
}

// Done is closed when the shell's output ended.
func (s *Session) Done() <-chan struct{} { return s.done }

// Close hangs the shell up and releases the pty. When it returns, onData is
// not running and will not run again (so onData must not call Close), and the
// reader has stopped unless a process that kept the slave open holds it for
// more than two seconds. Later calls return os.ErrClosed.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return os.ErrClosed
	}
	s.closed = true
	s.mu.Unlock()
	s.cb.Lock()
	s.off = true
	s.cb.Unlock()
	if s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	err := s.master.Close()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	return err
}
