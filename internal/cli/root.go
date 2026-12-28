// Package cli is coswitch's commands: switch.go (use, set, reset, save, back, off), lanes.go (lane,
// take), show.go (show, list), diff.go, history.go, run.go, edit.go, plugin.go, secret.go, init.go,
// doctor.go and discover.go. parts.go is how the commands and the screen see a plugin, whichever it is;
// part_aws.go and part_kubernetes.go are what only those two know. here.go is the screen, Here, and
// here_edit.go its form. plan.go works out what a context changes, transition.go moves the terminal
// there, terminal_files.go writes and removes the terminal's files, and print.go says what changed.
package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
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
	openSecrets func() (secret.Store, error)

	home    string
	cfg     *config.Config
	reg     *plugins.Registry
	stopped map[string]error // contexts with settings of a plugin whose name coswitch has taken
	state   *terminal.State
	before  *terminal.State // as the command found it
	next    *terminal.Frame // of a preview: the frame it says the terminal would have
	world   plugins.World
	stderr  io.Writer // what people read
	stdout  io.Writer // data: --json, lists for scripts
	lookup  func(string) (string, bool)
	color   bool
	width   int // columns of the terminal people read; 0 when it is not one

	// Tests stand in for these; unset, they are asked of the machine.
	interactive func() bool // somebody is at a terminal to answer
	goos        string
}

func newApp() (*app, error) {
	plugins.EnterCall()
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	a := &app{home: home, stderr: hiding{os.Stderr}, stdout: hiding{os.Stdout}, lookup: os.LookupEnv}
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
	a.reg = plugins.NewRegistry(plugins.FindUser(filepath.Join(confDir, "plugins")))
	a.nameParts()
	a.state, a.before = terminal.Load(os.Getenv), terminal.Load(os.Getenv)
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		plugins.Seen(name, value)
	}
	see(a.state.Set)
	return a, nil
}

// nameParts tells the config which names of a context are whose.
func (a *app) nameParts() {
	config.Short, config.Section, config.Unknown = a.reg.Short, a.reg.Section, a.unknownPart
	config.UserSource = a.reg.UserSource
	config.Replaced = a.reg.Replaced
}

// unknownPart says what to do about a name in a context that no plugin has, "" for one that is there.
func (a *app) unknownPart(name string) string {
	if a.reg.Get(name) != nil {
		return ""
	}
	if key := a.reg.Key("versions." + name); key.Example != "" {
		return fmt.Sprintf("%s takes a version, like `%s: %s`", name, name, key.Example)
	}
	said := name + " is not a lane coswitch knows"
	if near := plugins.Closest(name, a.laneNames()); near != "" {
		said += "; did you mean " + near + "?"
	}
	if pluginName.MatchString(name) {
		said += "\nif it is a tool, `coswitch plugin new " + name + " --sets VARIABLE` adds it"
	}
	return said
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
		return errors.New(a.shortValue(err.Error()) + "\nrun `coswitch edit` to fix it")
	}
	if err := a.check(cfg); err != nil {
		return err
	}
	a.cfg = cfg
	seeContexts(cfg)
	return nil
}

func (a *app) sayNameNotes(f terminal.Frame, failed bool) {
	if a.cfg == nil || len(a.cfg.Notes) == 0 {
		return
	}
	from := map[string]bool{}
	for _, name := range slices.AppendSeq([]string{f.Context}, maps.Values(f.Lanes)) {
		for ctx := a.cfg.Contexts[name]; ctx != nil && !from[ctx.Name]; ctx = a.cfg.Contexts[ctx.Extends] {
			from[ctx.Name] = true
		}
	}
	for _, note := range a.cfg.Notes {
		if from[note.Context] {
			fmt.Fprintln(a.stderr, "coswitch: "+a.shortValue(note.Text))
			if failed {
				fmt.Fprintln(a.stderr, note.Hint)
			}
		}
	}
}

func (a *app) check(cfg *config.Config) error {
	a.stopped = map[string]error{}
	for _, name := range cfg.Order {
		ctx := cfg.Contexts[name]
		for key := range ctx.Settings {
			if full, err := a.reg.Resolve(key); err != nil || full != key {
				plugin, _, _ := strings.Cut(key, ".")
				if a.unknownPart(plugin) != "" {
					err = errors.New(a.unknownPart(plugin))
				}
				for _, p := range a.reg.Problems { // a plugin of theirs whose name coswitch has taken since
					if name, _, _ := strings.Cut(filepath.Base(p.Path), "."); err != nil && p.Rename && a.reg.Plugin(name) == plugin {
						a.stopped[ctx.Name] = fmt.Errorf("%s:%d: %s: %w\nyour plugin %s is not read: %s, and its name in the contexts that use it", a.short(cfg.Path), ctx.Lines[key], ctx.Name, err, a.short(p.Path), strings.TrimPrefix(p.Err.Error(), "a context has "))
					}
				}
				if a.stopped[ctx.Name] != nil { // the other contexts go on
					break
				}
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
	if p == a.home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, a.home+"/"); ok {
		return "~/" + rest
	}
	return p
}

// Main runs coswitch and returns its exit status.
func Main(args []string) int {
	groupHoldProbe(args)
	if len(args) > 0 && (args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd) {
		plugins.OnlyRead() // a Tab starts nothing (complete.go)
	}
	a, err := newApp()
	for _, arg := range args {
		if name, value, ok := strings.Cut(arg, "="); ok {
			plugins.Seen(name, value)
		}
	}
	if err == nil {
		root := a.commands()
		root.SetArgs(args)
		err = root.Execute()
		for _, why := range a.reg.Stopped() { // it slows every command, those that need nothing of it too
			if err == nil || !strings.Contains(err.Error(), why.Error()) {
				fmt.Fprintln(a.stderr, "coswitch: "+a.shortValue(why.Error()))
			}
		}
	}
	var exit exitError
	switch {
	case errors.As(err, &exit):
		return int(exit)
	case err != nil:
		message := err.Error()
		if a != nil {
			message = a.redact(message, args)
		}
		fmt.Fprintln(hiding{os.Stderr}, "coswitch: "+message)
		return 1
	}
	return 0
}

// hiding is where coswitch writes for a person to read: whatever got this far with an address's password in
// it loses it here. What the shell runs, and what another program is given, never goes through it.
type hiding struct{ to io.Writer }

func (h hiding) Write(b []byte) (int, error) {
	if _, err := io.WriteString(h.to, plugins.HideInText(string(b))); err != nil {
		return 0, err
	}
	return len(b), nil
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
		Short:   "Switch everything a terminal needs at once: variables, secrets, git, tools, clouds, clusters",
		Long: `coswitch switches a terminal between named contexts. A context is everything one
piece of work needs, in lanes: variables, secrets, a git identity, language
versions, and the workspace, account or cluster each of your tools works on. A
tool it does not know takes one line to add. It changes this terminal only,
never on cd, and says what it changed.

Run coswitch new in a folder you work in to name it and switch to it.
Run coswitch alone to open Here: what this terminal has, checked as it is now,
and the contexts to switch to. In Here, l switches one lane alone, s saves what
you changed as a new context, and ? lists the keys.

Exit codes: 0 success, 1 failure, 2 cancelled, 4 sign-in needed.
Once its command starts, run returns that command's exit code.`,
		Example:       "  coswitch    # open Here, the screen of this terminal and your contexts",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if isTerminal() {
				return a.here("")
			}
			return a.showTerminal(false, false)
		},
	}
	root.SetOut(a.stdout)
	root.SetErr(a.stderr)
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
	add("switch", a.useCmd(), a.laneCmd(), a.takeCmd(), a.setCmd(), a.resetCmd(), a.saveCmd(), a.backCmd(), a.offCmd(), a.runCmd())
	add("see", a.showCmd(), a.listCmd(), a.diffCmd(), a.historyCmd(), a.doctorCmd())
	add("config", a.newCmd(), a.folderCmd(), a.editCmd(), a.secretCmd(), a.pluginCmd(), a.discoverCmd(), a.holdCmd(), a.initCmd(), a.completionCmd(root))
	root.SetHelpCommand(a.helpCmd(root))
	root.SetHelpCommandGroupID("see")
	plainUsageErrors(root)
	unknown := root.Args
	root.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 && a.load() == nil && a.cfg.Contexts[args[0]] != nil {
			return fmt.Errorf("%s is a context; `coswitch use %s` switches to it", args[0], shellWord(args[0]))
		}
		return unknown(cmd, args)
	}
	return root
}

// helpCmd is cobra's help command with its own words.
func (a *app) helpCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			var out []string
			if target, rest, err := root.Find(args); err == nil && len(rest) == 0 {
				for _, c := range target.Commands() {
					if c.IsAvailableCommand() {
						out = append(out, c.Name()+"\t"+c.Short)
					}
				}
			}
			return out, cobra.ShellCompDirectiveNoFileComp
		},
		Use:     "help [command]",
		Short:   "Show help for a command",
		Long:    "Show the help of a command, the same as `coswitch COMMAND --help`.",
		Example: "  coswitch help use",
		RunE: func(cmd *cobra.Command, args []string) error {
			target, rest, err := root.Find(args)
			if err != nil || target == nil || len(rest) > 0 {
				// Not an error, as help never was: say what is not there, then show what is.
				if target == nil {
					target, rest = root, args
				}
				cmd.PrintErrln("coswitch: " + a.redact(unknownUnder(target, rest, strings.Join(args, " ")).Error(), args))
			}
			target.InitDefaultHelpFlag()
			return target.Help()
		},
	}
}

func unknownCommand(root *cobra.Command, typed string) error {
	return unknownUnder(root, []string{typed}, typed)
}

// unknownUnder says that typed is no command, naming the one near rest among parent's own.
func unknownUnder(parent *cobra.Command, rest []string, typed string) error {
	var names []string
	for _, c := range parent.Commands() {
		if c.IsAvailableCommand() {
			names = append(names, c.Name())
		}
	}
	if len(rest) > 0 {
		if near := plugins.Closest(rest[0], names); near != "" {
			return fmt.Errorf("unknown command %q; did you mean `%s %s`?\n`coswitch --help` lists the commands", typed, parent.CommandPath(), near)
		}
	}
	return fmt.Errorf("unknown command %q\n`coswitch --help` lists the commands", typed)
}

// plainUsageErrors makes a wrong flag or a wrong number of arguments say what the command takes,
// and where to read more.
func plainUsageErrors(root *cobra.Command) {
	root.Args = func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknownCommand(root, args[0])
		}
		return nil
	}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return fmt.Errorf("%v\n`%s --help` lists the flags", err, cmd.CommandPath())
	})
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, c := range cmd.Commands() {
			walk(c)
			check := c.Args
			if check == nil {
				continue
			}
			c.Args = func(cmd *cobra.Command, args []string) error {
				err := check(cmd, args)
				if err == nil || cmd.Name() == "lane" { // lane names what is missing itself
					return err
				}
				usage := strings.TrimSuffix(cmd.UseLine(), " [flags]")
				return fmt.Errorf("wrong number of arguments; it is `%s`\n`%s --help` says more", usage, cmd.CommandPath())
			}
		}
	}
	walk(root)
}

func isTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

func (a *app) completionCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "completion zsh|bash",
		Short: "Print shell completions",
		Long: `Tab already completes coswitch in a terminal that has the line of coswitch init:
there is nothing to add. This prints the completion scripts of zsh and bash, for
a set-up of your own, which then takes the place of coswitch's.

For zsh, after compinit:

  source <(coswitch completion zsh)`,
		Example:   "  coswitch completion zsh",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"zsh", "bash"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == "zsh" {
				return root.GenZshCompletion(a.stdout)
			}
			if args[0] == "bash" {
				return root.GenBashCompletionV2(a.stdout, true)
			}
			return fmt.Errorf("completions are for zsh and bash, not %q; run `coswitch completion zsh`", args[0])
		},
	}
}

// needShell is the error for a command that changes the terminal run without the shell function.
// The next step depends on the shell file: a terminal opened before `coswitch init` has not read
// its line yet, and adding that line a second time by hand would put it there twice. A script never
// reads it: run is what works there.
func (a *app) needShell() error {
	if err := plugins.CannotSwitch(); err != nil {
		return err
	}
	return fmt.Errorf("%w\nin a script, use `coswitch run CONTEXT -- COMMAND`: it needs no shell function", a.loadShell())
}

// loadShell says how this terminal gets the shell function.
func (a *app) loadShell() error {
	msg := "this terminal has not loaded coswitch's shell function\n"
	shell, err := shellName()
	if err != nil {
		return errors.New(msg + shellHint(err).Error())
	}
	rc := a.rcPath(shell)
	raw, err := os.ReadFile(rc)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("%scannot read %s: %v; coswitch doctor checks the rest", msg, a.short(rc), err)
	}
	if present, _ := initLineCounts(raw, shell, a.home); present > 0 {
		// macOS Terminal starts bash as a login shell, which reads another file than ~/.bashrc:
		// a new terminal would never load the function, and coswitch doctor knows the repair.
		if shell == "bash" && !a.bashSourcesRC() {
			return fmt.Errorf("%s%s has coswitch's line, but %s does not load it\nrun `coswitch doctor` for the repair, then open a new terminal",
				msg, a.short(rc), a.short(a.bashLoginPath()))
		}
		return fmt.Errorf("%s%s already has coswitch's line: open a new terminal", msg, a.short(rc))
	}
	return fmt.Errorf("%s%s has no coswitch line: run `coswitch init`, then open a new terminal", msg, a.short(rc))
}

// inShell says whether coswitch runs through its shell function. What a plugin calls does not, though it
// inherits the variable.
func inShell() bool { return os.Getenv("COSWITCH_SHELL") != "" && plugins.CannotSwitch() == nil }

// shellCode is where the shell function reads code from, or nil when coswitch was run without it.
func shellCode() *os.File {
	if !inShell() {
		return nil
	}
	return os.NewFile(3, "shell")
}
