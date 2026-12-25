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
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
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

func (a *app) backupDirs() ([]string, error) {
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
			names = append(names, filepath.Join(a.backups(), e.Name()))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

func (a *app) readBackup(dir string) (*backup, error) {
	path := filepath.Join(dir, "backup.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // a run stopped before it had copied everything; it wrote nothing
	}
	if err != nil {
		return nil, err
	}
	b := &backup{dir: dir}
	if err := json.Unmarshal(raw, b); err != nil {
		return nil, fmt.Errorf("%s: %v", a.short(path), err)
	}
	if b.At.IsZero() || len(b.Files) == 0 {
		return nil, fmt.Errorf("%s: missing backup date or files", a.short(path))
	}
	return b, nil
}

// undoDiscover puts back the files from before the last discover that wrote any.
func (a *app) undoDiscover() error {
	dirs, err := a.backupDirs()
	if err != nil {
		return err
	}
	var b *backup
	for _, dir := range dirs {
		b, err = a.readBackup(dir)
		if err != nil {
			return err
		}
		if b != nil {
			break
		}
	}
	if b == nil {
		return fmt.Errorf("nothing to undo: discover has not written any file yet (it keeps its copies in %s)", a.short(a.backups()))
	}
	var changes []undoChange
	width := 0
	refused, edited := false, false
	for _, f := range b.Files {
		width = max(width, len(a.short(f.Path)))
		c := a.planUndoFile(b, f)
		refused = refused || c.mark == "✗"
		edited = edited || c.edited
		changes = append(changes, c)
	}
	profileErr := a.checkUndoProfiles(changes)
	if !refused && profileErr != nil {
		return profileErr
	}
	// If AWS restoration would remove profiles, restore the contexts first.
	// A refused or failed write must never leave those contexts without AWS.
	sort.SliceStable(changes, func(i, j int) bool { return !changes[i].removesProfiles && changes[j].removesProfiles })
	date := b.At.Local().Format("2 Jan 15:04:05")
	if refused {
		fmt.Fprintf(a.stderr, "Could not undo discover of %s:\n", date)
	} else {
		fmt.Fprintf(a.stderr, "Putting back the files from before discover of %s:\n", date)
	}
	failed := false
	for _, c := range changes {
		mark, note := c.mark, c.note
		if mark == "" {
			if refused || (failed && c.removesProfiles) {
				mark, note = "✗", "kept because another file could not be restored"
			} else {
				mark, note = c.apply()
			}
		}
		failed = failed || mark == "✗"
		fmt.Fprintf(a.stderr, "  %s %-*s  %s\n", mark, width, a.short(c.file.Path), note)
	}
	if edited {
		fmt.Fprintln(a.stderr, "Save any edits you want to keep before running the file commands above. Then retry `coswitch discover --undo`.")
	}
	if profileErr != nil {
		return profileErr
	}
	if failed {
		return exitError(1)
	}
	return nil
}

type undoChange struct {
	file            backupFile
	before, now     []byte
	mark, note      string
	edited          bool
	removesProfiles bool
}

func (a *app) planUndoFile(b *backup, f backupFile) undoChange {
	c := undoChange{file: f}
	c.mark, c.note = a.undoContents(b, &c)
	return c
}

// undoContents checks whether this file still matches what discover wrote.
func (a *app) undoContents(b *backup, c *undoChange) (mark, note string) {
	f := c.file
	if f.Copy != "" {
		var err error
		if c.before, err = os.ReadFile(filepath.Join(b.dir, f.Copy)); err != nil {
			return "✗", fmt.Sprintf("kept as it is: its copy cannot be read (%v)", err)
		}
	}
	now, err := os.ReadFile(f.Path)
	c.now = now
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "✗", fmt.Sprintf("kept as it is: it cannot be read (%v)", err)
	}
	switch {
	case f.Copy == "" && !exists, f.Copy != "" && exists && bytes.Equal(now, c.before):
		return "=", "already as it was before"
	case exists && sum(now) != f.Written:
		c.edited = true
		if f.Copy == "" {
			return "✗", "kept: it changed after discover created it. Remove it with `rm " + a.shellPath(f.Path) + "`"
		}
		return "✗", "kept: it changed after discover wrote it. Put the copy back with `cp " +
			a.shellPath(filepath.Join(b.dir, f.Copy)) + " " + a.shellPath(f.Path) + "`"
	}
	return "", ""
}

func (c undoChange) apply() (mark, note string) {
	if c.file.Copy == "" {
		if err := os.Remove(c.file.Path); err != nil {
			return "✗", fmt.Sprintf("kept: %v", err)
		}
		return "-", "removed: discover had created it"
	}
	if err := safefile.Write(c.file.Path, c.before, 0o600); err != nil {
		return "✗", fmt.Sprintf("kept as it is: %v", err)
	}
	return "~", "put back as it was"
}

func (a *app) checkUndoProfiles(changes []undoChange) error {
	for i := range changes {
		change := &changes[i]
		if change.mark != "" || !bytes.Contains(change.now, []byte("# BEGIN coswitch")) {
			continue
		}
		path := change.file.Path
		now, err := aws.Parse(path, change.now)
		if err != nil {
			return fmt.Errorf("check profiles in %s: %w", a.short(path), err)
		}
		before, err := aws.Parse(path, change.before)
		if err != nil {
			return fmt.Errorf("check profiles in the copy of %s: %w", a.short(path), err)
		}
		var removed []string
		for _, name := range now.Order {
			if now.Profiles[name].Managed && before.Profiles[name] == nil {
				removed = append(removed, name)
			}
		}
		if len(removed) == 0 {
			continue
		}
		change.removesProfiles = true
		configs, err := a.discoverConfigs()
		if err != nil {
			return err
		}
		for i, cfg := range configs {
			for _, c := range changes {
				if c.mark == "" && filepath.Clean(c.file.Path) == filepath.Clean(cfg.Path) {
					configs[i], err = config.Parse(cfg.Path, c.before)
					if err != nil {
						return fmt.Errorf("check contexts in the copy of %s: %w", a.short(cfg.Path), err)
					}
				}
			}
		}
		uses := a.contextProfileUsers(configs, nil)
		a.terminalProfiles(uses)
		uses.includeSources(before)
		var needed []string
		for _, name := range removed {
			if len(uses[name]) > 0 {
				needed = append(needed, name)
			}
		}
		if len(needed) > 0 {
			// Show shared profiles first so a context saved from a discovered one can appear in the summary.
			sort.SliceStable(needed, func(i, j int) bool { return len(uses[needed[i]]) > len(uses[needed[j]]) })
			var rows []string
			for _, name := range needed[:min(3, len(needed))] {
				by := uses[name]
				example := strings.Join(by[:min(3, len(by))], ", ")
				if len(by) > 3 {
					example += fmt.Sprintf(" and %d more", len(by)-3)
				}
				rows = append(rows, fmt.Sprintf("  %s is needed by %s", name, example))
			}
			if repair := a.undoTerminalRepair(needed); repair != "" {
				rows = append(rows, repair)
			}
			return fmt.Errorf("cannot undo discover: %s still in use\n%s",
				count(len(needed), "AWS profile is", "AWS profiles are"), strings.Join(rows, "\n"))
		}
	}
	return nil
}

func (a *app) undoTerminalRepair(removed []string) string {
	if a.lookup == nil {
		return ""
	}
	var unset, commands []string
	off := false
	for _, key := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		live, _ := a.lookup(key)
		var saved *string
		var managed bool
		if a.state != nil {
			saved, managed = a.state.Base[key]
		}
		restore := managed && saved != nil && slices.Contains(removed, *saved)
		active := slices.Contains(removed, live)
		off = off || (managed && (active || restore))
		if restore || (active && !managed) {
			unset = append(unset, key)
		}
	}
	if off {
		commands = append(commands, "`coswitch off`")
	}
	if len(unset) > 0 {
		commands = append(commands, "`unset "+strings.Join(unset, " ")+"`")
	}
	if len(commands) == 0 {
		return ""
	}
	commands = append(commands, "`coswitch discover --undo`")
	return "to clear the terminal's profile,\nrun " + strings.Join(commands, ", then ")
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
