package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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
without saving the config. In a terminal, ask before replacing the config; --yes
skips that question.`,
		Example:           "  coswitch edit",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := config.DefaultPath(a.home)
			old, err := config.Load(path)
			if err != nil {
				// Start from the broken file so the editor can repair it.
				fmt.Fprintf(a.stderr, "coswitch: %s\n", a.shortValue(err.Error()))
				old = nil
			}
			line := 0
			if len(args) == 1 && old != nil {
				if ctx := old.Contexts[args[0]]; ctx != nil {
					line = ctx.Line
				}
			}
			return a.editOptions(path, old, line, dryRun, yes)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview an edited copy without saving the config")
	cmd.Flags().BoolVar(&yes, "yes", false, "save a valid edit without asking for confirmation")
	return cmd
}

func (a *app) editOptions(path string, old *config.Config, line int, dryRun, yes bool) error {
	orig, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && blank(orig) {
		orig = []byte(a.defaultConfig())
		// On the last line of the example, so that all of it is on the screen.
		if before, _, found := strings.Cut(string(orig), "  #\n"+everyKey); found {
			line = 1 + strings.Count(before, "\n") - 1
		}
	} else if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); err != nil {
		dir = ""
	}
	f, err := os.CreateTemp(dir, ".edit-*.yaml")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, orig, 0o600); err != nil {
		return err
	}
	for {
		if err := openEditor(tmp, line); err != nil {
			return fmt.Errorf("%v; %s is unchanged, your edit is in %s", err, a.short(path), a.short(tmp))
		}
		edited, err := os.ReadFile(tmp)
		if err != nil {
			return err
		}
		// An unchanged starter config still needs saving unless this is a dry run.
		if string(edited) == string(orig) && (old == nil || old.Exists || dryRun) {
			if err := os.Remove(tmp); err != nil {
				return err
			}
			fmt.Fprintln(a.stderr, "No changes.")
			return nil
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
			if !yes && isTerminal() && !ask("Save changes to "+a.short(path)+"? [Y/n] ", true) {
				fmt.Fprintf(a.stderr, "Cancelled; %s is unchanged, your edit is in %s\n", a.short(path), a.short(tmp))
				return exitError(2)
			}
			if err := safefile.Write(path, edited, 0o600); err != nil {
				return fmt.Errorf("%w; your edit is in %s", err, a.short(tmp))
			}
			if err := os.Remove(tmp); err != nil {
				return err
			}
			a.printConfigChanges(old, next, false)
			if old != nil && len(old.Order) == 0 && len(next.Order) > 0 {
				fmt.Fprintf(a.stderr, "Switch to it with `coswitch use %s`\n", shellWord(next.Order[0]))
			}
			if old != nil {
				a.pruneRemovedSecrets(old.Contexts, next.Contexts)
			}
			return nil
		}
		fmt.Fprintf(a.stderr, "coswitch: %v\n", strings.ReplaceAll(err.Error(), filepath.Base(tmp), filepath.Base(path)))
		if yes || !isTerminal() || !ask("Edit it again? [Y/n] ", true) {
			return fmt.Errorf("%s is unchanged; your edit is in %s", a.short(path), a.short(tmp))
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
		_, before, _ := old.Resolve(name)
		_, after, _ := next.Resolve(name)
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
	for _, name := range old.Order {
		if next.Contexts[name] == nil {
			fmt.Fprintf(a.stderr, "  %s context %s\n", a.paint("31", "-"), name)
		}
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
