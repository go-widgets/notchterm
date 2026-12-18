package notchterm

import (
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

// ptmxPath is a variable so tests can point it at a device that is not a pty.
var ptmxPath = "/dev/ptmx"

// ptyIoctl is a variable so tests can fail each of the three requests.
var ptyIoctl = func(fd, req uintptr, arg unsafe.Pointer) syscall.Errno {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(arg))
	return e
}

// openPty returns the master side and the path of the slave.
func openPty() (master *os.File, slave string, err error) {
	fd, err := unix.Open(ptmxPath, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	var name [128]byte
	for _, r := range []struct {
		req uintptr
		arg unsafe.Pointer
	}{{tiocPtyGrant, nil}, {tiocPtyUnlk, nil}, {tiocPtyGName, unsafe.Pointer(&name[0])}} {
		if e := ptyIoctl(uintptr(fd), r.req, r.arg); e != 0 {
			unix.Close(fd)
			return nil, "", e
		}
	}
	n := 0
	for n < len(name) && name[n] != 0 {
		n++
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), string(name[:n]), nil
}

// setWinsize applies TIOCSWINSZ so the shell sees the panel's size.
// The descriptor is used inside SyscallConn().Control, which holds a reference
// on it: a concurrent Close waits, and a closed file is an error, so the
// ioctl can never reach a descriptor number that was closed and reused (f.Fd()
// gives no such guarantee). The caller bounds cols and rows by vt's limits,
// which fit a uint16.
func setWinsize(f *os.File, cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 0xffff || rows > 0xffff {
		return unix.EINVAL
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ioerr error
	if err := rc.Control(func(fd uintptr) {
		ioerr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ,
			&unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
	}); err != nil {
		return err
	}
	return ioerr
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
