package flocilock

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockNamesHolderAndReleasesAfterExit(t *testing.T) {
	if path := os.Getenv("FLOCI_LOCK_TEST_PATH"); path != "" {
		lock, err := acquire(path)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if os.Getenv("FLOCI_LOCK_TEST_FAIL") == "1" {
			os.Exit(7)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "lock")
	lock, err := acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockNamesHolderAndReleasesAfterExit$")
	cmd.Env = append(os.Environ(), "FLOCI_LOCK_TEST_PATH="+path)
	out, err := cmd.CombinedOutput()
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		t.Fatal(cwdErr)
	}
	if err == nil || !strings.Contains(string(out), fmt.Sprintf("Floci is held by PID %d in ", os.Getpid())) || !strings.Contains(string(out), cwd) {
		t.Fatalf("contender: %v\n%s", err, out)
	}
	if err := lock.Truncate(0); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(os.Args[0], "-test.run=^TestLockNamesHolderAndReleasesAfterExit$")
	cmd.Env = append(os.Environ(), "FLOCI_LOCK_TEST_PATH="+path)
	out, err = cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Floci is held by another run; retry") {
		t.Fatalf("unnamed holder: %v\n%s", err, out)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(os.Args[0], "-test.run=^TestLockNamesHolderAndReleasesAfterExit$")
	cmd.Env = append(os.Environ(), "FLOCI_LOCK_TEST_PATH="+path, "FLOCI_LOCK_TEST_FAIL=1")
	if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState.ExitCode() != 7 {
		t.Fatalf("failing holder: %v\n%s", err, out)
	}
	// A failed child and each successful child must release the lock on exit.
	for range 2 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLockNamesHolderAndReleasesAfterExit$")
		cmd.Env = append(os.Environ(), "FLOCI_LOCK_TEST_PATH="+path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("after release: %v\n%s", err, out)
		}
	}
}
