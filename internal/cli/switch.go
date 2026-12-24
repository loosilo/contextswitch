package cli

import (
	"bufio"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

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
Other terminals keep what they have. With no name, open Here; a unique prefix of a
name works too.

It prints each variable and file it changes, and goes into the context's folder if it has one.
A context with confirm: true asks why first and logs the reason; one with expires: 1h
switches back after that long.`,
		Example: `  coswitch use acme-dev
  coswitch use acme-dev namespace=payments
  coswitch use                   # open Here`,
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
				if !isTerminal() {
					return fmt.Errorf("name a context: coswitch use NAME (`coswitch list` shows them)")
				}
				return a.here(reason)
			}
			return a.use(name, args, reason)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why you switch, for a context with confirm: true (kept in history)")
	return cmd
}

// use switches this terminal to a context (name "" for none) with key=value changes.
func (a *app) use(name string, args []string, reason string) error {
	return a.useAs(name, args, reason, nil)
}

// useAs is use, telling what it did as the report when Here asks for it.
func (a *app) useAs(name string, args []string, reason string, report *hereReport) error {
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
	if !inShell() { // before the reason: a reason for a switch that cannot happen is asked for nothing
		return a.needShell()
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
		lines = append(lines, fmt.Sprintf("Set %s to %s in this terminal only.", k, orEmpty(shownSetting(k, set[k]))))
	}
	if err := a.switchTo("use", f, switchOpts{push: true, enter: true, header: lines, footer: a.expiryNote(name, describe(a.state.Frame)), report: report}); err != nil {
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
		hint := "; run `coswitch list` to see the contexts"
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
	return a.askWhy(name, "confirm: true", given)
}

// askWhy asks why this terminal switches to what asks it: a context with confirm: true, or a
// production profile or cluster. A reason given already is used, and none can be read without a
// terminal.
func (a *app) askWhy(what, because, given string) (string, error) {
	if given != "" {
		return given, nil
	}
	if !isTerminal() {
		return "", fmt.Errorf("%s asks why before switching (%s); add --reason \"...\"", what, because)
	}
	fmt.Fprintf(a.stderr, "%s asks why before switching (%s).\n", what, because)
	fmt.Fprintln(a.stderr, "Your reason is kept in `coswitch history`.")
	fmt.Fprint(a.stderr, "Reason (empty to cancel): ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		fmt.Fprintln(a.stderr, "Cancelled; this terminal is unchanged.")
		return "", exitError(2)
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
					if err != nil {
						return err
					}
					return exitError(2)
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
	next := terminal.Frame{Context: cur.Context, Set: map[string]string{}, Lanes: maps.Clone(cur.Lanes), Reason: cur.Reason, At: cur.At, Expires: cur.Expires}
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
			header = append(header, fmt.Sprintf("%s is already %s in this terminal.", k, orEmpty(shown)))
			continue
		}
		delete(next.Lanes, laneOf(k)) // changed here by hand, whatever the lane was before
		if v == saved[k] {
			delete(next.Set, k) // back to the context's own value: not a change any more
		} else {
			next.Set[k] = v
		}
		switch {
		case v == saved[k] && cur.Context != "":
			header = append(header, fmt.Sprintf("%s is back to %s, as saved in %s (was %s).", k, orNone(shown), cur.Context, orEmpty(shownOld)))
		case v == "":
			header = append(header, fmt.Sprintf("Unset %s in this terminal only (was %s).", k, shownOld))
		case old == "":
			header = append(header, fmt.Sprintf("Set %s to %s in this terminal only (was not set).", k, shown))
		default:
			header = append(header, fmt.Sprintf("Set %s to %s in this terminal only (was %s).", k, shown, shownOld))
		}
	}
	if maps.Equal(cur.Set, next.Set) {
		// Nothing to change in the settings, but what they drive may have drifted: set it again, and
		// say so only if something was off.
		return a.switchTo("set", next, switchOpts{header: header, quiet: true})
	}
	header = append(header, a.askPlugins(cur, next, saved)...)
	footer := "No context: these settings live in this terminal only. Undo: coswitch back. Keep them as a context: coswitch save NAME"
	if cur.Context != "" && len(next.Set) == 0 {
		footer = fmt.Sprintf("This terminal has %s as saved, with no changes.", cur.Context)
	} else if cur.Context != "" {
		footer = fmt.Sprintf("%s is unchanged in %s. Undo: coswitch back. Keep: coswitch save", cur.Context, a.short(a.cfg.Path))
	}
	return a.switchTo("set", next, switchOpts{push: true, header: header, footer: []string{footer}})
}

// askPlugins lets plugins ask about a set before applying its effect.
func (a *app) askPlugins(cur, next terminal.Frame, saved map[string]string) []string {
	if !isTerminal() {
		return nil
	}
	before, after := maps.Clone(saved), maps.Clone(saved)
	maps.Copy(before, cur.Set)
	maps.Copy(after, next.Set)
	change := &plugins.SetChange{Before: before, After: after, Overrides: next.Set,
		Lookup: a.lookup, Ask: ask, FirstTime: a.firstTime,
		Plan: func() (*plugins.Input, *plugins.Effect, error) {
			p, err := a.planHere(next)
			if err != nil {
				return nil, nil, err
			}
			return p.input, &p.effect, nil
		}}
	var lines []string
	for _, plugin := range a.reg.List {
		if questioner, ok := plugin.(plugins.SetQuestioner); ok {
			lines = append(lines, questioner.AskSet(change)...)
		}
	}
	return lines
}

// firstTime says whether this is the first time coswitch tells what, and remembers that it did,
// so a tip shows once ever rather than on every run.
func (a *app) firstTime(what string) bool {
	mark := filepath.Join(a.world.StateDir, "told", what)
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
		Use:   "reset [lane|key...]",
		Short: "Put this terminal's lanes and settings back as its context has them",
		Long: `Put back what changed in this terminal only: every lane and setting with no argument, or the
ones named. A lane is aws or kubectl, whether it was switched alone or taken from another
context. With no argument, it also goes into the context's folder when the terminal is not in it.`,
		Example:           "  coswitch reset              # every lane and change\n  coswitch reset aws          # one lane\n  coswitch reset namespace    # one setting",
		ValidArgsFunction: a.completeChanged,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			cur := a.state.Frame
			keys, lanes := sortedKeys(cur.Set), sortedKeys(cur.Lanes)
			if len(args) > 0 {
				keys, lanes = nil, nil
				for _, k := range args {
					if isLane(k) {
						if kind, _ := laneSource(cur, k); kind == "context" {
							return fmt.Errorf("%s is not changed in this terminal", k)
						}
						lanes = append(lanes, k)
						continue
					}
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
			if len(keys)+len(lanes) == 0 && cur.Context == "" {
				fmt.Fprintln(a.stderr, "This terminal has no changes to drop.")
				return nil
			}
			return a.putBack(cur, lanes, keys, len(args) == 0)
		},
	}
}

// putBack drops the named lanes and settings from this terminal's frame, or all of them. A reset of
// the whole terminal also goes into the context's folder.
func (a *app) putBack(cur terminal.Frame, lanes, keys []string, all bool) error {
	return a.putBackAs(cur, lanes, keys, all, nil)
}

// putBackAs is putBack, telling what it did as the report when Here asks for it.
func (a *app) putBackAs(cur terminal.Frame, lanes, keys []string, all bool, report *hereReport) error {
	saved := a.savedSettings(cur.Context)
	next := cur
	var header []string
	for _, lane := range lanes {
		kind, from := laneSource(cur, lane)
		was := a.laneValue(lane, a.rawSettings(cur))
		if kind == "other" {
			was += ", taken from " + from
		}
		next = dropLane(next, lane)
		header = append(header, fmt.Sprintf("%s is back to %s, as in %s (was %s).", lane, a.laneValue(lane, saved), cur.Context, was))
	}
	next.Set = maps.Clone(next.Set)
	for _, k := range keys {
		if _, ok := next.Set[k]; !ok {
			continue // went with its lane
		}
		delete(next.Set, k)
		shown, old := orNone(shownSetting(k, saved[k])), orEmpty(shownSetting(k, cur.Set[k]))
		if cur.Context == "" {
			header = append(header, fmt.Sprintf("Unset %s in this terminal only (was %s).", k, old))
		} else {
			header = append(header, fmt.Sprintf("%s is back to %s, as saved in %s (was %s).", k, shown, cur.Context, old))
		}
	}
	footer := []string{}
	if cur.Context != "" && len(next.Set) == 0 && len(next.Lanes) == 0 {
		footer = append(footer, fmt.Sprintf("This terminal has %s as saved, with no changes.", cur.Context))
	}
	if report != nil { // the lanes it lists say what is as saved
		footer = nil
	}
	return a.switchTo("reset", next, switchOpts{push: !sameFrame(cur, next), enter: all, header: header, footer: footer, quiet: len(lanes)+len(keys) == 0, report: report})
}

func (a *app) saveCmd() *cobra.Command {
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "save [name]",
		Short: "Write this terminal's changes into its context, or into a new context",
		Long: `Write this terminal's changes into the config file: into the context this terminal uses, or,
with a name, into a new context that extends it. It prints each key it writes.
With --dry-run, print the proposed changes without saving or changing this terminal.
In a terminal, ask before writing; --yes skips the question.

A lane taken from another context (coswitch take) is saved as the settings it brought. If it
came from a context with confirm: true, the saved context gets confirm: true too.`,
		Example: "  coswitch save                     # into the current context\n  coswitch save acme-dev-payments   # a new context, or a mix made with lane and take",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.save(args, dryRun, yes)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview the saved settings without writing or changing this terminal")
	cmd.Flags().BoolVar(&yes, "yes", false, "save without asking for confirmation")
	return cmd
}

// save writes this terminal's changes into the config file: into its context, or into the new context
// the one argument names.
func (a *app) save(args []string, dryRun, yes bool) error {
	if !dryRun && !inShell() { // first: the other checks cannot lead to a save this terminal could not follow
		return a.needShell()
	}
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
	if len(cur.Set) == 0 && len(cur.Lanes) == 0 && target == cur.Context {
		fmt.Fprintf(a.stderr, "This terminal has no changes to save; it is %s as saved.\n", cur.Context)
		return nil
	}
	isNew := a.cfg.Contexts[target] == nil
	if !isNew && target != cur.Context {
		return fmt.Errorf("context %s exists; switch to it first (`coswitch use %s`), or choose a new name", target, terminal.Quote(target))
	}
	saved := a.savedSettings(cur.Context)
	lines := []string{fmt.Sprintf("Saved to %s in %s:", target, a.short(a.cfg.Path))}
	if isNew {
		lines[0] = fmt.Sprintf("Created context %s in %s:", target, a.short(a.cfg.Path))
		if cur.Context != "" {
			lines = append(lines, "  extends: "+cur.Context)
		}
	}
	for _, k := range sortedKeys(cur.Set) {
		v, was := orEmpty(shownSetting(k, cur.Set[k])), orEmpty(shownSetting(k, saved[k]))
		if namespaceKey(k) && cur.Set[k] == "" {
			continue // an unset namespace is written below, as the one kubectl uses
		}
		if isNew {
			lines = append(lines, fmt.Sprintf("  %s: %s", k, v))
		} else {
			lines = append(lines, fmt.Sprintf("  %s: %s → %s", k, was, v))
		}
		if name, ok := strings.CutPrefix(k, "env."); ok && sensitiveSetting(k) {
			lines = append(lines, fmt.Sprintf("  note: %s is stored in the file in plain text; `coswitch secret set %s` keeps it in the keychain instead", k, name))
		}
	}
	nsKey, nsValue := a.namespaceToWrite(cur, saved)
	if nsKey != "" {
		if was := orEmpty(saved[nsKey]); isNew {
			lines = append(lines, fmt.Sprintf("  %s: %s", nsKey, nsValue))
		} else {
			lines = append(lines, fmt.Sprintf("  %s: %s → %s", nsKey, was, nsValue))
		}
	}
	// A lane taken from a context that asks why must not become a way round it.
	guard := a.guardNote(cur, target, isNew)
	if guard != "" {
		lines = append(lines, "  confirm: true ("+guard+")")
	}
	if dryRun {
		fmt.Fprintf(a.stderr, "Would save context %s in %s:\n", target, a.short(a.cfg.Path))
		for _, line := range lines[1:] {
			fmt.Fprintln(a.stderr, line)
		}
		return nil
	}
	if !yes && isTerminal() {
		fmt.Fprintf(a.stderr, "Save context %s in %s:\n", target, a.short(a.cfg.Path))
		for _, line := range lines[1:] {
			fmt.Fprintln(a.stderr, line)
		}
		if !ask("Save these changes? [Y/n] ", true) {
			fmt.Fprintln(a.stderr, "Cancelled; the config and this terminal are unchanged.")
			return exitError(2)
		}
	}
	if isNew && cur.Context != "" {
		a.cfg.SetContextKey(target, "extends", cur.Context)
	}
	for _, k := range sortedKeys(cur.Set) {
		if !namespaceKey(k) || cur.Set[k] != "" { // an unset namespace is written below, as the one kubectl uses
			a.cfg.Set(target, k, cur.Set[k])
		}
	}
	if nsKey != "" {
		a.cfg.Set(target, nsKey, nsValue)
	}
	if guard != "" {
		a.cfg.SetContextKey(target, "confirm", "true")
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
		return a.needShell()
	}
	a.state.Frame = terminal.Frame{}
	a.state.Back = nil
	changes := a.state.Apply(nil, nil, a.lookup)
	for _, h := range header {
		fmt.Fprintln(a.stderr, h)
	}
	files := a.fileChanges(terminalID(), nil)
	if err := a.applyFiles(files); err != nil {
		return err
	}
	a.printChanges(&plan{}, changes, files)
	_, err := code.WriteString(terminal.Code(changes))
	return err
}

func (a *app) pickValue(key string) (string, error) {
	full, err := a.reg.Resolve(key)
	if err != nil {
		return "", err
	}
	if !isTerminal() {
		return "", fmt.Errorf("give a value: coswitch set %s=VALUE", key)
	}
	p, err := a.planHere(a.state.Frame)
	if err != nil {
		return "", err
	}
	items, err := a.choices(full, p.input)
	if err != nil {
		return "", err
	}
	return ui.Pick(full+" in this terminal (now: "+orNone(p.shown(full, p.raw[full]))+")", items, true)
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

// namespaceToWrite is the namespace a saved mix needs written when its kubectl lane was switched or taken: the
// one kubectl uses in this terminal (the lane's, else the cluster's own, else "default"), in the key the saved
// context resolves through, so that a parent's kubectl_namespace cannot override it. It is "" when what the
// context resolves to already gives that namespace, or when kubectl is not in the mix.
func (a *app) namespaceToWrite(cur terminal.Frame, saved map[string]string) (key, value string) {
	if kind, _ := laneSource(cur, "kubectl"); kind == "context" {
		return "", ""
	}
	p, err := a.planHere(cur)
	if err != nil {
		return "", ""
	}
	_, used, ok := a.wantKube(p)
	if !ok {
		return "", ""
	}
	child := maps.Clone(saved) // what the new context resolves to, before this is written
	if child == nil {
		child = map[string]string{}
	}
	for k, v := range cur.Set {
		if !namespaceKey(k) || v != "" {
			child[k] = v
		}
	}
	key = "kubernetes.namespace"
	if child["kubernetes.kubectl_namespace"] != "" {
		key = "kubernetes.kubectl_namespace"
	}
	if child[key] == used || child[key] == "" && used == a.clusterNamespace(child["kubernetes.context"]) {
		return "", ""
	}
	return key, used
}

// namespaceKey says whether a setting is a namespace.
func namespaceKey(k string) bool {
	return k == "kubernetes.namespace" || k == "kubernetes.kubectl_namespace"
}

func orEmpty(v string) string {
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

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
