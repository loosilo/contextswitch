// Package cli is coswitch's commands, one file per group: switch.go (use, set, reset, back, off,
// save), show.go (show, list, history), run.go, edit.go, secret.go, discover.go, panel.go.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// version is set to the release tag at build time.
var version = "dev"

// app is what every command works with.
type app struct {
	home   string
	cfg    *config.Config
	reg    *plugins.Registry
	state  *terminal.State
	world  plugins.World
	stderr io.Writer // what people read
	stdout io.Writer // data: --json, lists for scripts
	lookup func(string) (string, bool)
	color  bool
	width  int // columns of the terminal people read; 0 when it is not one
}

func newApp() (*app, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	a := &app{home: home, stderr: os.Stderr, stdout: os.Stdout, lookup: os.LookupEnv}
	a.color = term.IsTerminal(int(os.Stderr.Fd())) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
	if w, _, err := term.GetSize(int(os.Stderr.Fd())); err == nil {
		a.width = w
	}
	confDir := config.Dir(home)
	a.world = plugins.World{
		Home:     home,
		ConfDir:  confDir,
		StateDir: stateDir(home),
		Secrets: func() (plugins.SecretStore, error) {
			s, err := secret.Open()
			return s, err
		},
	}
	a.reg = plugins.NewRegistry(plugins.FindExternal(filepath.Join(confDir, "plugins")))
	a.state = terminal.Load(os.Getenv)
	return a, nil
}

func stateDir(home string) string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "coswitch")
	}
	return filepath.Join(home, ".local", "state", "coswitch")
}

// load reads the config and checks every key against the plugins.
func (a *app) load() error {
	if a.cfg != nil {
		return nil
	}
	cfg, err := config.Load(config.DefaultPath(a.home))
	if err != nil {
		return errors.New(a.shortValue(err.Error()))
	}
	if err := a.check(cfg); err != nil {
		return err
	}
	a.cfg = cfg
	return nil
}

func (a *app) check(cfg *config.Config) error {
	for _, name := range cfg.Order {
		ctx := cfg.Contexts[name]
		for key := range ctx.Settings {
			if full, err := a.reg.Resolve(key); err != nil || full != key {
				if err == nil {
					err = fmt.Errorf("write it as %s", full)
				}
				return fmt.Errorf("%s:%d: %s: %v", a.short(cfg.Path), ctx.Lines[key], name, err)
			}
		}
	}
	return nil
}

// short shows a path with ~ for the home directory.
func (a *app) short(p string) string {
	if rest, ok := strings.CutPrefix(p, a.home+"/"); ok {
		return "~/" + rest
	}
	return p
}

// Main runs coswitch and returns its exit status.
func Main(args []string) int {
	a, err := newApp()
	if err == nil {
		root := a.commands()
		root.SetArgs(args)
		err = root.Execute()
	}
	var exit exitError
	switch {
	case errors.As(err, &exit):
		return int(exit)
	case err != nil:
		fmt.Fprintln(os.Stderr, "coswitch: "+err.Error())
		return 1
	}
	return 0
}

// exitError ends coswitch with a status, after the command has said why.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func releaseVersion(linked string, info *debug.BuildInfo) string {
	if linked != "dev" {
		return linked
	}
	if info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func (a *app) commands() *cobra.Command {
	info, _ := debug.ReadBuildInfo()
	root := &cobra.Command{
		Use:     "coswitch",
		Version: releaseVersion(version, info),
		Short:   "Switch what one terminal points at: AWS profile, Kubernetes context and namespace, language versions, variables and secrets",
		Long: `coswitch switches what one terminal points at (AWS profile, Kubernetes context and namespace,
language versions, git identity, Docker context, variables and secrets) from named contexts in
~/.config/coswitch/config.yaml. It changes this terminal only, never on cd, and prints every
variable and file it changes.

Run coswitch alone to open the panel.`,
		Example: `  coswitch use acme-dev              # switch this terminal to a context
  coswitch set namespace=payments    # change one setting, in this terminal only
  coswitch show acme-prod            # what switching would change, without switching
  coswitch back                      # undo the last switch or change
  coswitch off                       # put every variable back as it was`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if isTerminal() {
				return a.panel()
			}
			return a.showTerminal(false, false)
		},
	}
	root.SetOut(a.stdout)
	root.SetVersionTemplate("coswitch {{.Version}}\n")
	root.CompletionOptions.HiddenDefaultCmd = true
	cobra.EnableCommandSorting = false
	root.AddGroup(&cobra.Group{ID: "switch", Title: "Change this terminal:"},
		&cobra.Group{ID: "see", Title: "See:"}, &cobra.Group{ID: "config", Title: "Set up:"})
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("switch", a.useCmd(), a.setCmd(), a.resetCmd(), a.saveCmd(), a.backCmd(), a.offCmd(), a.runCmd())
	add("see", a.showCmd(), a.listCmd(), a.historyCmd())
	add("config", a.editCmd(), a.discoverCmd(), a.secretCmd(), a.initCmd(), a.completionCmd(root))
	return root
}

func isTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

func (a *app) initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init zsh|bash",
		Short: "Print the shell function coswitch needs, for your ~/.zshrc or ~/.bashrc",
		Long: `Print the shell function coswitch needs. A program cannot change the variables of the shell
that started it, so coswitch runs through a small function that applies what it prints on file
descriptor 3. It also switches back a context that has expired, before each prompt. Nothing
runs on cd.

Add one line to ~/.zshrc (or ~/.bashrc) and open a new terminal:

  eval "$(coswitch init zsh)"`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"zsh", "bash"},
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := terminal.Init(args[0])
			if err != nil {
				return err
			}
			fmt.Fprint(a.stdout, code)
			return nil
		},
	}
}

func (a *app) completionCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "completion zsh|bash",
		Short: "Print shell completions",
		Long: `Print shell completions. For zsh, add to ~/.zshrc after compinit:

  source <(coswitch completion zsh)`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"zsh", "bash"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == "zsh" {
				return root.GenZshCompletion(a.stdout)
			}
			if args[0] == "bash" {
				return root.GenBashCompletionV2(a.stdout, true)
			}
			return fmt.Errorf("completions are for zsh and bash, not %q", args[0])
		},
	}
}

// needShell is the error for a command that changes the terminal run without the shell function.
func needShell(cmd string) error {
	shell := filepath.Base(os.Getenv("SHELL"))
	if shell != "bash" {
		shell = "zsh"
	}
	return fmt.Errorf("%s changes this shell's variables, so it runs through coswitch's shell function.\n"+
		"Add this line to ~/.%src, then open a new terminal:\n  eval \"$(coswitch init %s)\"", cmd, shell, shell)
}

// shellCode is where the shell function reads code from, or nil when coswitch was run without it.
func shellCode() *os.File {
	if os.Getenv("COSWITCH_SHELL") == "" {
		return nil
	}
	return os.NewFile(3, "shell")
}
