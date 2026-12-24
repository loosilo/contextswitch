// Package flocilock protects the fixed-port Floci world across worktrees.
package flocilock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

type heldError struct {
	holder string
}

func (e heldError) Error() string {
	return fmt.Sprintf("Floci is held by %s; retry when that run ends", e.holder)
}

// Acquire returns a lock released by Close or process exit. Never remove the lock file:
// another process may already have opened the same inode.
func Acquire() (*os.File, error) {
	return acquire(fmt.Sprintf("/tmp/coswitch-floci-%d.lock", os.Getuid()))
}

func acquire(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open Floci lock: %w", err)
	}
	fail := func(err error) (*os.File, error) {
		// Closing a read/write lock file discards no buffered writes and releases the lock.
		_ = f.Close()
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return fail(fmt.Errorf("lock Floci: %w", err))
		}
		owner := make([]byte, 4096)
		n, _ := f.ReadAt(owner, 0) // Partial metadata still identifies the holder where available.
		holder := string(owner[:n])
		if n == 0 {
			holder = "another run"
		}
		return fail(heldError{holder: holder})
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(fmt.Errorf("locate Floci run: %w", err))
	}
	if err := f.Truncate(0); err != nil {
		return fail(fmt.Errorf("clear Floci lock owner: %w", err))
	}
	if _, err := fmt.Fprintf(f, "PID %d in %s", os.Getpid(), cwd); err != nil {
		return fail(fmt.Errorf("write Floci lock owner: %w", err))
	}
	return f, nil
}
