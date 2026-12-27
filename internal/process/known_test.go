package process

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// What this test's own program does instead of the tests: say that it runs and wait to be looked at, stop what it
// started and say whether the system hung up on it, or start one program after another, so many and no more. Only
// the one that stops starts this one again, and as one of the last, which are looked for first.
const (
	waiting  = "PROCESS_TEST_WAITS"
	starting = "PROCESS_TEST_STARTS"
	passing  = "PROCESS_TEST_PASSES"
	stopping = "PROCESS_TEST_STOPS"
)

func TestMain(m *testing.M) {
	switch {
	case os.Getenv(waiting) != "":
		fmt.Println("here")
		time.Sleep(20 * time.Second)
	case os.Getenv(starting) != "":
		os.Setenv(waiting, "1") // what it starts is this program, which only waits
		startMany(40, (*exec.Cmd).Start, os.Getenv(starting))
		time.Sleep(20 * time.Second)
	case os.Getenv(passing) != "":
		startMany(400, (*exec.Cmd).Run, "true")
	case os.Getenv(stopping) != "":
		stopOne()
	default:
		os.Exit(m.Run())
	}
}

// What stops a plugin that goes on without end is this: which program runs in a process, with which arguments,
// and which process started it. CI runs this before any test that needs that stop, on each system.
func TestAProcessSaysWhatItRunsAndWhoStartedIt(t *testing.T) {
	if processes() == nil && os.Getenv("CI") == "" {
		t.Skip("this sandbox does not let the processes be listed")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"whole path": self, "relative path": "./" + filepath.Base(self)} {
		t.Run(name, func(t *testing.T) {
			// No PWD, so that nothing but the system says which folder the relative path is in.
			cmd := &exec.Cmd{Path: path, Args: []string{"a name", "one", "", "two words"}, Dir: filepath.Dir(self), Env: []string{waiting + "=1"}}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			if !bufio.NewScanner(out).Scan() {
				t.Fatal("the program did not start")
			}
			pid := cmd.Process.Pid
			if parent, ok := processes()[pid]; !ok {
				t.Error("the system does not list a process this test started")
			} else if parent != os.Getpid() {
				t.Errorf("the system says process %d started it, and this one, %d, did", parent, os.Getpid())
			}
			if got, want := arguments(pid), "a name\x00one\x00\x00two words"; got != want {
				t.Errorf("the system gives its arguments as %q, want %q", got, want)
			}
			file := program(pid)
			if file == "" {
				t.Fatal("the system does not say which file it runs")
			}
			got, err := os.Stat(file)
			if err != nil {
				t.Fatalf("the system says it runs %q, which cannot be opened: %v", file, err)
			}
			if want, err := os.Stat(self); err != nil || !os.SameFile(got, want) {
				t.Errorf("the system says it runs %q, which is not the same file as %s (%v)", file, self, err)
			}
			t.Logf("it runs %s", file)
		})
	}
}

// stopOne stops shells inside one another and a program in them that starts one that ends at once after another.
func stopOne() {
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	cmd := exec.Command("sh", "-c", `sh -c 'sh -c "\"$0\"; true" "$0"; true' "$0"; true`, os.Args[0])
	cmd.Env = append(os.Environ(), passing+"=1")
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil || !bufio.NewScanner(out).Scan() {
		fmt.Println("it never started five", err)
		return
	}
	Stop(cmd.Process.Pid, noOther)
	_ = cmd.Wait() // it was killed
	select {
	case <-hangup:
		fmt.Println("hung up")
	case <-time.After(100 * time.Millisecond):
		fmt.Println("fine")
	}
}

// macOS hangs up on the whole group of a process that Stop ends in the wrong order: on coswitch, and on the script
// or the CI runner that called it. It does so now and then, and only where launchd shares the session, as on
// a CI runner and not in a terminal's window. Each try has a group of its own, so that no more than that is lost.
func TestStoppingDoesNotHangUpOnTheOneWhoStops(t *testing.T) {
	if processes() == nil && os.Getenv("CI") == "" {
		t.Skip("this sandbox does not let the processes be listed")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for range 12 {
		said := make(chan string)
		for range 5 {
			go func() {
				cmd := exec.Command(self)
				cmd.Env = append(os.Environ(), stopping+"=1")
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				out, err := cmd.CombinedOutput()
				said <- fmt.Sprint(string(out), err)
			}()
		}
		for range 5 {
			if got := <-said; got != "fine\n<nil>" {
				t.Errorf("stopping what it started: %q", got)
			}
		}
		if t.Failed() {
			return
		}
	}
}
