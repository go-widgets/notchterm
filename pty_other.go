//go:build !darwin

package notchterm

import (
	"errors"
	"os"
	"os/exec"
)

// notchterm drives the macOS pty (pty_darwin.go). Elsewhere the package only
// compiles, so CI can vet and test the portable files on Linux, and NewSession
// reports that the platform is not supported.

func openPty() (master *os.File, slave string, err error) {
	return nil, "", errors.ErrUnsupported
}

func setWinsize(f *os.File, cols, rows int) error { return errors.ErrUnsupported }

func startShell(slave string, argv, env []string, cols, rows int) (*exec.Cmd, error) {
	return nil, errors.ErrUnsupported
}
