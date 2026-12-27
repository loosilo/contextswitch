package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A second copy of coswitch, kept beside the first under another name, is no plugin: asked to describe
// itself it would find itself and ask again, without end. It is only looked at here, never run.
func TestACopyOfCoswitchIsNoPlugin(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	// Built as a release is, so that what tells it apart is what a released copy has.
	build := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", filepath.Join(bin, "coswitch-old"), "../../cmd/coswitch")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	// Built from the file and not the package, a copy no longer says which package it is.
	fromFile := exec.Command("go", "build", "-o", filepath.Join(bin, "coswitch-byfile"), "../../cmd/coswitch/main.go")
	if out, err := fromFile.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, link := range []string{filepath.Join(bin, "coswitch-linked"), filepath.Join(dir, "backup")} {
		if err := os.Symlink(filepath.Join(bin, "coswitch-old"), link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "coswitch-mine"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	var found []string
	for _, p := range FindUser(dir) {
		found = append(found, p.Name())
	}
	if !slices.Equal(found, []string{"mine"}) {
		t.Errorf("plugins = %v, want only mine", found)
	}
}

// runOnly makes a file that may be run and not read, as some installs do.
func runOnly(t *testing.T, from, to string) {
	t.Helper()
	program, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, program, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(to, 0o111); err != nil {
		t.Fatal(err)
	}
}

func TestAPluginThatCannotBeReadStillWorks(t *testing.T) {
	src, bin, dir := t.TempDir(), t.TempDir(), t.TempDir()
	code := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"region\\twhere it goes\") }\n"
	if err := os.WriteFile(filepath.Join(src, "main.go"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(src, "fly"), filepath.Join(src, "main.go"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	runOnly(t, filepath.Join(src, "fly"), filepath.Join(bin, "coswitch-fly"))
	t.Setenv("PATH", bin)
	found := FindUser(dir)
	if len(found) != 1 || len(found[0].Keys()) != 1 || found[0].Keys()[0].Name != "region" {
		t.Fatalf("plugins = %v, want fly with its key", found)
	}
}

// A copy of coswitch that cannot be read cannot be told apart, so it is asked what it is like any plugin.
// The coswitch asked looks for no plugins, or it would ask itself again, without end.
func TestACopyThatCannotBeReadIsAskedOnceAndNoDeeper(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "coswitch"), "../../cmd/coswitch")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	runOnly(t, filepath.Join(bin, "coswitch"), filepath.Join(bin, "coswitch-old"))
	// Every coswitch that looks for plugins asks this one before the copy. It counts, and at the fifth time
	// ends the whole process group, so that a fault here cannot run away.
	witness := "#!/bin/sh\necho asked >> \"$HOME/asked\"\n[ $(grep -c . \"$HOME/asked\") -lt 5 ] || kill -KILL 0\n"
	if err := os.WriteFile(filepath.Join(bin, "coswitch-aaa"), []byte(witness), 0o700); err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limit, filepath.Join(bin, "coswitch"), "plugin")
	cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // a group of its own, for both stops to end
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	asked, readErr := os.ReadFile(filepath.Join(home, "asked"))
	if readErr != nil {
		t.Fatalf("the witness was never asked: %v\n%s", err, out)
	}
	if n := strings.Count(string(asked), "\n"); err != nil || n != 1 {
		t.Fatalf("plugins were looked for %d deep, want 1: %v\n%s", n, err, out)
	}
}

// A pipe can be marked executable. Opening it to see what it is would wait for a writer for ever.
func TestAPipeOnPathDoesNotHoldUpPluginDiscovery(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(bin, "coswitch-pipe"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(bin, "coswitch-pipe"), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	done := make(chan int, 1)
	go func() { done <- len(FindUser(dir)) }()
	select {
	case n := <-done:
		if n != 0 {
			t.Errorf("%d plugins, want none: a pipe is no program", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("plugin discovery is waiting on a pipe")
	}
}
