package cli

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/spf13/cobra"
)

var errShellUnset = errors.New("$SHELL is not set, so coswitch cannot tell which shell this is")

// shellHint adds the repair to errShellUnset where nothing else prints one (doctor prints its own).
func shellHint(err error) error {
	if errors.Is(err, errShellUnset) {
		return fmt.Errorf("%w\nrun this, or the same with /bin/bash, then try again:\n  export SHELL=/bin/zsh", err)
	}
	return err
}

func shellName() (string, error) {
	shell := os.Getenv("COSWITCH_SHELL")
	if shell == "" {
		shell = filepath.Base(os.Getenv("SHELL"))
		if os.Getenv("SHELL") == "" { // Base("") is ".", which reads as an unsupported shell
			return "", errShellUnset
		}
	}
	return shell, checkShell(shell)
}

func checkShell(shell string) error {
	if shell != "zsh" && shell != "bash" {
		return fmt.Errorf("shell %q is unsupported; use zsh or bash", shell)
	}
	return nil
}

func (a *app) rcPath(shell string) string {
	dir := a.home
	if shell == "zsh" && os.Getenv("ZDOTDIR") != "" {
		dir = os.Getenv("ZDOTDIR")
	}
	return filepath.Join(dir, "."+shell+"rc")
}

func initLine(shell string) string {
	return `eval "$(coswitch init ` + shell + `)" # added by coswitch`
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

func (a *app) initCmd() *cobra.Command {
	var uninstall bool
	cmd := &cobra.Command{
		Use: "init [zsh|bash]", Short: "Set up this shell, or print its shell function",
		Long: `With no argument, detect zsh or bash from the loaded function or SHELL, ask, and
add one marked line to ~/.zshrc (ZDOTDIR when set) or ~/.bashrc, unless a line
is already there. A line you wrote yourself counts and is kept. The coswitch on
PATH must be the one you are running, or nothing is written. Open a new terminal
afterwards.

The first time, it also asks which folder holds your contexts: press Enter for
the default, or type an absolute path (~/, $HOME/ and ${HOME}/ work). Existing
config files are kept, and COSWITCH_CONFIG takes precedence.

--uninstall removes only the marked line; the function stays loaded until the
terminal closes. init zsh or init bash prints the function and writes nothing.
Nothing runs on cd.`,
		Example: "  coswitch init",
		Args:    cobra.MaximumNArgs(1), ValidArgs: []string{"zsh", "bash"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				if uninstall {
					return fmt.Errorf("--uninstall takes no shell argument; run coswitch init --uninstall")
				}
				if err := checkShell(args[0]); err != nil {
					return err
				}
				code, err := terminal.Init(args[0])
				if err != nil {
					return err
				}
				_, err = fmt.Fprint(a.stdout, code)
				return err
			}
			shell, err := shellName()
			if err != nil {
				return shellHint(err)
			}
			rc, err := resolveRC(a.rcPath(shell))
			if err != nil {
				return err
			}
			if uninstall {
				return a.removeLine(rc, shell)
			}
			exe, exeErr := os.Executable()
			ok, description, fix := binaryCheck(exe, exeErr)
			if !ok {
				if fix == "" {
					return errors.New(description)
				}
				return fmt.Errorf("%s; run this, and add it to %s before running init again:\n  %s", description, a.short(a.rcPath(shell)), fix)
			}
			in := bufio.NewReader(cmd.InOrStdin())
			present, err := a.addLine(rc, shell, in)
			if err != nil {
				return err
			}
			if present {
				if isTerminal() {
					if err := a.initContextsHome(in); err != nil {
						return err
					}
				}
				a.bashInitNote(shell)
				fmt.Fprintln(a.stderr, "Open a new terminal and type coswitch. If anything is off, coswitch doctor says what.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&uninstall, "uninstall", false, "remove the marked line from this shell's rc file")
	return cmd
}

type rcFile struct {
	path    string
	raw     []byte
	mode    os.FileMode
	created bool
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
	mode := os.FileMode(0600)
	if !created {
		info, err := os.Stat(path)
		if err != nil {
			return rcFile{}, err
		}
		mode = info.Mode().Perm()
		if mode&0222 == 0 {
			return rcFile{}, fmt.Errorf("%s is read-only; manage the shell line with your dotfile manager", path)
		}
	}
	return rcFile{path: path, raw: raw, mode: mode, created: created}, nil
}

func isInitLine(part, shell string) bool {
	return strings.TrimSuffix(strings.TrimSuffix(part, "\n"), "\r") == initLine(shell)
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

func (a *app) addLine(rc rcFile, shell string, in io.Reader) (bool, error) {
	path, raw, mode, created := rc.path, rc.raw, rc.mode, rc.created
	display := a.short(a.rcPath(shell))
	line := initLine(shell)
	receiptPath := filepath.Join(stateDir(a.home), "shell-init-"+shell+".json")

	if present, _ := initLineCounts(raw, shell, a.home); present > 0 {
		fmt.Fprintf(a.stderr, "%s: coswitch line already present\n", display)
		return true, nil
	}
	fmt.Fprintf(a.stderr, "Add coswitch to %s? [Y/n] ", display)
	reader, ok := in.(*bufio.Reader)
	if !ok {
		reader = bufio.NewReader(in)
	}
	answer, err := reader.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && strings.TrimSpace(answer) != "") {
		return false, fmt.Errorf("confirmation was not read; run coswitch init and answer the prompt")
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	if answer != "" && answer != "y" && answer != "yes" {
		fmt.Fprintln(a.stderr, "No files changed")
		return false, nil
	}
	current, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return false, fmt.Errorf("read %s before writing: %w", display, readErr)
	}
	if !bytes.Equal(raw, current) || created != os.IsNotExist(readErr) {
		return false, fmt.Errorf("%s changed while confirming; run coswitch init again", display)
	}
	receipt := initReceipt{Path: path, Prefix: prefixHash(string(raw)), Separator: len(raw) > 0 && raw[len(raw)-1] != '\n', Created: created}
	b, err := json.Marshal(receipt)
	if err != nil {
		return false, err
	}
	if err = safefile.Write(receiptPath, b, 0600); err != nil {
		return false, fmt.Errorf("save uninstall receipt %s: %w", receiptPath, err)
	}
	out := string(raw)
	if receipt.Separator {
		out += "\n"
	}
	out += line + "\n"
	if err = safefile.Write(path, []byte(out), mode); err != nil {
		cleanup := os.Remove(receiptPath)
		return false, fmt.Errorf("write %s: %w", display, errors.Join(err, cleanup))
	}
	fmt.Fprintf(a.stderr, "%s: added %s\n", display, line)
	return true, nil
}

func (a *app) removeLine(rc rcFile, shell string) error {
	path, raw, mode := rc.path, rc.raw, rc.mode
	display := a.short(a.rcPath(shell))
	receiptPath := filepath.Join(stateDir(a.home), "shell-init-"+shell+".json")
	var receipt initReceipt
	b, err := os.ReadFile(receiptPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", receiptPath, err)
	}
	if err == nil {
		if err = json.Unmarshal(b, &receipt); err != nil {
			return fmt.Errorf("read %s: %w", receiptPath, err)
		}
	}
	out := ""
	parts := strings.SplitAfter(string(raw), "\n")
	for i, part := range parts {
		if isInitLine(part, shell) {
			if strings.Join(parts[i+1:], "") == "" && receipt.Path == path && receipt.Separator && prefixHash(strings.TrimSuffix(out, "\n")) == receipt.Prefix {
				out = strings.TrimSuffix(out, "\n")
			}
			continue
		}
		out += part
	}
	if out == string(raw) {
		if present, _ := initLineCounts(raw, shell, a.home); present > 0 {
			fmt.Fprintf(a.stderr, "%s: no marked coswitch line to remove; hand-written line kept\n", display)
		} else {
			fmt.Fprintf(a.stderr, "%s: no coswitch line to remove\n", display)
		}
		return nil
	}
	if receipt.Path == path && receipt.Created && out == "" {
		err = os.Remove(path)
	} else {
		err = safefile.Write(path, []byte(out), mode)
	}
	if err != nil {
		return fmt.Errorf("remove coswitch line from %s: %w", display, err)
	}
	if err := os.Remove(receiptPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", receiptPath, err)
	}
	fmt.Fprintf(a.stderr, "%s: removed coswitch line; close this terminal to unload the function\n", display)
	return nil
}

func (a *app) bashInitNote(shell string) {
	if shell == "bash" && !a.bashSourcesRC() {
		fmt.Fprintf(a.stderr, "For bash login shells, %s must source ~/.bashrc; if the function is missing, coswitch doctor prints the repair\n", a.short(a.bashLoginPath()))
	}
}

// A symlink remembers the folder without shell variables or a second config format.
// Exclusive creation keeps an existing file, including an empty one, untouched.
func (a *app) initContextsHome(in *bufio.Reader) error {
	if os.Getenv("COSWITCH_CONFIG") != "" {
		return nil
	}
	link := filepath.Join(config.Dir(a.home), "config.yaml")
	if _, err := os.Lstat(link); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", link, err)
	}
	fmt.Fprintf(a.stderr, "Contexts folder [%s] (Enter keeps it): ", a.short(config.Dir(a.home)))
	answer, err := in.ReadString('\n')
	if err != nil {
		return fmt.Errorf("contexts folder was not read; run coswitch init and answer the prompt")
	}
	dir := strings.TrimSpace(answer)
	if dir == "" {
		dir = config.Dir(a.home)
	}
	for _, prefix := range []string{"~", "$HOME", "${HOME}"} {
		if dir == prefix {
			dir = a.home
			break
		}
		if strings.HasPrefix(dir, prefix+"/") {
			dir = filepath.Join(a.home, dir[len(prefix)+1:])
			break
		}
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("contexts folder %q must be an absolute path; use ~/%s or an absolute path and run coswitch init again", dir, dir)
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read contexts folder %s: %w", dir, err)
	}
	ext := strings.ToLower(filepath.Ext(dir))
	if ext == ".yaml" || ext == ".yml" || (err == nil && !info.IsDir()) {
		dir = filepath.Dir(dir)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create contexts folder %s: %w", dir, err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	created := err == nil
	if err != nil && !os.IsExist(err) {
		return fmt.Errorf("create contexts file %s: %w", path, err)
	}
	if created {
		_, writeErr := f.WriteString("contexts: {}\n")
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return fmt.Errorf("write contexts file %s: %w", path, err)
		}
	} else if _, err := config.Load(path); err != nil {
		return fmt.Errorf("read contexts file %s: %w", path, err)
	}
	if path != link {
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			return fmt.Errorf("create contexts link folder (file kept at %s): %w", path, err)
		}
		if err := os.Symlink(path, link); err != nil {
			return fmt.Errorf("remember contexts file (file kept at %s): %w", path, err)
		}
	}
	if created {
		fmt.Fprintf(a.stderr, "%s: created contexts file\n", a.short(path))
	} else {
		fmt.Fprintf(a.stderr, "%s: using existing contexts file\n", a.short(path))
	}
	if path != link {
		fmt.Fprintf(a.stderr, "%s: linked to %s\n", a.short(link), a.short(path))
	}
	return nil
}
