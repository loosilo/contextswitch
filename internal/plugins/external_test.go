package plugins

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// A copy installed to be run and not read cannot be told apart from a plugin, so it is not run either.
// It is listed with the reason. Root reads it all the same, and then it is passed over as a copy.
func TestACopyThatCannotBeReadIsNeverRun(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	paths := []string{filepath.Join(bin, "coswitch-old"), filepath.Join(dir, "backup")}
	build := exec.Command("go", "build", "-o", paths[0], "../../cmd/coswitch")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	program, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths[1], program, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if err := os.Chmod(path, 0o111); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	found := FindUser(dir)
	for _, p := range found {
		if b, unread := p.(*Broken); !unread || !errors.Is(b.err, fs.ErrPermission) {
			t.Errorf("%s would be run to ask what it is", p.Name())
		}
	}
	if os.Getuid() != 0 && len(found) != len(paths) {
		t.Errorf("%d of %d unreadable files are listed", len(found), len(paths))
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
