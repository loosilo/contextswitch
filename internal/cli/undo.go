package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// Before discover writes, it copies each file it is about to change into a folder of its own,
// with a manifest of what it then writes. `discover --undo` puts the copies back, but only over
// files that are still as discover left them, so nothing changed since is lost.

// write is a file discover is about to write.
type write struct {
	path string
	data []byte
}

type backup struct {
	At    time.Time    `json:"at"`
	Files []backupFile `json:"files"`
	dir   string
}

type backupFile struct {
	Path    string `json:"path"`
	Copy    string `json:"copy,omitempty"` // in the backup's folder; empty when the file did not exist
	Written string `json:"written"`        // sha256 of what discover wrote
}

func (a *app) backups() string { return filepath.Join(a.world.StateDir, "backups") }

// saveBackup copies the files that writes will replace and records what they will hold. It
// returns the backup's folder.
func (a *app) saveBackup(writes []write, at time.Time) (string, error) {
	root := a.backups()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	name := "discover-" + at.Format("20060102-150405")
	dir := filepath.Join(root, name)
	for i := 2; ; i++ {
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", name, i))
	}
	b := backup{At: at}
	for i, w := range writes {
		f := backupFile{Path: w.path, Written: sum(w.data)}
		old, err := os.ReadFile(w.path)
		switch {
		case err == nil:
			f.Copy = fmt.Sprintf("%d-%s", i+1, filepath.Base(w.path))
			if err := os.WriteFile(filepath.Join(dir, f.Copy), old, 0o600); err != nil {
				return "", err
			}
		case !errors.Is(err, fs.ErrNotExist):
			return "", err
		}
		b.Files = append(b.Files, f)
	}
	manifest, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return "", err
	}
	return dir, safefile.Write(filepath.Join(dir, "backup.json"), manifest, 0o600)
}

// lastBackup is the newest backup discover made, or nil when there is none.
func (a *app) lastBackup() (*backup, error) {
	entries, err := os.ReadDir(a.backups())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "discover-") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for i := len(names) - 1; i >= 0; i-- {
		dir := filepath.Join(a.backups(), names[i])
		raw, err := os.ReadFile(filepath.Join(dir, "backup.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue // a run stopped before it had copied everything; it wrote nothing
		}
		if err != nil {
			return nil, err
		}
		b := &backup{dir: dir}
		if err := json.Unmarshal(raw, b); err != nil {
			return nil, fmt.Errorf("%s: %v", a.short(filepath.Join(dir, "backup.json")), err)
		}
		return b, nil
	}
	return nil, nil
}

// undoDiscover puts back the files from before the last discover that wrote any.
func (a *app) undoDiscover() error {
	b, err := a.lastBackup()
	if err != nil {
		return err
	}
	if b == nil {
		return fmt.Errorf("nothing to undo: discover has not written any file yet (it keeps its copies in %s)", a.short(a.backups()))
	}
	fmt.Fprintf(a.stderr, "Putting back the files from before discover of %s:\n", b.At.Local().Format("2 Jan 15:04:05"))
	width := 0
	for _, f := range b.Files {
		width = max(width, len(a.short(f.Path)))
	}
	failed := false
	for _, f := range b.Files {
		mark, note := a.undoFile(b, f)
		failed = failed || mark == "✗"
		fmt.Fprintf(a.stderr, "  %s %-*s  %s\n", mark, width, a.short(f.Path), note)
	}
	if failed {
		return exitError(1)
	}
	return nil
}

// undoFile puts one file back, and says how it went.
func (a *app) undoFile(b *backup, f backupFile) (mark, note string) {
	var before []byte
	if f.Copy != "" {
		var err error
		if before, err = os.ReadFile(filepath.Join(b.dir, f.Copy)); err != nil {
			return "✗", fmt.Sprintf("kept as it is: its copy cannot be read (%v)", err)
		}
	}
	now, err := os.ReadFile(f.Path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "✗", fmt.Sprintf("kept as it is: it cannot be read (%v)", err)
	}
	switch {
	case f.Copy == "" && !exists, f.Copy != "" && exists && bytes.Equal(now, before):
		return "=", "already as it was before"
	case exists && sum(now) != f.Written:
		if f.Copy == "" {
			return "✗", "kept: it changed after discover created it. Remove it with `rm " + a.shellPath(f.Path) + "`"
		}
		return "✗", "kept: it changed after discover wrote it. Put the copy back with `cp " +
			a.shellPath(filepath.Join(b.dir, f.Copy)) + " " + a.shellPath(f.Path) + "`"
	case f.Copy == "":
		if err := os.Remove(f.Path); err != nil {
			return "✗", fmt.Sprintf("kept: %v", err)
		}
		return "-", "removed: discover had created it"
	}
	if err := safefile.Write(f.Path, before, 0o600); err != nil {
		return "✗", fmt.Sprintf("kept as it is: %v", err)
	}
	return "~", "put back as it was"
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellWord is s as one shell argument a person can paste, quoted only when it has to be.
func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return terminal.Quote(s)
}

// shellPath is a path as a shell argument a person can paste: ~ for the home directory, quoted
// only when it has to be.
func (a *app) shellPath(p string) string {
	if rest, ok := strings.CutPrefix(p, a.home+"/"); ok {
		return "~/" + shellWord(rest)
	}
	return shellWord(p)
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
