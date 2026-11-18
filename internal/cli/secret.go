package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) secretCmd() *cobra.Command {
	var context string
	cmd := &cobra.Command{
		Use:   "secret",
		Short: "Keep variables' values in the macOS Keychain or Secret Service, not in files",
		Long: `Keep secret values in the macOS Keychain (the Secret Service on Linux). The config names the
item only, under secrets:, and the value reaches a terminal on use and set, or one command
with run.

  secrets:
    DB_PASSWORD: acme-dev/DB_PASSWORD     # variable: keychain item`,
	}
	cmd.PersistentFlags().StringVarP(&context, "context", "c", "", "the context to change (default: this terminal's)")

	set := &cobra.Command{
		Use:   "set NAME",
		Short: "Store a secret and add it to a context",
		Long: `Ask for a value without echo (or read it from stdin), store it as the item CONTEXT/NAME, and
add secrets.NAME to the context. If the context already names an item for NAME, that item
gets the new value.`,
		Example: "  coswitch secret set DB_PASSWORD\n  op read op://dev/db/password | coswitch secret set DB_PASSWORD -c acme-dev",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if !plugins.IsVariable(name) {
				return fmt.Errorf("%s is not a variable name; use UPPER_CASE, like DB_PASSWORD", name)
			}
			ctx, store, err := a.secretTarget(context)
			if err != nil {
				return err
			}
			value, err := readSecret(fmt.Sprintf("Value for %s in %s (not shown): ", name, ctx))
			if err != nil {
				return err
			}
			return a.storeSecrets(ctx, store, [][2]string{{name, value}})
		},
	}

	imp := &cobra.Command{
		Use:   "import FILE",
		Short: "Move every value of a .env file into the keychain",
		Long:  "Store each NAME=value line of a .env file as a secret of the context. The file is not changed: delete it once you have checked the result.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, store, err := a.secretTarget(context)
			if err != nil {
				return err
			}
			pairs, err := readDotenv(args[0])
			if err != nil {
				return err
			}
			if err := a.storeSecrets(ctx, store, pairs); err != nil {
				return err
			}
			fmt.Fprintf(a.stderr, "%s still has the values in plain text; delete it when you are done: rm %s\n", args[0], args[0])
			return nil
		},
	}

	rm := &cobra.Command{
		Use:   "rm NAME",
		Short: "Delete a secret from the keychain and from the context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, store, err := a.secretTarget(context)
			if err != nil {
				return err
			}
			key := "secrets." + args[0]
			item := a.cfg.Contexts[ctx].Settings[key]
			if item == "" {
				return fmt.Errorf("context %s has no secret %s", ctx, args[0])
			}
			// The config first: it must never name an item that is gone.
			a.cfg.Unset(ctx, key)
			if err := a.cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintf(a.stderr, "Removed %s from %s in %s.\n", key, ctx, a.short(a.cfg.Path))
			switch err := store.Delete(item); {
			case errors.Is(err, secret.ErrNotFound):
				fmt.Fprintf(a.stderr, "No item %s in the %s; nothing to delete.\n", item, store.Where())
			case err != nil:
				return fmt.Errorf("could not delete %s from the %s: %v\n%s is still in the %s; remove it with `%s`",
					item, store.Where(), err, item, store.Where(), store.DeleteCommand(item))
			default:
				fmt.Fprintf(a.stderr, "Deleted %s from the %s.\n", item, store.Where())
			}
			return nil
		},
	}

	ls := &cobra.Command{
		Use:   "ls",
		Short: "List the secrets each context names, and whether the keychain has them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			store, err := secret.Open()
			if err != nil {
				return err
			}
			var rows [][2]string
			for _, name := range a.cfg.Order {
				for _, k := range sortedKeys(a.cfg.Contexts[name].Settings) {
					v, ok := strings.CutPrefix(k, "secrets.")
					if !ok {
						continue
					}
					item := a.cfg.Contexts[name].Settings[k]
					state := "✓ in the " + store.Where()
					if _, err := store.Get(item); err != nil {
						state = "✗ " + err.Error()
					}
					rows = append(rows, [2]string{fmt.Sprintf("%-16s %-20s %s", name, v, item), state})
				}
			}
			if len(rows) == 0 {
				target := a.state.Context
				if a.cfg.Contexts[target] == nil {
					target = ""
					if len(a.cfg.Order) > 0 {
						target = a.cfg.Order[0]
					}
				}
				if target == "" {
					fmt.Fprintln(a.stderr, "No context has secrets. Create a context before adding one.")
				} else {
					fmt.Fprintf(a.stderr, "No context has secrets. Add one with `coswitch secret set NAME --context %s`.\n", terminal.Quote(target))
				}
				return nil
			}
			a.columns(rows)
			return nil
		},
	}
	cmd.AddCommand(set, imp, rm, ls)
	return cmd
}

func (a *app) secretTarget(context string) (string, secret.Store, error) {
	if err := a.load(); err != nil {
		return "", nil, err
	}
	if context == "" {
		context = a.state.Context
	}
	if context == "" {
		return "", nil, fmt.Errorf("this terminal has no context; say which with --context NAME")
	}
	name, err := a.findContext(context)
	if err != nil {
		return "", nil, err
	}
	store, err := secret.Open()
	return name, store, err
}

// storeSecrets writes each value to the keychain before the config names it, so the config never
// points at an item that is not there.
func (a *app) storeSecrets(ctx string, store secret.Store, pairs [][2]string) error {
	for _, kv := range pairs {
		key := "secrets." + kv[0]
		item := a.cfg.Contexts[ctx].Settings[key]
		if item == "" {
			item = ctx + "/" + kv[0]
		}
		if err := store.Set(item, kv[1]); err != nil {
			return fmt.Errorf("could not store %s: %v; nothing was changed for it", item, err)
		}
		fmt.Fprintf(a.stderr, "Stored %s in the %s.\n", item, store.Where())
		if a.cfg.Contexts[ctx].Settings[key] == "" {
			a.cfg.Set(ctx, key, item)
			fmt.Fprintf(a.stderr, "Added %s: %s to %s in %s.\n", key, item, ctx, a.short(a.cfg.Path))
		}
	}
	if err := a.cfg.Save(); err != nil {
		return fmt.Errorf("the keychain has the values, but %s could not be saved: %v", a.short(a.cfg.Path), err)
	}
	if ctx == a.state.Context {
		fmt.Fprintf(a.stderr, "This terminal gets them on the next `coswitch use %s`.\n", terminal.Quote(ctx))
	}
	return nil
}

func readSecret(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if len(b) == 0 {
			return "", fmt.Errorf("no value given; nothing was stored")
		}
		return string(b), nil
	}
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// readDotenv reads NAME=value lines, with optional export and quotes.
func readDotenv(path string) ([][2]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out [][2]string
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || !plugins.IsVariable(k) {
			return nil, fmt.Errorf("%s:%d: not NAME=value", path, n)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out = append(out, [2]string{k, v})
	}
	return out, sc.Err()
}
