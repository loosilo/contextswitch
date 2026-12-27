package process

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// noOther is for a Stop that has nothing else to look for.
func noOther([]string, []int) bool { return false }

// Stop ends a process with all that it started, however deep, and leaves none behind.
func TestStopEndsEverythingBelow(t *testing.T) {
	// Three shells one inside the other, and a sleep below each. All end by themselves in 20 seconds.
	cmd := exec.Command("sh", "-c", `sleep 20 & echo $! $$; sh -c 'sleep 20 & echo $! $$; sh -c "sleep 20 & echo \$! \$\$; wait"; true'; true`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // a Stop that goes wrong must not end the tests, or CI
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
	Stop(cmd.Process.Pid, noOther)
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

// startMany starts a program so many times, and says when it is at the fifth.
func startMany(times int, start func(*exec.Cmd) error, program string, args ...string) {
	used := make([]byte, 64<<20) // starting another takes a program longer the more memory it uses
	for i := range used {
		used[i] = 1
	}
	for n := range times {
		if err := start(exec.Command(program, args...)); err != nil {
			fmt.Println(err)
			return
		}
		if n == 4 {
			fmt.Println("five")
		}
	}
	runtime.KeepAlive(used)
}

// A process that is just being started is in no list yet, though what starts it is held. It must not be left to go on.
func TestStopEndsWhatIsJustBeingStarted(t *testing.T) {
	if processes() == nil {
		t.Skip("this sandbox does not let the processes be listed")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for range 30 {
		dir := t.TempDir()
		if err := os.Symlink(self, filepath.Join(dir, "nap")); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self)
		cmd.Env = append(os.Environ(), starting+"="+filepath.Join(dir, "nap"))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if !bufio.NewScanner(out).Scan() {
			t.Fatal("it never started five")
		}
		Stop(cmd.Process.Pid, func(env []string, _ []int) bool {
			return slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, starting+"="+dir) })
		})
		_ = cmd.Wait() // it was killed
		for deadline := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
			left := 0
			for pid := range processes() {
				if strings.Contains(arguments(pid), dir) {
					left++
				}
			}
			if left == 0 {
				break
			}
			if time.Now().After(deadline) {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				t.Fatalf("%d of what it started go on", left)
			}
		}
	}
}

// A script that is held while it only just starts must not go on to its next line once the program it waits for is
// ended.
func TestStopHoldsWhatOnlyJustStarts(t *testing.T) {
	if processes() == nil {
		t.Skip("this sandbox does not let the processes be listed")
	}
	dir := t.TempDir()
	script, mark := filepath.Join(dir, "script"), filepath.Join(dir, "mark")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 20\necho on > \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for try := range 60 {
		cmd := exec.Command(script, mark)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(try%30) * 200 * time.Microsecond) // another moment of its start each time
		Stop(cmd.Process.Pid, noOther)
		_ = cmd.Wait() // it was killed
		if _, err := os.Stat(mark); err == nil {
			t.Fatalf("try %d: the script went on after its sleep was ended", try+1)
		}
	}
}

// A script, make or a CI job has one group for all it runs, coswitch among them. What it puts in the background
// while a plugin is stopped looks just like what that plugin left behind, and is not the plugin's.
func TestStopLeavesWhatTheCallerStarts(t *testing.T) {
	if processes() == nil {
		t.Skip("this sandbox does not let the processes be listed")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	plugin := exec.Command("sh", "-c", "sleep 20; true")
	plugin.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := plugin.Start(); err != nil {
		t.Fatal(err)
	}
	group := plugin.Process.Pid
	defer func() { _ = syscall.Kill(-group, syscall.SIGKILL) }()
	// Forty programs and no more. Each ends by itself in 20 seconds.
	caller := exec.Command("sh", "-c", `n=0; while [ $n -lt 40 ]; do n=$((n+1)); ("$0" >/dev/null & echo $!); sleep 0.01; done`, self)
	caller.Env = append(os.Environ(), waiting+"=1")
	caller.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group}
	out, err := caller.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	var pids []int
	for lines := bufio.NewScanner(out); lines.Scan(); {
		pid, err := strconv.Atoi(lines.Text())
		if err != nil {
			t.Fatal(err)
		}
		if pids = append(pids, pid); len(pids) == 5 {
			Stop(group, noOther)
			_ = plugin.Wait() // it was killed
		}
	}
	_ = caller.Wait() // its programs are counted
	ended := 0
	for _, pid := range pids {
		if gone(pid) {
			ended++
		}
	}
	if len(pids) != 40 || ended > 0 {
		t.Errorf("%d of the %d programs the caller started were ended, want 0 of 40", ended, len(pids))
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
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { Stop(cmd.Process.Pid, noOther); _ = cmd.Wait() }()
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
