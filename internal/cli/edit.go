package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) editCmd() *cobra.Command {
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "edit [context]",
		Short: "Open the config file in your editor; a broken edit is never saved",
		Long: `Open the config file in $VISUAL or $EDITOR, at the context if you name one. You
edit a copy: it replaces the file only when it reads correctly, and coswitch
then prints what changed. With no config yet, it starts from one that explains
every key, and so it does from the empty one init writes, which stays as it was
if you change nothing. With --dry-run, edit a temporary copy and preview changes
without saving the config. In a terminal, coswitch offers to reopen or discard
a kept edit and asks before saving. For a reopened edit, it shows a preview
first and requires an explicit yes. With --yes, edit the saved config without
prompts.`,
		Example:           "  coswitch edit",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: a.completeContext,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.editOptions(config.DefaultPath(a.home), args, dryRun, yes)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview an edited copy without saving the config")
	cmd.Flags().BoolVar(&yes, "yes", false, "save a valid edit without asking for confirmation")
	return cmd
}

func (a *app) editOptions(path string, args []string, dryRun, yes bool) error {
	dir := filepath.Dir(path)
	if !dryRun {
		lock, err := lockEditDir(dir)
		if err != nil {
			return err
		}
		defer lock.Close() // Closing the directory releases the edit lock.
	}
	saved, err := os.ReadFile(path)
	exists := err == nil
	if !exists && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	old, err := config.Parse(path, saved)
	line := 0
	if err != nil {
		// Start from the broken file so the editor can repair it.
		fmt.Fprintf(a.stderr, "coswitch: %s\n", a.shortValue(err.Error()))
		old = nil
	} else {
		old.Exists = exists
		if len(args) == 1 && old.Contexts[args[0]] != nil {
			line = old.Contexts[args[0]].Line
		}
	}
	orig := saved
	if blank(orig) {
		orig = []byte(a.defaultConfig())
		// On the last line of the example, so that all of it is on the screen.
		if before, _, found := strings.Cut(string(orig), "  #\n"+everyKey); found {
			line = 1 + strings.Count(before, "\n") - 1
		}
	}
	in := bufio.NewReader(os.Stdin)
	interactive := !yes && isTerminal()
	prefix := editPrefix(path)
	var tmp string
	var reopened bool
	if dryRun {
		dir = ""
	} else if interactive {
		tmp, err = keptEdit(dir, prefix, path == config.SelectedPath(a.home), orig)
		if err != nil {
			return err
		}
		if tmp != "" {
			reopened, err = a.askEdit(in, "Open the kept edit at "+a.short(tmp)+"? [Y/n] (n discards it) ", true)
			if err != nil {
				fmt.Fprintln(a.stderr)
				return exitError(2)
			}
			if reopened {
				line = 0
			} else {
				if err := os.Remove(tmp); err != nil {
					return fmt.Errorf("discard the kept edit at %s: %w", a.short(tmp), err)
				}
				fmt.Fprintf(a.stderr, "Discarded the kept edit at %s.\n", a.short(tmp))
				tmp = ""
			}
		}
	}
	if tmp == "" {
		tmp, err = newEditCopy(dir, prefix, orig)
		if err != nil {
			return err
		}
	}
	for {
		editorErr := openEditor(tmp, line)
		edited, err := os.ReadFile(tmp)
		if err != nil {
			return fmt.Errorf("read your edit at %s: %w", a.short(tmp), err)
		}
		// An unchanged starter config still needs saving unless this is a dry run.
		if bytes.Equal(edited, orig) && (editorErr != nil || old == nil || old.Exists || dryRun) {
			if err := os.Remove(tmp); err != nil {
				return err
			}
			if editorErr != nil {
				return editorErr
			}
			fmt.Fprintln(a.stderr, "No changes.")
			return nil
		}
		recovery := "your edit is in " + a.short(tmp) + "."
		if !dryRun {
			command := "coswitch edit"
			if override := os.Getenv("COSWITCH_CONFIG"); override != "" {
				command = "COSWITCH_CONFIG=" + shellWord(override) + " " + command
			}
			recovery += " Run `" + command + "` to reopen it."
		}
		kept := a.short(path) + " is unchanged and " + recovery
		if editorErr != nil {
			return fmt.Errorf("%w\n%s", editorErr, kept)
		}
		next, err := config.Parse(path, edited)
		if err == nil {
			err = a.check(next)
		}
		if err == nil && old != nil {
			err = a.checkNewNames(old, next)
		}
		if err == nil {
			if dryRun {
				a.printConfigChanges(old, next, true)
				return os.Remove(tmp)
			}
			if interactive {
				prompt := "Save changes to " + a.short(path) + "? "
				if reopened {
					a.printConfigChanges(old, next, true)
					prompt += "[y/N] "
				} else {
					prompt += "[Y/n] "
				}
				save, err := a.askEdit(in, prompt, !reopened)
				if !save || err != nil {
					if err != nil {
						fmt.Fprintln(a.stderr)
					}
					fmt.Fprintln(a.stderr, kept)
					return exitError(2)
				}
			}
			current, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("check the config before saving: %w\n%s", err, kept)
			}
			if exists != (err == nil) || !bytes.Equal(saved, current) {
				return fmt.Errorf("%s changed while this edit was open and %s", a.short(path), recovery)
			}
			if err := safefile.Write(path, edited, 0o600); err != nil {
				return fmt.Errorf("%w\n%s", err, kept)
			}
			a.printConfigChanges(old, next, false)
			a.warnEditFolders(next)
			if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(a.stderr, "coswitch: could not remove the copy at %s: %v\n", a.short(tmp), err)
			}
			if old != nil && len(old.Order) == 0 && len(next.Order) > 0 {
				fmt.Fprintf(a.stderr, "Switch to it with `coswitch use %s`\n", shellWord(next.Order[0]))
			}
			if old != nil {
				a.pruneRemovedSecrets(old.Contexts, next.Contexts)
			}
			return nil
		}
		fmt.Fprintf(a.stderr, "coswitch: %v\n", strings.ReplaceAll(err.Error(), filepath.Base(tmp), filepath.Base(path)))
		if interactive {
			again, err := a.askEdit(in, "Edit it again? [Y/n] ", true)
			if err == nil && again {
				continue
			}
			if err != nil {
				fmt.Fprintln(a.stderr)
			}
		}
		return errors.New(kept)
	}
}

// Lock the directory because editors may replace the copy by renaming it.
func lockEditDir(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close() // The caller needs the lock error.
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("an edit is already open in this config folder. Finish or close it, then try again")
		}
		return nil, fmt.Errorf("lock the config folder for editing: %w", err)
	}
	return f, nil
}

func editPrefix(path string) string { return ".edit-" + filepath.Base(path) + "-" }

func newEditCopy(dir, prefix string, orig []byte) (string, error) {
	f, err := os.CreateTemp(dir, prefix+"*.yaml")
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(orig)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(f.Name()))
	}
	return f.Name(), nil
}

// keptEdit picks the newest remaining copy for this config. Earlier versions used a bare number.
func keptEdit(dir, prefix string, legacy bool, orig []byte) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var newest string
	var latest time.Time
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		stem, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if !ok {
			continue
		}
		number, ok := strings.CutPrefix(stem, prefix)
		if !ok && legacy {
			number, ok = strings.CutPrefix(stem, ".edit-")
		}
		if _, err := strconv.ParseUint(number, 10, 64); !ok || err != nil {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if bytes.Equal(data, orig) {
			if err := os.Remove(path); err != nil {
				return "", err
			}
		} else if newest == "" || info.ModTime().After(latest) {
			newest, latest = path, info.ModTime()
		}
	}
	return newest, nil
}

func (a *app) askEdit(in *bufio.Reader, prompt string, defaultYes bool) (bool, error) {
	for {
		fmt.Fprint(a.stderr, prompt)
		answer, err := in.ReadString('\n')
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return defaultYes, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Fprintln(a.stderr, "Answer y or n.")
	}
}

func (a *app) warnEditFolders(cfg *config.Config) {
	for _, name := range cfg.Order {
		ctx, _, err := cfg.Resolve(name)
		if err != nil || ctx.Folder == "" {
			continue
		}
		dir := a.folderPath(ctx.Folder)
		if !filepath.IsAbs(dir) {
			continue
		}
		info, err := os.Stat(dir)
		msg := ""
		switch {
		case errors.Is(err, os.ErrNotExist):
			msg = "does not exist"
		case err == nil && !info.IsDir():
			msg = "is not a directory"
		}
		if msg != "" {
			a.warn(fmt.Sprintf("%s: folder %s %s.", strings.Map(printable, name), strings.Map(printable, a.short(ctx.Folder)), msg))
		}
	}
}

// blank says whether a config file holds nothing of the person's: it is empty, or as init wrote it.
func blank(b []byte) bool {
	s := strings.TrimSpace(string(b))
	return s == "" || s == "contexts: {}"
}

// checkNewNames checks the names of the contexts an edit adds; those the file has already stay.
func (a *app) checkNewNames(old, next *config.Config) error {
	for _, name := range next.Order {
		if old.Contexts[name] != nil {
			continue
		}
		if err := config.CheckName(name); err != nil {
			return fmt.Errorf("%s:%d: %w", a.short(next.Path), next.Contexts[name].Line, err)
		}
	}
	return nil
}

func openEditor(path string, line int) error {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	args := []string{path}
	switch filepath.Base(strings.Fields(editor)[0]) {
	case "vi", "vim", "nvim", "nano", "emacs", "micro", "hx", "kak":
		if line > 0 {
			args = []string{fmt.Sprintf("+%d", line), path}
		}
	}
	cmd := exec.Command("sh", append([]string{"-c", editor + ` "$@"`, "editor"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the editor %q failed; choose another, as in `EDITOR=nano coswitch edit`", editor)
	}
	return nil
}

func ask(prompt string, yes bool) bool {
	fmt.Fprint(hiding{os.Stderr}, prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return yes
	case "y", "yes":
		return true
	}
	return false
}

// printConfigChanges says what an edit changed, context by context.
func (a *app) printConfigChanges(old, next *config.Config, preview bool) {
	verb := "Saved"
	if preview {
		verb = "Would save"
	}
	if old == nil || !old.Exists {
		fmt.Fprintf(a.stderr, "%s %s; it reads correctly now.\n", verb, a.short(next.Path))
		return
	}
	fmt.Fprintf(a.stderr, "%s %s.\n", verb, a.short(next.Path))
	touched := false
	for _, name := range next.Order {
		o, n := old.Contexts[name], next.Contexts[name]
		if o == nil {
			fmt.Fprintf(a.stderr, "  %s context %s\n", a.paint("32", "+"), name)
			continue
		}
		// Each value is judged with what its context inherits: a reference may lead there.
		previous, before, _ := old.Resolve(name)
		current, after, _ := next.Resolve(name)
		if previous.Folder != current.Folder {
			fmt.Fprintf(a.stderr, "  %s: folder %q → %q\n", name, a.short(previous.Folder), a.short(current.Folder))
		}
		for _, k := range sortedKeys(union(o.Settings, n.Settings)) {
			ov, oOK := o.Settings[k]
			nv, nOK := n.Settings[k]
			switch {
			case !oOK:
				fmt.Fprintf(a.stderr, "  %s: + %s = %s\n", name, k, a.shown(after, k))
			case !nOK:
				fmt.Fprintf(a.stderr, "  %s: - %s (was %s)\n", name, k, a.shown(before, k))
			case ov != nv:
				was := a.shown(before, k)
				fmt.Fprintf(a.stderr, "  %s: %s %s → %s\n", name, a.reg.Said(k), was, beside(a.shown(after, k), was))
			default:
				continue
			}
			if name == a.state.Context {
				touched = true
			}
		}
	}
	removed := false
	for _, name := range old.Order {
		if next.Contexts[name] == nil {
			removed = true
			fmt.Fprintf(a.stderr, "  %s context %s\n", a.paint("31", "-"), name)
		}
	}
	if preview && removed {
		fmt.Fprintln(a.stderr, "Saving also deletes keychain items used only by removed contexts.")
	}
	if touched {
		fmt.Fprintf(a.stderr, "This terminal uses %s and still has the old values; `coswitch use %s` applies the new ones.\n", a.state.Context, terminal.Quote(a.state.Context))
	}
}

func union(x, y map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range x {
		out[k] = v
	}
	for k, v := range y {
		out[k] = v
	}
	return out
}

// defaultConfig is the starting config: every key of every plugin, commented out, with what it
// does. It is written from the plugins' own descriptions, so it cannot fall behind them.
func (a *app) defaultConfig() string {
	var b strings.Builder
	b.WriteString(`# Your contexts. A context is everything one piece of work needs in a terminal, and
# ` + "`coswitch use NAME`" + ` switches to it.
#
#   coswitch show NAME        prints what switching to a context would change
#   coswitch plugin           lists the lanes a context can have, and adds tools of your own
#   coswitch set              lists every key and what it changes
#
# A name in capitals is a variable. A lane takes one value (docker: colima), or a map when you
# set more of it (git: {name: Ada, email: ada@work.example}). A value can use another setting,
# ${git.email}, the context's name, ${context}, or a variable, ${HOME}.

contexts:
`)
	b.WriteString(a.starterExample())
	b.WriteString(everyKey + `  #
  # example:
  #   description: day to day            # shown in lists
  #   extends: other-context             # start from another context's settings
  #   folder: ~/code/example             # coswitch use moves this terminal here; default stays where it is
  #   confirm: true                      # ask why before switching, and keep the reason; default false
  #   expires: 1h                        # switch back after this long; default never
`)
	for _, p := range a.reg.List {
		fmt.Fprintf(&b, "  #\n  #   %s:   # %s\n", p.Name(), p.About())
		for _, k := range p.Keys() {
			if k.Name == plugins.AnyName {
				fmt.Fprintf(&b, "  #     # any variable: %s\n", k.Help)
				fmt.Fprintf(&b, "  #     %s\n", k.Example)
				continue
			}
			fmt.Fprintf(&b, "  #     # %s\n  #     # changes %s\n", k.Help, k.Changes)
			fmt.Fprintf(&b, "  #     %s: %s\n", k.Name, k.Example)
		}
	}
	b.WriteString(`
# What ` + "`coswitch discover`" + ` reads, for those who use AWS SSO.
#   regions: where it looks for EKS clusters. Default: the region of each SSO session.
#   sessions: the [sso-session]s of ~/.aws/config it reads, saved when it asks which. Default: the
#             only one; with several, it asks in a terminal and stops in a script.
#   offered:  written by discover: each account and the roles it has shown. Deleted contexts
#             stay absent; remove an account's entry to import its missing roles again.
# discover:
#   regions: [eu-west-1]
#   sessions: [acme]
`)
	return b.String()
}
