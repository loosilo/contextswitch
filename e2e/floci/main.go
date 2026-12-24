package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/loosilo/contextswitch/e2e/internal/flocilock"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	lock, err := flocilock.Acquire()
	if err != nil {
		return err
	}
	defer lock.Close()
	// Exec keeps the lock in this process until setup (or stop) exits, also on signals.
	// Go opens files close-on-exec; explicitly carry this one into the shell.
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, lock.Fd(), syscall.F_SETFD, 0); errno != 0 {
		return fmt.Errorf("keep Floci lock during setup: %w", errno)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		return err
	}
	return syscall.Exec(sh, append([]string{"sh", "e2e/floci/setup.sh"}, os.Args[1:]...), os.Environ())
}
