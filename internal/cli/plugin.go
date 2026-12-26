package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) pluginDir() string { return filepath.Join(config.Dir(a.home), "plugins") }

func (a *app) pluginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "plugin",
		Aliases: []string{"plugins"},
		Short:   "List what a context can switch, and teach it a tool of your own",
		Long: `List the lanes a context can have. Each is a plugin: variables, git, docker, a
cloud account, a cluster, and any tool of your own.

A tool that reads a variable needs one command and no code:

  coswitch plugin new heroku --sets HEROKU_APP

Every context can then say ` + "`heroku: acme-staging`" + `, and heroku is shown, checked,
taken and put back like every other lane. It is a file of two lines in
~/.config/coswitch/plugins, to edit or to share.`,
		Example: "  coswitch plugin    # what a context can switch",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.listPlugins() },
	}
	cmd.AddCommand(&cobra.Command{Use: "ls", Aliases: []string{"list"}, Short: "List what a context can switch",
		Long: "List what a context can switch, the same as `coswitch plugin`.", Example: "  coswitch plugin ls", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return a.listPlugins() }}, a.pluginNewCmd())
	return cmd
}

func (a *app) listPlugins() error {
	var rows [][2]string
	said := map[string]bool{}
	for _, name := range a.laneNames() {
		_, of := a.lanePlugins(name)
		pl := a.reg.Get(of[0])
		if _, broken := pl.(*plugins.Broken); broken || said[name] {
			continue
		}
		said[name] = true
		about := pl.About()
		if a.reg.Part(pl).Each {
			about = a.reg.Key(a.leading(name)).Help
			about = strings.ToUpper(about[:1]) + about[1:]
		}
		if name == terminal.Variables {
			about = "Any environment variable, plain or kept in the system keychain"
		}
		if from := plugins.Source(pl); from != "" && !strings.Contains(about, from) {
			about += ", " + a.short(from)
		}
		rows = append(rows, [2]string{name, a.shortValue(about)})
	}
	width := 0
	for _, r := range rows {
		width = max(width, visible(r[0]))
	}
	for _, r := range rows {
		fmt.Fprintf(a.stdout, "%-*s  %s\n", width, r[0], r[1])
	}
	for _, err := range a.reg.Problems {
		fmt.Fprintln(a.stderr, "not read: "+a.shortValue(err.Error()))
	}
	fmt.Fprintln(a.stderr, a.dim("\nAdd a tool of your own: coswitch plugin new NAME --sets VARIABLE"))
	if len(a.reg.Problems) > 0 {
		return exitError(1)
	}
	return nil
}

var pluginName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func (a *app) pluginNewCmd() *cobra.Command {
	var sets []string
	var about string
	var script bool
	cmd := &cobra.Command{
		Use:   "new NAME",
		Short: "Teach contexts a tool of your own",
		Long: `Write a plugin into ~/.config/coswitch/plugins.

With --sets, name the variables the tool reads; no code is needed. With
--script, start from a small shell program instead, for a tool whose variables
have to be worked out. Either sets variables only, so back and off undo it.`,
		Example: "  coswitch plugin new heroku --sets HEROKU_APP",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			if !pluginName.MatchString(name) {
				return fmt.Errorf("%q cannot be a plugin's name; use lower-case letters, digits and -, as in heroku", name)
			}
			if err := plugins.CheckName(name); err != nil {
				return fmt.Errorf("%w; choose another name", err)
			}
			if from := a.reg.UserSource(name); from != "" {
				return fmt.Errorf("there is a %s lane already; `coswitch plugin` lists them", a.reg.NamedLane(name))
			}
			if _, of := a.lanePlugins(name); a.reg.Get(name) != nil || len(of) > 0 && a.reg.NamedLane(name) == name {
				return fmt.Errorf("there is a %s lane already; `coswitch plugin` lists them", name)
			}
			if script == (len(sets) > 0) {
				return errors.New("say which variables the tool reads, as in `coswitch plugin new " + name + " --sets VARIABLE`\nor start from a small shell program with --script")
			}
			if err := os.MkdirAll(a.pluginDir(), 0o700); err != nil {
				return err
			}
			path := filepath.Join(a.pluginDir(), name)
			var err error
			if script {
				err = plugins.WriteScript(path, name)
			} else {
				path += ".yaml"
				if about == "" {
					about = "What " + name + " works on"
				}
				err = plugins.WriteTool(path, about, sets)
			}
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("%s is there already", a.short(path))
			}
			if err != nil {
				return err
			}
			lane, setting := a.reg.NamedLane(name), name
			if lane != name {
				setting += ".name"
			}
			fmt.Fprintf(a.stderr, "Wrote %s\nA context can now have it:\n\n  my-context:\n    %s: VALUE\n\nOr try it in this terminal: coswitch lane %s VALUE\n", a.short(path), setting, lane)
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&sets, "sets", nil, "the variable the tool reads; repeat it for more")
	cmd.Flags().StringVar(&about, "about", "", "one line on what the tool is, for the lists")
	cmd.Flags().BoolVar(&script, "script", false, "start from a shell program instead")
	return cmd
}
