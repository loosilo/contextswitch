package process

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// waiting makes this test's own program say that it runs, and wait to be looked at.
const waiting = "PROCESS_TEST_WAITS"

func TestMain(m *testing.M) {
	if os.Getenv(waiting) != "" {
		fmt.Println("here")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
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
