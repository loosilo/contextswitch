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
	return &cobra.Command{
		Use:   "edit [context]",
		Short: "Open the config file in your editor; a broken edit is never saved",
		Long: `Open the config file in $VISUAL or $EDITOR, at the context if you name one. You edit a copy:
it replaces the file only when it reads correctly, and coswitch then prints what changed.
With no config yet, it starts from one that explains every key.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := config.DefaultPath(a.home)
			old, err := config.Load(path)
			if err != nil {
				// A file that does not read is opened as it is, to fix it; it is never replaced.
				fmt.Fprintf(a.stderr, "coswitch: %s\n", a.shortValue(err.Error()))
				old = nil
			}
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				if err := safefile.Write(path, []byte(a.defaultConfig()), 0o600); err != nil {
					return err
				}
				fmt.Fprintf(a.stderr, "Created %s, with every key explained in comments.\n", a.short(path))
			}
			line := 0
			if len(args) == 1 && old != nil {
				if ctx := old.Contexts[args[0]]; ctx != nil {
					line = ctx.Line
				}
			}
			return a.edit(path, old, line)
		},
	}
}

func (a *app) edit(path string, old *config.Config, line int) error {
	orig, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), ".edit-"+filepath.Base(path))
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
		if string(edited) == string(orig) {
			os.Remove(tmp)
			fmt.Fprintln(a.stderr, "No changes.")
			return nil
		}
		next, err := config.Parse(path, edited)
		if err == nil {
			err = a.check(next)
		}
		if err == nil {
			if err := safefile.Write(path, edited, 0o600); err != nil {
				return err
			}
			os.Remove(tmp)
			a.printConfigChanges(old, next)
			return nil
		}
		fmt.Fprintf(a.stderr, "coswitch: %v\n", strings.ReplaceAll(err.Error(), filepath.Base(tmp), filepath.Base(path)))
		if !isTerminal() || !ask("Edit it again? [Y/n] ", true) {
			return fmt.Errorf("%s is unchanged; your edit is in %s", a.short(path), a.short(tmp))
		}
	}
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
		return fmt.Errorf("the editor (%s) failed: %v", editor, err)
	}
	return nil
}

func ask(prompt string, yes bool) bool {
	fmt.Fprint(os.Stderr, prompt)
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
func (a *app) printConfigChanges(old, next *config.Config) {
	if old == nil || !old.Exists {
		fmt.Fprintf(a.stderr, "Saved %s; it reads correctly now.\n", a.short(next.Path))
		return
	}
	fmt.Fprintf(a.stderr, "Saved %s.\n", a.short(next.Path))
	touched := false
	for _, name := range next.Order {
		o, n := old.Contexts[name], next.Contexts[name]
		if o == nil {
			fmt.Fprintf(a.stderr, "  + context %s\n", name)
			continue
		}
		for _, k := range sortedKeys(union(o.Settings, n.Settings)) {
			ov, oOK := o.Settings[k]
			nv, nOK := n.Settings[k]
			switch {
			case !oOK:
				fmt.Fprintf(a.stderr, "  %s: + %s = %s\n", name, k, shownSetting(k, nv))
			case !nOK:
				fmt.Fprintf(a.stderr, "  %s: - %s (was %s)\n", name, k, shownSetting(k, ov))
			case ov != nv:
				fmt.Fprintf(a.stderr, "  %s: %s %s → %s\n", name, k, shownSetting(k, ov), shownSetting(k, nv))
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
			fmt.Fprintf(a.stderr, "  - context %s\n", name)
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
	b.WriteString(`# coswitch config. Each context sets what one terminal points at; each part of a context is
# a plugin with its own keys. Uncomment what you need.
#
#   coswitch set              lists every key and what it changes
#   coswitch show NAME        prints what switching to a context would change
#   coswitch use NAME         switches this terminal
#
# A value can use another setting, ${kubernetes.namespace} (or ${namespace} when the short
# name is unique), the context's name, ${context}, or a variable, ${HOME}.

# Where ` + "`coswitch discover`" + ` looks for EKS clusters. Default: the region of each SSO session.
# discover:
#   regions: [eu-west-1]

contexts:
  # example:
  #   description: day to day            # shown in lists
  #   extends: other-context             # start from another context's settings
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
	return b.String()
}
