package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
)

// fileChange is a file coswitch wrote or removed for this terminal.
type fileChange struct {
	plugins.File
	About            string
	created, removed bool
}

// fileChanges is what a plan does to the files of terminal id: the files it writes, and the ones
// kept for the terminal (plugins.Input.TerminalFile) that nothing needs any more. `show` prints it;
// `use` and the others apply it.
func (a *app) fileChanges(id string, want []plugins.File) []fileChange {
	var out []fileChange
	wanted := map[string]bool{}
	for _, f := range want {
		wanted[f.Path] = true
		old, err := os.ReadFile(f.Path)
		if bytes.Equal(old, f.Data) || (err == nil && f.Same != nil && f.Same(old)) {
			continue
		}
		c := fileChange{File: f, created: os.IsNotExist(err)}
		if f.Describe != nil {
			c.About = f.Describe(old)
		}
		out = append(out, c)
	}
	for _, k := range keptFiles(a.world.StateDir) {
		if k.terminal == id && !wanted[k.path] {
			out = append(out, fileChange{File: plugins.File{Path: k.path}, removed: true})
		}
	}
	return out
}

// keptFile is a file kept for one terminal: StateDir/<dir>/<terminal>.<ext>.
type keptFile struct{ path, terminal string }

// keptFiles lists the files kept for terminals, in name order. It reads the directories rather than
// matching a pattern, so a state directory with * or [ in its path is taken as it is.
func keptFiles(stateDir string) []keptFile {
	var out []keptFile
	dirs, _ := os.ReadDir(stateDir)
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(stateDir, d.Name()))
		for _, f := range files {
			if ext := filepath.Ext(f.Name()); ext != "" && !f.IsDir() {
				out = append(out, keptFile{filepath.Join(stateDir, d.Name(), f.Name()), strings.TrimSuffix(f.Name(), ext)})
			}
		}
	}
	return out
}

// applyFiles writes the new files, then removes the old ones.
func (a *app) applyFiles(changes []fileChange) error {
	removeClosedTerminals(a.world.StateDir)
	for _, c := range changes {
		if !c.removed {
			if err := safefile.Write(c.Path, c.Data, 0o600); err != nil {
				return fmt.Errorf("could not write %s: %v", a.short(c.Path), err)
			}
		}
	}
	for _, c := range changes {
		if c.removed {
			os.Remove(c.Path)
		}
	}
	return nil
}

// removeClosedTerminals deletes the files kept for terminals whose shell has exited. A file is named
// after its shell's process ID.
func removeClosedTerminals(stateDir string) {
	for _, k := range keptFiles(stateDir) {
		pid, err := strconv.Atoi(k.terminal)
		if err == nil && syscall.Kill(pid, 0) == syscall.ESRCH {
			os.Remove(k.path)
		}
	}
}
