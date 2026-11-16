package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func (a *app) useCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "use [context] [key=value...]",
		Short: "Switch this terminal to a context",
		Long: `Switch this terminal to a context, with some of its settings changed if you add key=value.
Other terminals keep what they have. With no name, pick one from a list; a unique prefix of a
name works too.

It prints each variable and file it changes. A context with confirm: true asks why first and
logs the reason; one with expires: 1h switches back after that long.`,
		Example: `  coswitch use acme-dev
  coswitch use acme-dev namespace=payments
  coswitch use                   # pick from a list`,
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			var name string
			if len(args) > 0 && !strings.Contains(args[0], "=") {
				name, args = args[0], args[1:]
			}
			if name == "" && len(args) > 0 {
				return fmt.Errorf("name the context first: coswitch use NAME %s. To change this terminal's settings, coswitch set %s", strings.Join(args, " "), strings.Join(args, " "))
			}
			if name == "" {
				picked, err := a.pickContext()
				if err != nil || picked == "" {
					return err
				}
				name = picked
			}
			return a.use(name, args, reason)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why you switch, for a context with confirm: true (kept in history)")
	return cmd
}

// use switches this terminal to a context (name "" for none) with key=value changes.
func (a *app) use(name string, args []string, reason string) error {
	if name != "" {
		var err error
		if name, err = a.findContext(name); err != nil {
			return err
		}
	}
	set, order, err := a.parseAssignments(args)
	if err != nil {
		return err
	}
	f := terminal.Frame{Context: name, Set: set}
	if f.Reason, err = a.askReason(name, reason); err != nil {
		return err
	}
	target := name
	if name == "" {
		target = "no context"
	}
	header := "Switched this terminal to " + target
	if old := a.state.Context; old != "" && old != name {
		header = "Switched this terminal from " + old + " to " + target
	}
	if ctx := a.cfg.Contexts[name]; ctx != nil && ctx.Description != "" {
		header += ": " + ctx.Description
	}
	lines := []string{header + "."}
	for _, k := range order {
		lines = append(lines, fmt.Sprintf("Set %s to %s in this terminal only.", k, show(shownSetting(k, set[k]))))
	}
	if err := a.switchTo("use", f, switchOpts{push: true, header: lines, footer: a.expiryNote(name, describe(a.state.Frame))}); err != nil {
		return err
	}
	a.logHistory("use", f)
	return nil
}

func (a *app) expiryNote(name, before string) []string {
	if ctx, _, err := a.cfg.Resolve(name); err == nil && ctx.Expires > 0 {
		return []string{fmt.Sprintf("%s expires in %s; this terminal then goes back to %s.", name, human(ctx.Expires), before)}
	}
	return nil
}

// findContext accepts a context's name or a unique prefix of it.
func (a *app) findContext(name string) (string, error) {
	if a.cfg.Contexts[name] != nil {
		return name, nil
	}
	var found []string
	for _, n := range a.cfg.Order {
		if strings.HasPrefix(n, name) {
			found = append(found, n)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		if len(a.cfg.Order) == 0 {
			return "", fmt.Errorf("there are no contexts yet. `coswitch discover` creates them from your AWS accounts, `coswitch edit` opens the file")
		}
		hint := ""
		if s := plugins.Closest(name, a.cfg.Order); s != "" {
			hint = ". Did you mean " + s + "?"
		}
		return "", fmt.Errorf("no context %q in %s%s", name, a.short(a.cfg.Path), hint)
	}
	return "", fmt.Errorf("%q could be %s; say which", name, strings.Join(found, ", "))
}

// askReason asks why, for a context with confirm: true.
func (a *app) askReason(name, given string) (string, error) {
	if name == "" {
		return "", nil
	}
	ctx, _, err := a.cfg.Resolve(name)
	if err != nil || !ctx.Confirm {
		return given, err
	}
	if given != "" {
		return given, nil
	}
	if !isTerminal() {
		return "", fmt.Errorf("%s asks why before switching (confirm: true); add --reason \"...\"", name)
	}
	fmt.Fprintf(a.stderr, "%s asks why before switching (confirm: true). Your reason is kept in `coswitch history`.\n", name)
	fmt.Fprint(a.stderr, "Reason (empty to cancel): ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		return "", fmt.Errorf("cancelled; this terminal is unchanged")
	}
	return line, nil
}

func (a *app) setCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set [key=value...]",
		Short: "Change settings in this terminal only; the saved context stays as it is",
		Long: `Change settings in this terminal only. The context in the config file stays as it is:
` + "`coswitch save`" + ` writes the changes into it, ` + "`coswitch back`" + ` undoes them.

A key is plugin.key, like kubernetes.namespace; the short name works when only one plugin has
it (namespace). An UPPER_CASE key is a variable (API_URL=... is env.API_URL). key= with
nothing after it unsets the setting here.

With no arguments, set lists every key, its value in this terminal and what it changes. With
a key and no =, it lists what the key can be (namespaces from the cluster, installed versions,
AWS profiles) to pick from.

Keys:
` + a.keyHelp(),
		Example: `  coswitch set namespace=payments             # kubernetes.namespace
  coswitch set aws.profile=acme-staging/ReadOnly python=3.12
  coswitch set API_URL=http://localhost:4000   # env.API_URL
  coswitch set namespace                       # pick from the cluster's namespaces
  coswitch set                                 # every key, and what it does`,
		ValidArgsFunction: a.completeKeys,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			if len(args) == 0 {
				return a.listKeys()
			}
			if len(args) == 1 && !strings.Contains(args[0], "=") {
				v, err := a.pickValue(args[0])
				if err != nil || v == "" {
					return err
				}
				args = []string{args[0] + "=" + v}
			}
			set, order, err := a.parseAssignments(args)
			if err != nil {
				return err
			}
			return a.set(set, order)
		},
	}
}

// keyHelp lists every key with what it does, for `coswitch set --help`.
func (a *app) keyHelp() string {
	var b strings.Builder
	for _, p := range a.reg.List {
		for _, k := range p.Keys() {
			fmt.Fprintf(&b, "  %-22s %s\n", p.Name()+"."+k.Name, k.Help)
		}
	}
	return b.String()
}

func (a *app) set(set map[string]string, order []string) error {
	cur := a.state.Frame
	saved := a.savedSettings(cur.Context)
	next := terminal.Frame{Context: cur.Context, Set: map[string]string{}, Reason: cur.Reason, At: cur.At, Expires: cur.Expires}
	for k, v := range cur.Set {
		next.Set[k] = v
	}
	var header []string
	for _, k := range order {
		v := set[k]
		old, had := cur.Set[k]
		if !had {
			old = saved[k]
		}
		shown, shownOld := shownSetting(k, v), shownSetting(k, old)
		if v == old {
			header = append(header, fmt.Sprintf("%s is already %s in this terminal.", k, show(shown)))
			continue
		}
		if v == saved[k] {
			delete(next.Set, k) // back to the context's own value: not a change any more
		} else {
			next.Set[k] = v
		}
		switch {
		case v == saved[k] && cur.Context != "":
			header = append(header, fmt.Sprintf("%s is back to %s, as saved in %s (was %s).", k, orNone(shown), cur.Context, show(shownOld)))
		case v == "":
			header = append(header, fmt.Sprintf("Unset %s in this terminal only (was %s).", k, shownOld))
		case old == "":
			header = append(header, fmt.Sprintf("Set %s to %s in this terminal only (was not set).", k, shown))
		default:
			header = append(header, fmt.Sprintf("Set %s to %s in this terminal only (was %s).", k, shown, shownOld))
		}
	}
	if equalSets(cur.Set, next.Set) {
		// Nothing to change in the settings, but what they drive may have drifted: set it again, and
		// say so only if something was off.
		return a.switchTo("set", next, switchOpts{header: header, quiet: true})
	}
	header = append(header, a.askKubectl(cur, next, saved)...)
	footer := "No context: these settings live in this terminal only. Undo: coswitch back. Keep them as a context: coswitch save NAME"
	if cur.Context != "" && len(next.Set) == 0 {
		footer = fmt.Sprintf("This terminal has %s as saved, with no changes.", cur.Context)
	} else if cur.Context != "" {
		footer = fmt.Sprintf("%s is unchanged in %s. Undo: coswitch back. Keep: coswitch save", cur.Context, a.short(a.cfg.Path))
	}
	return a.switchTo("set", next, switchOpts{push: true, header: header, footer: []string{footer}})
}

// askKubectl asks, when the namespace changes and nothing says which namespace kubectl uses,
// whether kubectl in this terminal should move too. It compares what kubectl uses right now (which
// kubectl itself may have changed) with what the change would make it use. "No" keeps kubectl
// exactly where it is. Without a terminal to ask, kubectl follows, as by default.
func (a *app) askKubectl(cur, next terminal.Frame, saved map[string]string) []string {
	const ns, kns, kc = "kubernetes.namespace", "kubernetes.kubectl_namespace", "kubernetes.kubectl"
	value := func(f terminal.Frame, k string) string {
		if v, ok := f.Set[k]; ok {
			return v
		}
		return saved[k]
	}
	if !isTerminal() || value(next, ns) == value(cur, ns) || value(next, kns) != "" || value(next, kc) == "false" {
		return nil
	}
	p, err := a.plan(next, a.state.BaseLookup(a.lookup), terminalID())
	if err != nil {
		return nil // the switch itself reports it
	}
	var wantCtx, wantNs string
	for _, f := range p.effect.Files {
		if f.Path == a.terminalKubeconfig() {
			wantCtx, wantNs, _ = kube.CurrentOf(f.Data)
		}
	}
	kubeconfig, _ := a.lookup("KUBECONFIG")
	nowCtx, nowNs, ok := kube.Read(kube.Shared(kubeconfig, a.home)).Using()
	if wantCtx == "" || !ok {
		return nil
	}
	if wantNs == "" {
		wantNs = "default"
	}
	if nowCtx == wantCtx && nowNs == wantNs {
		return nil
	}
	now, want := "namespace "+nowNs, "namespace "+wantNs
	if nowCtx != wantCtx {
		now, want = "context "+nowCtx+", "+now, "context "+wantCtx+", "+want
	}
	if ask(fmt.Sprintf("kubectl in this terminal uses %s. Move it to %s as well? [Y/n] ", now, want), true) {
		if !a.firstTime("kubectl-question") {
			return []string{"kubectl moves too."}
		}
		return []string{"kubectl moves too. To stop this question, set kubernetes.kubectl_namespace in the config:",
			"${kubernetes.namespace} to always follow, or a namespace."}
	}
	lines := []string{fmt.Sprintf("Set kubernetes.kubectl_namespace to %s in this terminal only: kubectl stays on %s.", nowNs, now)}
	next.Set[kns] = nowNs
	if nowCtx != wantCtx {
		next.Set["kubernetes.context"] = nowCtx
		lines = append(lines, fmt.Sprintf("Set kubernetes.context to %s in this terminal only, where kubectl already is.", nowCtx))
	}
	return lines
}

// firstTime says whether this is the first time coswitch tells what, and remembers that it did,
// so a tip shows once ever rather than on every run.
func (a *app) firstTime(what string) bool {
	mark := filepath.Join(a.env.StateDir, "told", what)
	if err := os.MkdirAll(filepath.Dir(mark), 0o700); err != nil {
		return true
	}
	f, err := os.OpenFile(mark, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return false
	}
	if err == nil {
		f.Close()
	}
	return true
}

func (a *app) savedSettings(context string) map[string]string {
	if context == "" {
		return map[string]string{}
	}
	if _, s, err := a.cfg.Resolve(context); err == nil {
		return s
	}
	return map[string]string{}
}

func (a *app) resetCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "reset [key...]",
		Short:             "Drop this terminal's changes, back to the context as saved",
		Example:           "  coswitch reset              # every change\n  coswitch reset namespace    # just this one",
		ValidArgsFunction: a.completeChanged,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			cur := a.state.Frame
			keys := sortedKeys(cur.Set)
			if len(args) > 0 {
				keys = nil
				for _, k := range args {
					full, err := a.reg.Resolve(k)
					if err != nil {
						return err
					}
					if _, ok := cur.Set[full]; !ok {
						return fmt.Errorf("%s is not changed in this terminal", full)
					}
					keys = append(keys, full)
				}
			}
			if len(keys) == 0 {
				fmt.Fprintln(a.stderr, "This terminal has no changes to drop.")
				return nil
			}
			// Setting a key back to its saved value drops the change.
			saved := a.savedSettings(cur.Context)
			set := map[string]string{}
			for _, k := range keys {
				set[k] = saved[k]
			}
			return a.set(set, keys)
		},
	}
}

func (a *app) saveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "save [name]",
		Short: "Write this terminal's changes into its context, or into a new context",
		Long: `Write this terminal's changes into the config file: into the context this terminal uses, or,
with a name, into a new context that extends it. It prints each key it writes.`,
		Example: "  coswitch save                     # into the current context\n  coswitch save acme-dev-payments   # a new context",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			cur := a.state.Frame
			target := cur.Context
			if len(args) == 1 {
				target = args[0]
			}
			if target == "" {
				return fmt.Errorf("this terminal has no context to save into; name a new one: coswitch save NAME")
			}
			if len(cur.Set) == 0 && target == cur.Context {
				fmt.Fprintf(a.stderr, "This terminal has no changes to save; it is %s as saved.\n", cur.Context)
				return nil
			}
			isNew := a.cfg.Contexts[target] == nil
			if !isNew && target != cur.Context {
				return fmt.Errorf("context %s exists; switch to it first (coswitch use %s), or choose a new name", target, target)
			}
			saved := a.savedSettings(cur.Context)
			lines := []string{fmt.Sprintf("Saved to %s in %s:", target, a.short(a.cfg.Path))}
			if isNew {
				lines[0] = fmt.Sprintf("Created context %s in %s:", target, a.short(a.cfg.Path))
				if cur.Context != "" {
					a.cfg.SetContextKey(target, "extends", cur.Context)
					lines = append(lines, "  extends: "+cur.Context)
				}
			}
			for _, k := range sortedKeys(cur.Set) {
				a.cfg.Set(target, k, cur.Set[k])
				v, was := show(shownSetting(k, cur.Set[k])), show(shownSetting(k, saved[k]))
				if isNew {
					lines = append(lines, fmt.Sprintf("  %s: %s", k, v))
				} else {
					lines = append(lines, fmt.Sprintf("  %s: %s → %s", k, was, v))
				}
				if name, ok := strings.CutPrefix(k, "env."); ok && sensitiveSetting(k) {
					lines = append(lines, fmt.Sprintf("  note: %s is now in the file in plain text; `coswitch secret set %s` keeps it in the keychain instead", k, name))
				}
			}
			if err := a.cfg.Save(); err != nil {
				return fmt.Errorf("could not save %s: %v", a.short(a.cfg.Path), err)
			}
			a.cfg = nil // read it back, as saved
			if err := a.load(); err != nil {
				return err
			}
			next := terminal.Frame{Context: target, At: time.Now().Unix(), Reason: cur.Reason, Expires: cur.Expires}
			return a.switchTo("save", next, switchOpts{push: isNew, header: lines, quiet: true})
		},
	}
}

func (a *app) backCmd() *cobra.Command {
	var expired bool
	cmd := &cobra.Command{
		Use:   "back",
		Short: "Undo the last switch or change in this terminal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cur := a.state.Frame
			if !a.state.Pop() {
				if expired {
					return a.off([]string{cur.Context + " expired; nothing came before it, so coswitch is off in this terminal."})
				}
				fmt.Fprintln(a.stderr, "Nothing to go back to in this terminal.")
				return nil
			}
			prev := a.state.Frame
			to := describe(prev)
			if prev.Empty() {
				to = "this terminal as it was before coswitch"
			}
			header := fmt.Sprintf("Back to %s (was %s).", to, describe(cur))
			if expired {
				header = fmt.Sprintf("%s expired; back to %s.", cur.Context, to)
			}
			if err := a.switchTo("back", prev, switchOpts{header: []string{header}}); err != nil {
				if !expired {
					return err
				}
				// An expiry must end the context even when what came before no longer works.
				return a.off([]string{fmt.Sprintf("%s expired, and %s could not be restored (%v), so coswitch is off in this terminal.", cur.Context, describe(prev), err)})
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&expired, "expired", false, "used by the shell hook when a context expires")
	_ = cmd.Flags().MarkHidden("expired")
	return cmd
}

func (a *app) offCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "off",
		Short: "Put every variable coswitch changed back as it was, in this terminal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.off([]string{"coswitch is off in this terminal; every variable is as it was before."})
		},
	}
}

// off needs nothing but the terminal's own state: it works with a broken or missing config.
func (a *app) off(header []string) error {
	code := shellCode()
	if code == nil {
		return needShell("off")
	}
	a.state.Frame = terminal.Frame{}
	a.state.Back = nil
	changes := a.state.Apply(nil, nil, a.lookup)
	for _, h := range header {
		fmt.Fprintln(a.stderr, h)
	}
	files := a.fileChanges(nil)
	if err := a.applyFiles(files); err != nil {
		return err
	}
	a.printChanges(&plan{}, changes, files)
	_, err := code.WriteString(terminal.Code(changes))
	return err
}

func (a *app) pickContext() (string, error) {
	if !isTerminal() {
		return "", fmt.Errorf("name a context: coswitch use NAME (`coswitch list` shows them)")
	}
	if len(a.cfg.Order) == 0 {
		return a.findContext("")
	}
	var items []ui.Item
	for _, n := range a.cfg.Order {
		items = append(items, ui.Item{Value: n, Note: a.cfg.Contexts[n].Description})
	}
	return ui.Pick("Switch this terminal to", items, false)
}

func (a *app) pickValue(key string) (string, error) {
	full, err := a.reg.Resolve(key)
	if err != nil {
		return "", err
	}
	if !isTerminal() {
		return "", fmt.Errorf("give a value: coswitch set %s=VALUE", key)
	}
	p, err := a.plan(a.state.Frame, a.state.BaseLookup(a.lookup), terminalID())
	if err != nil {
		return "", err
	}
	items, err := a.choices(full, p.input)
	if err != nil {
		return "", err
	}
	return ui.Pick(full+" in this terminal (now: "+orNone(p.show(full, p.raw[full]))+")", items, true)
}

func (a *app) choices(full string, in *plugins.Input) ([]ui.Item, error) {
	plugin, key, _ := strings.Cut(full, ".")
	c, ok := a.reg.Get(plugin).(plugins.Chooser)
	if !ok {
		return nil, nil
	}
	list, err := c.Choices(in, key)
	if err != nil {
		return nil, err
	}
	var items []ui.Item
	for _, x := range list {
		items = append(items, ui.Item{Value: x.Value, Note: x.Note})
	}
	return items, nil
}

func show(v string) string {
	if v == "" {
		return "(empty)"
	}
	return v
}

func orNone(v string) string {
	if v == "" {
		return "not set"
	}
	return v
}

func equalSets(x, y map[string]string) bool {
	if len(x) != len(y) {
		return false
	}
	for k, v := range x {
		if w, ok := y[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
