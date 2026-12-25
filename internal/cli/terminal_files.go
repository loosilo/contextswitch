package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
)

// fileChange is a file coswitch wrote or removed for this terminal.
type fileChange struct {
	plugins.File
	About            string
	created, removed bool
	blocked          bool // it gave kubectl no cluster, on purpose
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
	// This terminal's kubeconfig is looked for by its path too: a folder that cannot be listed hides it
	// from keptFiles, and it is still there.
	own := (plugins.Kubernetes{}).Kubeconfig(&plugins.Input{Terminal: id, World: a.world})
	kept := keptFiles(a.world.StateDir)
	if _, err := os.Lstat(own); !errors.Is(err, fs.ErrNotExist) && !slices.ContainsFunc(kept, func(k keptFile) bool { return k.path == own }) {
		kept = append(kept, keptFile{own, id})
	}
	for _, k := range kept {
		if k.terminal == id && !wanted[k.path] {
			gone := fileChange{File: plugins.File{Path: k.path}, removed: true}
			if b, err := os.ReadFile(k.path); err == nil && k.path == own {
				context, _, ok := kube.CurrentOf(b)
				gone.blocked = ok && context == ""
			}
			out = append(out, gone)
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

// leftBehind is the error for files that nothing needs any more and that could not be removed. Its
// message says what is left and how to remove it.
type leftBehind struct {
	paths   map[string]bool
	message string
}

func (e *leftBehind) Error() string { return e.message }

// switched says whether the terminal moved: a file left behind does not stop that.
func switched(err error) bool {
	var left *leftBehind
	return err == nil || errors.As(err, &left)
}

// made drops the removals that did not happen, so that none is reported as done.
func made(changes []fileChange, err error) []fileChange {
	var left *leftBehind
	if !errors.As(err, &left) {
		return changes
	}
	return slices.DeleteFunc(changes, func(c fileChange) bool { return c.removed && left.paths[c.Path] })
}

// removalError says which files are still there, why, and the command that removes them. A folder
// that cannot be written is made writable first.
func (a *app) removalError(paths []string, why error) *leftBehind {
	left := &leftBehind{paths: map[string]bool{}}
	var names, args []string
	var locked [][2]string // the chmod mode and the folder it is for
	seen := true           // whether each file is known to exist
	for _, p := range paths {
		left.paths[p] = true
		names = append(names, a.short(p))
		args = append(args, a.shellPath(p))
		dir := filepath.Dir(p)
		if _, err := os.Lstat(p); err != nil {
			seen = false
		}
		// Removing a file takes writing to its folder and entering it.
		mode := "u+"
		if info, err := os.Stat(dir); err == nil {
			if info.Mode().Perm()&0o200 == 0 {
				mode += "w"
			}
			if info.Mode().Perm()&0o100 == 0 {
				mode += "x"
			}
		}
		if fix := [2]string{mode, a.shellPath(dir)}; mode != "u+" && !slices.Contains(locked, fix) {
			locked = append(locked, fix)
		}
	}
	repair := "rm "
	if !seen { // it may be gone already, and the command must still work
		repair += "-f "
	}
	repair += strings.Join(args, " ")
	for _, fix := range slices.Backward(locked) {
		repair = "chmod " + fix[0] + " " + fix[1] + " && " + repair
	}
	still, it := "it is", "it"
	if len(paths) > 1 {
		still, it = "they are", "them"
	}
	still += " still there"
	if !seen {
		still = it + " may still be there"
		if len(paths) > 1 {
			still = "they may still be there"
		}
	}
	left.message = fmt.Sprintf("could not remove %s: %v; %s\nremove %s with `%s`", strings.Join(names, ", "), why, still, it, repair)
	return left
}

// applyFiles writes the new files, then removes the old ones. A *leftBehind error means all was
// written and some old file is still there.
func (a *app) applyFiles(changes []fileChange) error {
	removeClosedTerminals(a.world.StateDir)
	for _, c := range changes {
		if !c.removed {
			if err := safefile.Write(c.Path, c.Data, 0o600); err != nil {
				return fmt.Errorf("could not write %s: %v", a.short(c.Path), err)
			}
		}
	}
	var kept []string
	var why error
	for _, c := range changes {
		if !c.removed {
			continue
		}
		if err := os.Remove(c.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			var path *fs.PathError
			if errors.As(err, &path) {
				err = path.Err
			}
			kept, why = append(kept, c.Path), err
		}
	}
	if len(kept) > 0 {
		return a.removalError(kept, why)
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
