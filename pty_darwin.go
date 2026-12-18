package notchterm

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ioctl requests from <sys/ttycom.h> (macOS SDK): posix_openpt(3) is
// open("/dev/ptmx"), then grantpt = TIOCPTYGRANT, unlockpt = TIOCPTYUNLK,
// ptsname = TIOCPTYGNAME.
const (
	tiocPtyGrant = 0x20007454
	tiocPtyUnlk  = 0x20007452
	tiocPtyGName = 0x40807453
)

// openPty returns the master side and the path of the slave.
func openPty() (master *os.File, slave string, err error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	if err = ioctlNone(fd, tiocPtyGrant); err == nil {
		err = ioctlNone(fd, tiocPtyUnlk)
	}
	var name [128]byte
	if err == nil {
		_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), tiocPtyGName, uintptr(unsafe.Pointer(&name[0])))
		if e != 0 {
			err = e
		}
	}
	if err != nil {
		unix.Close(fd)
		return nil, "", err
	}
	n := 0
	for n < len(name) && name[n] != 0 {
		n++
	}
	if n == 0 {
		unix.Close(fd)
		return nil, "", errors.New("notchterm: empty slave name")
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), string(name[:n]), nil
}

func ioctlNone(fd int, req uintptr) error {
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, 0); e != 0 {
		return e
	}
	return nil
}

// setWinsize applies TIOCSWINSZ so the shell sees the panel's size.
func setWinsize(f *os.File, cols, rows int) error {
	return unix.IoctlSetWinsize(int(f.Fd()), unix.TIOCSWINSZ,
		&unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
}

// startShell runs argv on the slave as a session leader with it as the
// controlling terminal; it runs as the user, with their environment.
func startShell(slave string, argv, env []string, cols, rows int) (*exec.Cmd, error) {
	tty, err := os.OpenFile(slave, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	// macOS refuses TIOCSWINSZ on a master whose slave was never opened.
	if err := setWinsize(tty, cols, rows); err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	return cmd, cmd.Start()
}
