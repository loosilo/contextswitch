package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) runCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "run context [key=value...] -- command [args...]",
		Short: "Run one command in a context, without switching this terminal",
		Long: `Run one command in a context. The command starts from this terminal as it was
before coswitch, with the context's variables and secrets; the terminal itself
is not changed.`,
		Example:           "  coswitch run acme-dev -- kubectl get pods",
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
			set, _, err := a.parseAssignments(args[1:dash])
			if err != nil {
				return err
			}
			f := terminal.Frame{Context: name, Set: set}
			if f.Reason, err = a.askReason(name, reason); err != nil {
				return err
			}
			base := a.state.BaseLookup(a.lookup)
			id := "run-" + strconv.Itoa(os.Getpid())
			p, err := a.plan(f, base, id)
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

			c := exec.Command(bin, args[dash+1:]...)
			c.Args[0] = command // what was typed, as a shell passes it
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			c.Env = env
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
	cmd.Flags().StringVar(&reason, "reason", "", "why, for a context with confirm: true (kept in history)")
	return cmd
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
	env["PATH"] = terminal.PrependPath(env["PATH"], dirs(p.effect))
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

type historyEntry struct {
	At       time.Time         `json:"at"`
	Command  string            `json:"command"`
	Context  string            `json:"context,omitempty"`
	Set      map[string]string `json:"set,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	Terminal string            `json:"terminal"`
}

func (a *app) historyPath() string { return filepath.Join(a.world.StateDir, "history.jsonl") }

func (a *app) logHistory(command string, f terminal.Frame) {
	set := map[string]string{}
	for k, v := range f.Set {
		set[k] = shownSetting(k, v)
	}
	b, _ := json.Marshal(historyEntry{time.Now(), command, f.Context, set, f.Reason, terminalID()})
	_ = os.MkdirAll(a.world.StateDir, 0o700)
	if file, err := os.OpenFile(a.historyPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.Write(append(b, '\n'))
		file.Close()
	}
}

func (a *app) historyCmd() *cobra.Command {
	var asJSON bool
	var n int
	cmd := &cobra.Command{
		Use:     "history",
		Short:   "Show past switches and runs, with the reasons given",
		Example: "  coswitch history -n 5    # the last five",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			file, err := os.Open(a.historyPath())
			if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(a.stderr, "No switches yet.")
				return nil
			}
			if err != nil {
				return err
			}
			defer file.Close()
			var all []historyEntry
			sc := bufio.NewScanner(file)
			for sc.Scan() {
				var e historyEntry
				if json.Unmarshal(sc.Bytes(), &e) == nil {
					all = append(all, e)
				}
			}
			if len(all) > n {
				all = all[len(all)-n:]
			}
			if asJSON {
				return a.json(all)
			}
			for _, e := range all {
				line := fmt.Sprintf("%s  %-4s %s", e.At.Format("Jan 02 15:04"), e.Command, e.Context)
				for _, k := range sortedKeys(e.Set) {
					line += " " + k + "=" + e.Set[k]
				}
				if e.Reason != "" {
					line += "  reason: " + e.Reason
				}
				fmt.Fprintln(a.stdout, line)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON on stdout")
	cmd.Flags().IntVarP(&n, "number", "n", 20, "how many to show")
	return cmd
}
