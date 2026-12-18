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

	"github.com/go-widgets/vt"
)

// MaxDim bounds the terminal size so a hostile or buggy size request cannot
// allocate an unbounded grid.
const MaxDim = 1000

// Session is a shell on a pty whose output is parsed into a vt.Term.
type Session struct {
	mu     sync.Mutex
	term   *vt.Term
	master *os.File
	cmd    *exec.Cmd
	done   chan struct{}
	onData func()
}

// NewSession starts argv (e.g. the login shell, "-l") on a new pty of
// cols x rows. onData, if non-nil, is called after each chunk of output was
// applied to the model (from the reader goroutine).
func NewSession(argv, env []string, cols, rows int, onData func()) (*Session, error) {
	if len(argv) == 0 {
		return nil, errors.New("notchterm: empty command")
	}
	if cols < 1 || rows < 1 || cols > MaxDim || rows > MaxDim {
		return nil, errors.New("notchterm: size out of range")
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
	s := &Session{term: vt.New(cols, rows), master: master, cmd: cmd, done: make(chan struct{}), onData: onData}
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
			if s.onData != nil {
				s.onData()
			}
		}
		if err != nil {
			return
		}
	}
}

// Write sends keyboard input to the shell.
func (s *Session) Write(p []byte) (int, error) { return s.master.Write(p) }

// Resize changes the model and the pty size (TIOCSWINSZ).
func (s *Session) Resize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > MaxDim || rows > MaxDim {
		return errors.New("notchterm: size out of range")
	}
	s.mu.Lock()
	s.term.Resize(cols, rows)
	s.mu.Unlock()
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

// Close hangs the shell up and releases the pty.
func (s *Session) Close() error {
	err := s.master.Close()
	if s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	return err
}
