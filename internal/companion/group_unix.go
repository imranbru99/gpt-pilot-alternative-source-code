//go:build unix

package companion

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// group makes a command and everything it starts end together.
func group(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
}

// lock makes sure that only one watch answers for a folder.
func (f *Folder) lock() (func(), error) {
	h, err := f.root.OpenFile(f.own("watching"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(h.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = h.Close()
		return nil, errors.New("cairn watch runs in this folder already")
	}
	return func() { _ = h.Close() }, nil
}
