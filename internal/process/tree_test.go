package process

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Stop ends a process with all that it started, however deep, and leaves none behind.
func TestStopEndsEverythingBelow(t *testing.T) {
	// Three shells one inside the other, and a sleep below each. All end by themselves in 20 seconds.
	cmd := exec.Command("sh", "-c", `sleep 20 & echo $! $$; sh -c 'sleep 20 & echo $! $$; sh -c "sleep 20 & echo \$! \$\$; wait"; true'; true`)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pids []string
	for lines := bufio.NewScanner(out); len(pids) < 6 && lines.Scan(); {
		pids = append(pids, strings.Fields(lines.Text())...)
	}
	if processes() == nil {
		_ = cmd.Process.Kill()
		t.Skip("this sandbox does not let the processes be listed")
	}
	if n := Repeats(cmd.Process.Pid); n != 1 {
		t.Errorf("Repeats = %d of three shells with work of their own, want 1", n)
	}
	Stop(cmd.Process.Pid)
	_ = cmd.Wait() // it was killed
	// The system collects those without a parent in its own time.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var left []string
		for pid := range processes() {
			if p := strconv.Itoa(pid); slices.Contains(pids, p) {
				left = append(left, p)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still there: %v of %v", left, pids)
		}
	}
}

// A script that runs itself is counted by its command line, whatever its file is.
func TestRepeatsCountsACommandInsideItself(t *testing.T) {
	file := filepath.Join(t.TempDir(), "again")
	if err := os.WriteFile(file, []byte(`D=$((${D:-0}+1)); export D
[ $D -ge 6 ] && echo deep && exec sleep 20
sh "$0" describe
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", file, "describe")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { Stop(cmd.Process.Pid); _ = cmd.Wait() }()
	if !bufio.NewScanner(out).Scan() {
		t.Fatal("it never got to its sixth run")
	}
	if processes() == nil {
		t.Skip("this sandbox does not let the processes be listed")
	}
	if n := Repeats(cmd.Process.Pid); n != 5 && n != 6 { // the sixth becomes the sleep
		t.Errorf("Repeats = %d, want 5", n)
	}
}

// A shell function that calls itself in subshells is one program, however deep it goes.
func TestRepeatsDoesNotCountSubshells(t *testing.T) {
	cmd := exec.Command("sh", "-c", `f() { if [ $1 = 0 ]; then echo deep >&2; sleep 20; else ( f $(($1-1)); true ); fi; }; f 8; true`)
	out, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { Stop(cmd.Process.Pid); _ = cmd.Wait() }()
	if !bufio.NewScanner(out).Scan() {
		t.Fatal("it never got to its last subshell")
	}
	if n := Repeats(cmd.Process.Pid); n != 1 {
		t.Errorf("Repeats = %d of one shell with subshells, want 1", n)
	}
}
