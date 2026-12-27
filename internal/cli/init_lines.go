// The lines coswitch puts in a shell's startup files: which are needed, adding them, and taking
// them out again. Each ends in "# added by coswitch", and only such a line is ever removed.
package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/terminal"
)

const (
	mark           = " # added by coswitch"
	loginLine      = `[ -r ~/.bashrc ] && . ~/.bashrc` + mark
	initMode       = "COSWITCH_INIT"
	initWithPrompt = "prompt"
)

func initLine(shell string) string { return `eval "$(coswitch init ` + shell + `)"` + mark }

func promptInitLine(shell string) string {
	// Older releases accept the same arguments and ignore the prompt preference.
	return `eval "$(` + initMode + `=` + initWithPrompt + ` coswitch init ` + shell + `)"` + mark
}

func legacyPromptInitLine(shell string) string {
	return `eval "$(coswitch init ` + shell + ` --prompt)"` + mark
}

// pathLine puts dir in front of PATH, written with $HOME when it is under it.
func pathLine(dir, home string) string {
	if rest, ok := strings.CutPrefix(dir, home+"/"); ok && !strings.ContainsAny(rest, "\"$`\\") {
		return `export PATH="$HOME/` + rest + `:$PATH"` + mark
	}
	return "export PATH=" + terminal.Quote(dir) + `:"$PATH"` + mark
}

func bare(line string) string { return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") }

// isInitLine says that line is the coswitch line as coswitch writes it.
func isInitLine(line, shell string) bool {
	line = bare(line)
	return line == initLine(shell) || line == promptInitLine(shell) || line == legacyPromptInitLine(shell)
}

func isPathLine(line string) bool {
	line, ok := strings.CutSuffix(bare(line), mark)
	return ok && (strings.HasPrefix(line, `export PATH="$HOME/`) && strings.HasSuffix(line, `:$PATH"`) ||
		strings.HasPrefix(line, `export PATH='`) && strings.HasSuffix(line, `':"$PATH"`))
}

func initLineCounts(raw []byte, shell, home string) (present, managed int) {
	for _, part := range strings.SplitAfter(string(raw), "\n") {
		if isInitLine(part, shell) {
			present++
			managed++
		} else if terminal.IsShellInitLine(part, shell, home) {
			present++
		}
	}
	return present, managed
}

func (a *app) rcPath(shell string) string {
	dir := a.home
	if shell == "zsh" && os.Getenv("ZDOTDIR") != "" {
		dir = os.Getenv("ZDOTDIR")
	}
	return filepath.Join(dir, "."+shell+"rc")
}

type rcFile struct {
	path     string
	raw      []byte
	mode     os.FileMode
	created  bool
	readOnly bool
}

func resolveRC(path string) (rcFile, error) {
	// Follow dotfile symlinks rather than replacing them.
	target, err := filepath.EvalSymlinks(path)
	if err == nil {
		path = target
	} else if !os.IsNotExist(err) {
		return rcFile{}, fmt.Errorf("read %s: %w", path, err)
	} else if _, e := os.Lstat(path); e == nil {
		return rcFile{}, fmt.Errorf("%s is a dangling symlink; repair it before running coswitch init", path)
	} else if parent, e := filepath.EvalSymlinks(filepath.Dir(path)); e == nil {
		path = filepath.Join(parent, filepath.Base(path))
	}
	raw, err := os.ReadFile(path)
	created := os.IsNotExist(err)
	if err != nil && !created {
		return rcFile{}, fmt.Errorf("read %s: %w", path, err)
	}
	f := rcFile{path: path, raw: raw, mode: 0600, created: created}
	if !created {
		info, err := os.Stat(path)
		if err != nil {
			return rcFile{}, err
		}
		f.mode = info.Mode().Perm()
		f.readOnly = f.mode&0222 == 0
	}
	return f, nil
}

// setup is what a shell's startup files have and lack.
type setup struct {
	shell            string
	rc               rcFile
	present, managed int     // coswitch lines in rc: all, and those coswitch wrote
	dir              string  // the folder a PATH line has to name, "" when none is needed
	login            *rcFile // bash on a Mac: the login file that has to load ~/.bashrc
}

func (a *app) readSetup(shell string) (setup, error) {
	rc, err := resolveRC(a.rcPath(shell))
	if err != nil {
		return setup{}, err
	}
	s := setup{shell: shell, rc: rc}
	s.present, s.managed = initLineCounts(rc.raw, shell, a.home)
	dir, onPath, err := a.pathDir(shell)
	if err != nil {
		return setup{}, err
	}
	// A folder on this window's PATH may have been typed into it. A coswitch line that is there
	// already is trusted to work; before the first one, only a startup file says that it will.
	if onPath && (s.present > 0 || !a.ownDir(dir)) {
		dir = ""
	}
	if dir != "" && !a.newWindowHas(shell, rc.raw, dir) {
		s.dir = dir
	}
	// A Mac's terminal starts bash as a login shell, which does not read ~/.bashrc by itself.
	if shell == "bash" && a.macOS() && !a.bashSourcesRC() {
		login, err := resolveRC(a.bashLoginPath())
		if err != nil {
			return setup{}, err
		}
		// Where ~/.bashrc loads the login file, loading it back would never end.
		if !terminal.Sources(string(rc.raw), a.home, a.bashLoginPath()) {
			s.login = &login
		}
	}
	return s, nil
}

func (a *app) macOS() bool {
	if a.goos != "" {
		return a.goos == "darwin"
	}
	return runtime.GOOS == "darwin"
}

// pathDir is the folder coswitch is in, and whether this window's PATH has it.
func (a *app) pathDir(shell string) (dir string, onPath bool, err error) {
	exe, exeErr := os.Executable()
	ok, description, fix := binaryCheck(exe, exeErr)
	if ok {
		found, err := exec.LookPath("coswitch")
		return filepath.Dir(found), true, err
	}
	// Another coswitch on PATH is for the person to sort out; one that is nowhere on it gets a line.
	if _, err := exec.LookPath("coswitch"); err != nil && exeErr == nil {
		for _, dir := range []string{os.Getenv("COSWITCH_INSTALL_DIR"), filepath.Join(a.home, ".local", "bin"), filepath.Dir(exe)} {
			if filepath.IsAbs(dir) && sameFile(filepath.Join(dir, "coswitch"), exe) {
				return filepath.Clean(dir), false, nil
			}
		}
	}
	if fix == "" {
		return "", false, errors.New(description)
	}
	return "", false, fmt.Errorf("%s; run this, and add it to %s before running init again:\n  %s", description, a.short(a.rcPath(shell)), fix)
}

// ownDir says that a folder is on PATH only where something of the person's puts it: one under their
// home, or the one the installer was told to use. Every window has the system's folders.
func (a *app) ownDir(dir string) bool {
	if slices.Contains([]string{"/usr/local/bin", "/usr/bin", "/bin"}, dir) {
		return false
	}
	return strings.HasPrefix(dir, a.home+"/") || dir == filepath.Clean(os.Getenv("COSWITCH_INSTALL_DIR"))
}

// newWindowHas says that a new window puts dir on PATH before it reaches the coswitch line. Only
// files it is sure to read count: a PATH line too many does no harm, and one too few does.
func (a *app) newWindowHas(shell string, rc []byte, dir string) bool {
	if setsPath(rc, shell, dir, a.home) {
		return true
	}
	if shell != "zsh" {
		return false
	}
	files := []string{filepath.Join(a.home, ".zshenv"), filepath.Join(filepath.Dir(a.rcPath(shell)), ".zshenv")}
	if a.macOS() { // a Mac's terminal starts a login shell, which reads .zprofile too
		files = append(files, filepath.Join(filepath.Dir(a.rcPath(shell)), ".zprofile"))
	}
	return slices.ContainsFunc(files, func(path string) bool {
		raw, err := os.ReadFile(path)
		return err == nil && setsPath(raw, shell, dir, a.home)
	})
}

func sameFile(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

var pathAssignment = regexp.MustCompile(`^\s*(export\s+|typeset\s+(-\S+\s+)*)?(PATH|path)\+?=`)

// setsPath says that a line of raw, above the coswitch line, already puts dir on PATH, in any of the
// ways people write it. The file is read, never run.
func setsPath(raw []byte, shell, dir, home string) bool {
	spellings := []string{dir}
	if rest, ok := strings.CutPrefix(dir, home+"/"); ok {
		spellings = append(spellings, "$HOME/"+rest, "${HOME}/"+rest, "~/"+rest)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if terminal.IsShellInitLine(line, shell, home) || isInitLine(line, shell) {
			return false
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, spelling := range spellings {
			// uv and pipx put a folder on PATH by loading a file of their own in it.
			loads := regexp.MustCompile(`(^|[;&]\s*)(\.|source)\s+["']?` + regexp.QuoteMeta(spelling) + `/env["']?(\s|;|$)`)
			names := regexp.MustCompile(regexp.QuoteMeta(spelling) + `/?(["':\s)]|$)`)
			if pathAssignment.MatchString(line) && names.MatchString(line) || loads.MatchString(line) {
				return true
			}
		}
	}
	return false
}

// change is one file as it will be, and the lines shown before the yes that writes it.
type change struct {
	file     rcFile
	name     string // ~/.zshrc
	where    string // "at the end of ~/.zshrc"
	shown    []string
	next     string
	replaces bool // the coswitch line that is there becomes another
	receipt  string
}

func (a *app) changes(s setup, prompt bool) []change {
	var out []change
	line := initLine(s.shell)
	if prompt {
		line = promptInitLine(s.shell)
	}
	name := a.short(a.rcPath(s.shell))
	c := change{file: s.rc, name: name, receipt: "shell-init-" + s.shell}
	parts := strings.SplitAfter(string(s.rc.raw), "\n")
	switch {
	case s.present == 0:
		if s.dir != "" {
			c.shown = append(c.shown, pathLine(s.dir, a.home))
		}
		c.shown = append(c.shown, line)
		c.where = "at the end of " + name
		c.next = appended(string(s.rc.raw), c.shown)
	default:
		at := slices.IndexFunc(parts, func(p string) bool {
			return isInitLine(p, s.shell) || terminal.IsShellInitLine(p, s.shell, a.home)
		})
		if s.dir != "" && at >= 0 { // the PATH line has to be read before the line that runs coswitch
			path := pathLine(s.dir, a.home)
			c.shown = append(c.shown, path)
			c.where = "in " + name + ", above the coswitch line"
			parts = slices.Insert(parts, at, path+"\n")
		}
		if prompt {
			for i, part := range parts {
				if bare(part) == initLine(s.shell) || bare(part) == legacyPromptInitLine(s.shell) {
					parts[i] = line + part[len(bare(part)):]
					c.shown = append(c.shown, line)
					c.replaces = true
				}
			}
			if c.replaces {
				c.where = "into " + name + ", in place of the coswitch line that is there"
			}
		}
		c.next = strings.Join(parts, "")
	}
	if len(c.shown) > 0 {
		out = append(out, c)
	}
	if s.login != nil {
		name := a.short(a.bashLoginPath())
		out = append(out, change{
			file: *s.login, name: name, receipt: "shell-init-bash-login",
			where: "in " + name + ", the file a Mac's terminal reads first",
			shown: []string{loginLine}, next: appended(string(s.login.raw), []string{loginLine}),
		})
	}
	return out
}

func appended(raw string, lines []string) string {
	if raw != "" && !strings.HasSuffix(raw, "\n") {
		raw += "\n"
	}
	return raw + strings.Join(lines, "\n") + "\n"
}

// showChanges prints every line that would be added, and where, before the question.
func (a *app) showChanges(changes []change) {
	a.say("")
	for i, c := range changes {
		lead := "So that every new terminal has it, this goes " + c.where + ":"
		if i > 0 {
			lead = "and this " + c.where + ":"
		}
		a.say(lead)
		for _, line := range c.shown { // never folded: a line is copied as it is
			fmt.Fprintln(a.stderr, "  "+line)
		}
	}
}

// howToRunAgain is what to type to be asked again, by its path while PATH does not have it.
func (a *app) howToRunAgain(s setup) string {
	exe, err := os.Executable()
	if ok, _, _ := binaryCheck(exe, err); ok && s.dir == "" {
		return "coswitch init"
	}
	dir := filepath.Join(a.home, ".local", "bin")
	if !sameFile(filepath.Join(dir, "coswitch"), exe) {
		dir = filepath.Dir(exe)
		if set := os.Getenv("COSWITCH_INSTALL_DIR"); set != "" {
			dir = set
		}
	}
	path := a.short(filepath.Join(dir, "coswitch"))
	if strings.ContainsAny(path, " '\"$`\\") {
		path = terminal.Quote(filepath.Join(dir, "coswitch"))
	}
	return path + " init"
}

// The receipt identifies the separator we added to a file without a final newline.
// It never stores the person's rc contents, which may include credentials.
type initReceipt struct {
	Path      string
	Prefix    string
	Separator bool
	Created   bool
}

func prefixHash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (a *app) receiptPath(name string) string {
	return filepath.Join(stateDir(a.home), name+".json")
}

// writeChanges writes nothing unless every file is still what it was when its lines were shown.
func (a *app) writeChanges(changes []change) error {
	for _, c := range changes {
		current, err := os.ReadFile(c.file.path)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("read %s before writing: %w", c.name, err)
		}
		if !bytes.Equal(c.file.raw, current) || c.file.created != os.IsNotExist(err) {
			return fmt.Errorf("%s changed while confirming; run coswitch init again", c.name)
		}
	}
	for _, c := range changes {
		if err := a.writeChange(c); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) writeChange(c change) error {
	raw := string(c.file.raw)
	// A file that has a line of ours keeps the receipt of the first one, which says how it was before.
	first := !slices.ContainsFunc(strings.SplitAfter(raw, "\n"), func(p string) bool { return strings.HasSuffix(bare(p), mark) })
	receiptPath := a.receiptPath(c.receipt)
	if first {
		receipt := initReceipt{Path: c.file.path, Prefix: prefixHash(raw), Separator: raw != "" && !strings.HasSuffix(raw, "\n"), Created: c.file.created}
		b, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		if err = safefile.Write(receiptPath, b, 0600); err != nil {
			return fmt.Errorf("save uninstall receipt %s: %w", receiptPath, err)
		}
	}
	if err := safefile.Write(c.file.path, []byte(c.next), c.file.mode); err != nil {
		var cleanup error
		if first {
			cleanup = os.Remove(receiptPath)
		}
		return fmt.Errorf("write %s: %w", c.name, errors.Join(err, cleanup))
	}
	return nil
}

// stripped is one startup file without the lines coswitch added to it.
type stripped struct {
	file    rcFile
	name    string
	receipt string
	removed []string
	next    string
	created bool // coswitch made the file, and nothing else is in it
}

func (a *app) stripFile(path, receiptName string, ours func(string) bool) (stripped, error) {
	file, err := resolveRC(path)
	if err != nil {
		return stripped{}, err
	}
	r := stripped{file: file, name: a.short(path), receipt: a.receiptPath(receiptName)}
	var receipt initReceipt
	b, err := os.ReadFile(r.receipt)
	if err != nil && !os.IsNotExist(err) {
		return stripped{}, fmt.Errorf("read %s: %w", r.receipt, err)
	}
	if err == nil {
		if err = json.Unmarshal(b, &receipt); err != nil {
			return stripped{}, fmt.Errorf("read %s: %w", r.receipt, err)
		}
	}
	out := ""
	parts := strings.SplitAfter(string(file.raw), "\n")
	for i, part := range parts {
		if ours(part) {
			r.removed = append(r.removed, bare(part))
			if strings.Join(parts[i+1:], "") == "" && receipt.Path == file.path && receipt.Separator && prefixHash(strings.TrimSuffix(out, "\n")) == receipt.Prefix {
				out = strings.TrimSuffix(out, "\n")
			}
			continue
		}
		out += part
	}
	r.next = out
	r.created = receipt.Path == file.path && receipt.Created && out == ""
	return r, nil
}

func (a *app) removeLines(shell string) error {
	rc, err := a.stripFile(a.rcPath(shell), "shell-init-"+shell, func(line string) bool {
		return isInitLine(line, shell) || isPathLine(line)
	})
	if err != nil {
		return err
	}
	all := []stripped{rc}
	if shell == "bash" {
		for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
			// One that cannot be read holds no line of ours, and is no reason to keep the others.
			login, err := a.stripFile(filepath.Join(a.home, name), "shell-init-bash-login", func(line string) bool { return bare(line) == loginLine })
			if err == nil && len(login.removed) > 0 && login.file.path != rc.file.path {
				all = append(all, login)
			}
		}
	}
	for _, r := range all {
		if len(r.removed) > 0 && r.file.readOnly {
			return fmt.Errorf("%s is read-only; take the lines ending%q out of it with your dotfile manager", r.name, mark)
		}
	}
	removed := false
	for _, r := range all {
		if len(r.removed) == 0 {
			continue
		}
		if r.created {
			err = os.Remove(r.file.path)
		} else {
			err = safefile.Write(r.file.path, []byte(r.next), r.file.mode)
		}
		if err != nil {
			return fmt.Errorf("remove coswitch's lines from %s: %w", r.name, err)
		}
		if err := os.Remove(r.receipt); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", r.receipt, err)
		}
		for _, line := range r.removed {
			fmt.Fprintf(a.stderr, "%s: removed %s\n", r.name, line)
		}
		removed = true
	}
	present, _ := initLineCounts([]byte(rc.next), shell, a.home)
	switch {
	case present > 0:
		fmt.Fprintf(a.stderr, "%s: no marked coswitch line to remove; hand-written line kept\n", rc.name)
	case !removed:
		fmt.Fprintf(a.stderr, "%s: no coswitch line to remove\n", rc.name)
	default:
		a.say("Close this terminal to unload the function.")
	}
	return nil
}
