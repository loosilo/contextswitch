package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) secretCmd() *cobra.Command {
	var context string
	var yes bool
	cmd := &cobra.Command{
		Use:   "secret",
		Short: "Keep secret values in the system keychain, not in files",
		Long: `Keep secret values in the macOS Keychain (the Secret Service on Linux). The
config names the item only, under secrets:, and the value reaches a terminal on
use and set, or one command with run.

  secrets:
    DB_PASSWORD: acme-dev/DB_PASSWORD     # variable: keychain item`,
		Example: "  coswitch secret ls",
	}
	cmd.PersistentFlags().StringVarP(&context, "context", "c", "", "the context to change (default: this terminal's)")
	_ = cmd.RegisterFlagCompletionFunc("context", a.completeContextFlag) // it fails only for a flag that is not there

	set := &cobra.Command{
		Use:   "set NAME",
		Short: "Store a secret and add it to a context",
		Long: `Ask for a value without echo (or read it from stdin), store it as the item
CONTEXT/NAME, and add secrets.NAME to the context. If the context already names
an item for NAME, that item gets the new value.`,
		Example:           "  coswitch secret set DB_PASSWORD -c acme-dev",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeSecret(&context),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if typed, _, ok := strings.Cut(name, "="); ok {
				if !plugins.IsVariable(typed) {
					typed = "NAME"
				}
				repair := "coswitch secret set " + typed
				if context != "" {
					repair += " --context " + shellWord(context)
				}
				return fmt.Errorf("secret set takes the name only, and asks for the value\nrun `%s`", repair)
			}
			if !plugins.IsVariable(name) {
				// Not quoted: what was typed here may be the secret itself.
				return errors.New("that is not a variable name; use UPPER_CASE, like DB_PASSWORD")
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
		Short: "Make or fill a context from a .env file",
		Long: `Read the NAME=value lines of a .env file into a context, which is made if there
is none of that name. A value that may be a secret goes to the keychain, the
rest are written in the config. Import only adds: what the context already has
stays, and it names what the file says otherwise. Without -c, this terminal's
context. The .env file is not changed.`,
		Example: "  coswitch secret import .env -c acme-dev",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.importEnv(args[0], context)
		},
	}

	rm := &cobra.Command{
		Use:               "rm NAME",
		Short:             "Delete a secret from the keychain and from the context",
		Example:           "  coswitch secret rm DB_PASSWORD -c acme-dev",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeSecret(&context),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, store, err := a.secretTarget(context)
			if err != nil {
				return err
			}
			key := "secrets." + args[0]
			written := a.cfg.Contexts[ctx].Settings[key]
			if written == "" {
				return fmt.Errorf("context %s has no secret %s; `coswitch secret ls` lists them", ctx, args[0])
			}
			// Worked out while the setting is still there to read.
			item, err := a.itemName(ctx, key, written)
			if err != nil {
				return fmt.Errorf("nothing was removed: %w", err)
			}
			// The config first: it must never name an item that is gone.
			a.cfg.Unset(ctx, key)
			if err := a.cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintf(a.stderr, "Removed %s from %s in %s.\n", key, ctx, a.short(a.cfg.Path))
			// A ${...} can come to the item another context reads. One written out is deleted all the same.
			if strings.Contains(written, "${") {
				a.cfg = nil // read it back, as saved
				var read map[string]string
				err := a.load()
				if err == nil {
					read, err = a.readers()
				}
				if err != nil {
					return fmt.Errorf("%s is still in the %s, as it is not known whether another context reads it: %w\nto delete it all the same: `%s`",
						item, store.Where(), err, store.DeleteCommand(item))
				}
				if other := read[item]; other != "" {
					fmt.Fprintf(a.stderr, "Kept %s in the %s: %s reads it too.\n", item, store.Where(), other)
					return nil
				}
			}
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
		Use:     "ls",
		Short:   "List each context's secrets, and whether the keychain has them",
		Example: "  coswitch secret ls",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			store, err := a.secretStore()
			if err != nil {
				return a.secretError(err)
			}
			var rows [][4]string // mark, context, variable, item
			var problems []string
			for _, name := range a.cfg.Order {
				for _, k := range sortedKeys(a.cfg.Contexts[name].Settings) {
					v, ok := strings.CutPrefix(k, "secrets.")
					if !ok {
						continue
					}
					written := a.cfg.Contexts[name].Settings[k]
					mark := "✓"
					item, err := a.itemName(name, k, written)
					if err != nil {
						item = written
					} else {
						_, err = store.Get(item)
					}
					if err != nil {
						mark = "✗"
						problems = append(problems, fmt.Sprintf("✗ %s: %v", item, err))
					}
					rows = append(rows, [4]string{mark, name, v, item})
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
			var nameW, varW int
			for _, r := range rows {
				nameW, varW = max(nameW, visible(r[1])), max(varW, visible(r[2]))
			}
			for _, r := range rows {
				a.reportLine(fmt.Sprintf("  %s %-*s  %-*s  %s", r[0], nameW, r[1], varW, r[2], a.dim(r[3])))
			}
			for _, problem := range problems {
				a.reportLine(problem)
			}
			if len(problems) == 0 {
				a.reportLine(a.dim("  ✓ in the " + store.Where()))
			} else {
				a.reportLine(a.dim("  ✓ in the " + store.Where() + "   ✗ not read from it"))
			}
			return nil
		},
	}
	prune := &cobra.Command{
		Use:   "prune",
		Short: "Delete stored items that no remaining context names",
		Long: `List stored items that no context in this config names, then ask before deleting
them. Shared and inherited references are kept. Missing or context-less configs
are refused. Use --yes to delete without asking, including in scripts. No values
are printed.

The preview names the config used: references in other config files do not
protect items. Run while no other command is changing secrets or config. On
macOS this uses the default keychain, or COSWITCH_KEYCHAIN when set. Running
twice is safe.`,
		Example: "  coswitch secret prune",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if context != "" {
				return fmt.Errorf("prune checks every context; run `coswitch secret prune` without --context")
			}
			if err := a.load(); err != nil {
				return err
			}
			if !a.cfg.Exists {
				return fmt.Errorf("%s does not exist; restore your config before pruning secrets", a.short(a.cfg.Path))
			}
			if len(a.cfg.Contexts) == 0 {
				return fmt.Errorf("%s has no contexts; restore your contexts before pruning secrets", a.short(a.cfg.Path))
			}
			read, err := a.readers()
			if err != nil {
				return fmt.Errorf("nothing was deleted: %w", err)
			}
			keep := secretItems(a.cfg.Contexts) // templates no context can fill in any more, as written
			for item := range read {
				keep[item] = true
			}
			store, err := a.secretStore()
			if err != nil {
				return a.secretError(err)
			}
			hadCandidates := false
			removed, err := secret.Prune(store, keep, func(items []string) (bool, error) {
				hadCandidates = true
				fmt.Fprintf(a.stderr, "Items in the %s not named in %s:\n", store.Where(), a.short(a.cfg.Path))
				for _, item := range items {
					fmt.Fprintf(a.stderr, "  %s\n", item)
				}
				if yes {
					return true, nil
				}
				if !isTerminal() {
					return false, fmt.Errorf("nothing was deleted; run `coswitch secret prune --yes` to delete these items without asking")
				}
				if !ask("Delete these items? [y/N] ", false) {
					fmt.Fprintln(a.stderr, "Nothing was deleted.")
					return false, nil
				}
				return true, nil
			})
			for _, item := range removed {
				fmt.Fprintf(a.stderr, "Deleted %s from the %s.\n", item, store.Where())
			}
			if err != nil {
				return a.secretError(err)
			}
			if !hadCandidates {
				fmt.Fprintln(a.stderr, "No unreferenced coswitch secrets; nothing to delete.")
			}
			return nil
		},
	}
	prune.Flags().BoolVar(&yes, "yes", false, "delete the listed items without asking for confirmation")
	cmd.AddCommand(set, imp, rm, ls, prune)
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
		return "", nil, fmt.Errorf("this terminal has no context; add --context and a name from `coswitch list`")
	}
	name, err := a.findContext(context)
	if err != nil {
		return "", nil, err
	}
	store, err := a.secretStore()
	return name, store, a.secretError(err)
}

// secretStore opens the keychain, or what a test stands in for it.
func (a *app) secretStore() (secret.Store, error) {
	if a.openSecrets != nil {
		return a.openSecrets()
	}
	return secret.Open()
}

// itemName is the keychain item that key of context ctx names, written as it is there. A switch fills
// in its ${...}, so whatever stores, lists or deletes the item does the same.
func (a *app) itemName(ctx, key, written string) (string, error) {
	if !strings.Contains(written, "${") {
		return written, nil
	}
	saved := a.savedSettings(ctx)
	filled, err := a.expandSettings(saved, ctx, a.state.BaseLookup(a.lookup), nil, key)
	if err != nil {
		return "", inContext(ctx, a.expandError(terminal.Frame{Context: ctx}, saved, err))
	}
	return filled[key], nil
}

// readers are the items that contexts of the config read, each with the first context that does. A name
// is filled in for each context that has the setting, its own or inherited; one that cannot be is an error.
func (a *app) readers() (map[string]string, error) {
	readers := map[string]string{}
	for _, ctx := range a.cfg.Order {
		saved := a.savedSettings(ctx)
		for _, key := range sortedKeys(saved) {
			if !strings.HasPrefix(key, "secrets.") {
				continue
			}
			item, err := a.itemName(ctx, key, saved[key])
			if err != nil {
				return nil, err
			}
			if readers[item] == "" {
				readers[item] = ctx
			}
		}
	}
	return readers, nil
}

// storeSecrets writes each value to the keychain before the config names it, so the config never
// points at an item that is not there.
func (a *app) storeSecrets(ctx string, store secret.Store, pairs [][2]string) error {
	items := make([]string, len(pairs)) // all of them first: nothing is stored unless each has a name
	for i, kv := range pairs {
		key := "secrets." + kv[0]
		written := a.cfg.Contexts[ctx].Settings[key]
		if written == "" {
			items[i] = ctx + "/" + kv[0]
			continue
		}
		item, err := a.itemName(ctx, key, written)
		if err != nil {
			return fmt.Errorf("nothing was stored: %w", err)
		}
		items[i] = item
	}
	var stored []string
	for i, kv := range pairs {
		key, item := "secrets."+kv[0], items[i]
		if err := store.Set(item, kv[1]); err != nil {
			var unavailable *secret.UnavailableError
			message := err.Error()
			if errors.As(err, &unavailable) {
				message = a.secretError(err).Error()
			} else if len(stored) == 0 {
				message += "; config was not changed; check the store before retrying"
			}
			for _, previous := range stored {
				message += fmt.Sprintf("\n%s is stored in the %s; config was not saved to %s", previous, store.Where(), a.short(a.cfg.Path))
			}
			return fmt.Errorf("could not store %s: %s", item, message)
		}
		stored = append(stored, item)
		fmt.Fprintf(a.stderr, "Stored %s in the %s.\n", item, store.Where())
		if _, ok := a.cfg.Contexts[ctx].Settings["env."+kv[0]]; ok {
			a.cfg.Unset(ctx, "env."+kv[0])
			fmt.Fprintf(a.stderr, "Removed env.%s from %s in %s; its value now comes from the %s.\n", kv[0], ctx, a.short(a.cfg.Path), store.Where())
		}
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
		fmt.Fprint(hiding{os.Stderr}, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(hiding{os.Stderr})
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

func (a *app) secretError(err error) error {
	var unavailable *secret.UnavailableError
	if !errors.As(err, &unavailable) {
		return err
	}
	return errors.New(unavailable.Message(a.home))
}

func secretItems(contexts map[string]*config.Context) map[string]bool {
	items := map[string]bool{}
	for _, ctx := range contexts {
		for key, item := range ctx.Settings {
			if strings.HasPrefix(key, "secrets.") {
				items[item] = true
			}
		}
	}
	return items
}

// Removal is already confirmed. Limit cleanup to items the removed contexts named;
// unrelated orphans belong to the explicit secret prune command.
func (a *app) pruneRemovedSecrets(old, next map[string]*config.Context) int {
	removed := map[string]*config.Context{}
	for name, ctx := range old {
		if next[name] == nil {
			removed[name] = ctx
		}
	}
	return a.pruneChangedSecrets(removed, next)
}

func (a *app) pruneChangedSecrets(old, next map[string]*config.Context) int {
	candidates := secretItems(old)
	for item := range secretItems(next) {
		delete(candidates, item)
	}
	if len(candidates) == 0 {
		return 0
	}
	store, err := a.secretStore()
	if err != nil {
		a.warnSecretCleanup(sortedKeys(candidates), err, len(next) == 0)
		return 0
	}
	deleted := 0
	var failed []string
	problems := map[string]bool{}
	for _, item := range sortedKeys(candidates) {
		switch err := store.Delete(item); {
		case errors.Is(err, secret.ErrNotFound):
			// Already absent: no stored item was changed.
		case err != nil:
			failed = append(failed, item)
			problems[a.secretError(err).Error()] = true
		default:
			message := fmt.Sprintf("Deleted %s from the %s.", item, store.Where())
			if a.width > 0 && ansi.StringWidth(message) > a.width {
				message = ansi.Wrap(fmt.Sprintf("Deleted from the %s:\n  %s", store.Where(), item), a.width, "")
			}
			fmt.Fprintln(a.stderr, message)
			deleted++
		}
	}
	if len(failed) > 0 {
		a.warnSecretCleanup(failed, errors.New(strings.Join(sortedKeys(problems), "; ")), len(next) == 0)
	}
	return deleted
}

func (a *app) warnSecretCleanup(items []string, err error, empty bool) {
	retry := "retry with `coswitch secret prune`"
	if empty {
		retry = "create a context, then run `coswitch secret prune`"
	}
	message := fmt.Sprintf("Could not clean secrets %s: %v", strings.Join(items, ", "), a.secretError(err))
	if a.width > 0 {
		message = ansi.Wrap(message+"\n"+retry, a.width, "")
	} else {
		message += "; " + retry
	}
	fmt.Fprintln(a.stderr, message)
}
