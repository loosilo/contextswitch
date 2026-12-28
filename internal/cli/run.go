package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) runCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "run context [key=value...] -- command [args...]",
		Short: "Run one command in a context, without switching this terminal",
		Long: `Run one command in your current folder. It gets the variables and secrets for
the named context on top of the environment from before coswitch switched this
terminal. When the named context has a folder and your current folder belongs
to another context, run says where the command will run on stderr.

A context with confirm: true asks why first, and so does a tool set to
production beside its name, as in terraform=live.`,
		Example:           "  coswitch run acme-dev -- npm test",
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			dash := cmd.ArgsLenAtDash()
			if dash < 1 || dash == len(args) {
				return fmt.Errorf("run needs a context, then -- and a command: coswitch run CONTEXT -- COMMAND\n`coswitch list` shows the contexts, `coswitch run --help` says more")
			}
			if err := a.load(); err != nil {
				return err
			}
			name, err := a.findContext(args[0])
			if err != nil {
				return err
			}
			set, order, err := a.parseAssignments(args[1:dash])
			if err != nil {
				return err
			}
			f := terminal.Frame{Context: name, Set: set}
			// It starts from none of what this terminal has, so every production value typed here is new to it.
			if f.Reason, err = a.askNamed(name, reason, nil, a.rawSettings(f), order); err != nil {
				return err
			}
			base := a.state.BaseLookup(a.lookup)
			id := "run-" + strconv.Itoa(os.Getpid())
			p, err := a.plan(f, base, id)
			a.sayNameNotes(f, err != nil)
			if err != nil {
				return err
			}
			// Before the sign-in and the files: a mistyped command must not start either.
			env := a.runEnv(p, base)
			command := args[dash]
			bin, ok := lookPath(command, env)
			switch {
			case !ok && strings.Contains(command, "/"):
				return fmt.Errorf("%s is not an executable file; if it is a script, `chmod +x %s` makes it one", command, shellWord(command))
			case !ok:
				return fmt.Errorf("context %s has no %s on its PATH; `coswitch show %s` lists what it puts there", name, command, shellWord(name))
			}
			if err := a.signIn(p.effect.Logins); err != nil {
				return err
			}
			if err := a.applyFiles(a.fileChanges(id, p.effect.Files)); err != nil {
				return err
			}
			defer func() {
				for _, file := range p.effect.Files {
					os.Remove(file.Path)
				}
			}()
			a.logHistory("run", f)
			for _, why := range a.cautions(p) {
				fmt.Fprintln(a.stderr, a.fit("coswitch: "+why))
			}
			if p.context.Folder != "" {
				a.warnRunFolder(name)
			}

			c := exec.Command(bin, args[dash+1:]...)
			c.Args[0] = command // what was typed, as a shell passes it
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			c.Env = append(env, "in_coswitch_run=1")
			if err := c.Run(); err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					return exitError(ee.ExitCode())
				}
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, for production (kept in history)")
	return cmd
}

func (a *app) warnRunFolder(name string) {
	dir, err := os.Getwd()
	if err != nil {
		return
	}
	if folder := a.otherContextFolder(dir, name); folder != "" {
		line := fmt.Sprintf("! %s. Running in %s with %s settings.", folder, a.short(dir), name)
		fmt.Fprintln(a.stderr, strings.Map(printable, line))
	}
}

// runEnv is the environment for a command run in a context: this terminal before coswitch, with
// the context's variables.
func (a *app) runEnv(p *plan, base func(string) (string, bool)) []string {
	// Every variable the terminal has, and every one coswitch changed or unset in it.
	names := map[string]bool{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		names[k] = true
	}
	for k := range a.state.Base {
		names[k] = true
	}
	env := map[string]string{}
	for k := range names {
		if strings.HasPrefix(k, "COSWITCH_") {
			continue
		}
		if v, ok := base(k); ok {
			env[k] = v
		}
	}
	for _, v := range p.effect.Vars {
		if v.Value == nil {
			delete(env, v.Name)
		} else {
			env[v.Name] = *v.Value
		}
	}
	env["PATH"] = terminal.PrependPath(env["PATH"], dirPaths(p.effect))
	var out []string
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// lookPath finds command as a shell with env would. exec.Command would look on coswitch's own
// PATH, which lacks the context's directories.
func lookPath(command string, env []string) (string, bool) {
	if strings.Contains(command, "/") {
		_, err := exec.LookPath(command)
		return command, err == nil
	}
	var path string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue // exec refuses a command found relative to the current directory
		}
		if bin, err := exec.LookPath(filepath.Join(dir, command)); err == nil {
			return bin, true
		}
	}
	return "", false
}
