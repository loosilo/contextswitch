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

// Programs count when they are the ones looked for, however many others run in between.
func TestNestedCountsOnlyTheProgramsLookedFor(t *testing.T) {
	file := filepath.Join(t.TempDir(), "again")
	if err := os.WriteFile(file, []byte(`D=$((${D:-0}+1)); export D
[ $D -ge 6 ] && echo deep && exec sleep 20
sh -c 'sh "$0" level $D; exit' "$0"; exit
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", file, "level", "0")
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
	level := func(program, args string) bool { // the sixth becomes the sleep
		_, err := os.Stat(program)
		return err == nil && strings.HasPrefix(args, "sh\x00"+file+"\x00level\x00")
	}
	if !Nested(cmd.Process.Pid, 5, level) || Nested(cmd.Process.Pid, 6, level) {
		t.Error("want five levels inside one another, no less and no more")
	}
	if Nested(cmd.Process.Pid, 2, func(_, args string) bool { return strings.HasPrefix(args, "sleep") }) {
		t.Error("one sleep counts as two")
	}
}

// A process is within the one that started it only while that runs: what it leaves behind is not.
func TestWithinEndsWithTheProcess(t *testing.T) {
	if !Within(os.Getpid()) || !Within(os.Getppid()) {
		t.Error("this process is not within itself and its parent")
	}
	cmd := exec.Command("sleep", "20")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if processes() == nil {
		t.Skip("this sandbox does not let the processes be listed")
	}
	if Within(cmd.Process.Pid) {
		t.Error("this process is within one it started")
	}
}
