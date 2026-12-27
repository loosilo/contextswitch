package cli

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func (a *app) useCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "use [context] [key=value...]",
		Short: "Switch this terminal to a context",
		Long: `Switch this terminal to a context, with some of its settings changed if you add
key=value. Other terminals keep what they have. With no name, open Here; a
unique prefix of a name works too.

It prints the context's lanes as Here shows them, each with what it was, and
goes into the context's folder if it has one. ` + "`coswitch show -v`" + ` lists every
variable it set. A context with confirm: true asks why first and logs the
reason; one with expires: 1h switches back after that long. A tool set to
production beside the name, as in terraform=live, asks why too.`,
		Example:           "  coswitch use acme-dev",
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
				if slices.ContainsFunc(args, a.secretArg) {
					return fmt.Errorf("use takes a context before key=value; `coswitch list` shows them\nto change only this terminal's settings, run the same command with set in place of use")
				}
				quoted := make([]string, len(args))
				for i, arg := range args {
					quoted[i] = shellWord(arg)
				}
				return fmt.Errorf("use takes a context before key=value; `coswitch list` shows them\nto change only this terminal's settings: coswitch set %s", strings.Join(quoted, " "))
			}
			if name == "" {
				if !isTerminal() {
					return fmt.Errorf("name a context; `coswitch list` shows them")
				}
				return a.here(reason)
			}
			return a.use(name, args, reason)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, for production (kept in history)")
	return cmd
}

// use switches this terminal to a context (name "" for none) with key=value changes.
func (a *app) use(name string, args []string, reason string) error {
	return a.useAs(name, args, reason, nil)
}

// useAs is use, telling what it did as the report when Here asks for it.
func (a *app) useAs(name string, args []string, reason string, report *hereReport) error {
	return a.useIn(name, args, reason, report, true)
}

func (a *app) useIn(name string, args []string, reason string, report *hereReport, enter bool) error {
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
	if f.Reason, err = a.askNamed(name, reason, a.rawSettings(a.state.Frame), a.rawSettings(f), order); err != nil {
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
	var changed []string
	raw := a.rawSettings(f)
	for _, k := range order {
		v := a.word(k, a.shown(raw, k), raw)
		lines = append(lines, fmt.Sprintf("Set %s to %s in this terminal only.", a.reg.Said(k), v))
		changed = append(changed, a.reg.Said(k)+"="+v)
	}
	// A use that changes nothing is no step for `coswitch back`. switchTo makes it one if it moves the
	// terminal to the context's folder.
	push := !a.state.Frame.SameSelection(f)
	footer := a.expiryNote(name, append(slices.Clone(a.state.Back), a.state.Frame))
	o := switchOpts{push: push, enter: true, stay: !enter, header: lines, footer: footer, report: report, warn: true}
	if name != "" {
		// The same list Here prints; with no context there are only the lines above.
		o.title = "Switched to " + name
		if len(changed) > 0 {
			o.listed = []string{a.fit("Changed in this terminal only: " + strings.Join(changed, " "))}
		}
		// A switch to the context the terminal has already is how a change made outside coswitch is
		// put right. The lanes alone would not show it (PATH, a kubeconfig's sign-in), so say it.
		if name == a.state.Context {
			o.repair, o.again = true, a.state.Drift(a.lookup)
		}
	}
	err = a.switchTo(f, o)
	if switched(err) {
		a.logHistory("use", f)
	}
	return err
}

// expiryNote says where name's expiry will leave this terminal. history ends with what was there
// before the switch to it.
func (a *app) expiryNote(name string, history []terminal.Frame) []string {
	ctx, _, err := a.cfg.Resolve(name)
	if err != nil || ctx.Expires <= 0 {
		return nil
	}
	when := fmt.Sprintf("%s expires in %s; ", name, human(ctx.Expires))
	var before terminal.Frame
	if h := pastSteps(history, name, time.Now().Add(ctx.Expires)); len(h) > 0 {
		before = h[len(h)-1]
	}
	if q := a.entering(terminal.Frame{}, before); q != nil {
		return []string{a.fit(when + "coswitch then turns off because " + q.why + ".")}
	}
	return []string{a.fit(when + "this terminal then goes back to " + describe(before) + ".")}
}

// pastSteps is the history without the newest steps an expiry of context cannot go back to at that
// time: those of the same context, with its changes and the lanes taken there, and those that will
// have run out themselves.
func pastSteps(history []terminal.Frame, context string, at time.Time) []terminal.Frame {
	for len(history) > 0 {
		h := history[len(history)-1]
		if h.Context != context && (h.Expires == 0 || h.Expires > at.Unix()) {
			break
		}
		history = history[:len(history)-1]
	}
	return history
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
		// Whoever has the file in front of them needs no other step. A name that could not be a
		// context is not repeated in a command: NAME=value is often a password.
		fromFile := ""
		if config.CheckName(name) == nil && strings.IndexFunc(name, unicode.IsControl) < 0 {
			fromFile = "\nfrom a .env file: `coswitch secret import .env -c " + shellWord(name) + "`"
		}
		if len(a.cfg.Order) == 0 {
			return "", fmt.Errorf("there are no contexts yet; %s%s", a.firstContextHint(), fromFile)
		}
		hint := "; `coswitch list` shows them"
		if s := plugins.Closest(name, a.cfg.Order); s != "" {
			hint = ". Did you mean " + s + "?"
		}
		return "", fmt.Errorf("no context %q in %s%s\nto create it, run `coswitch` and press +, or run `coswitch edit`%s", name, a.short(a.cfg.Path), hint, fromFile)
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
	return a.askWhy(name, "switching", "confirm: true", given)
}

// askWhy asks why this terminal switches to what asks it: a context with confirm: true, or a
// production profile or cluster. before is what the question comes before: "switching", or "taking
// its aws lane".
func (a *app) askWhy(what, before, because, given string) (string, error) {
	return a.reasonFor(what+" asks why before "+before+" ("+because+")", given)
}

// reasonFor asks for a reason, after the sentence asks that says who wants one. A reason given already
// is used, and none can be read without a terminal.
func (a *app) reasonFor(asks, given string) (string, error) {
	if given != "" {
		return given, nil
	}
	if !isTerminal() {
		return "", fmt.Errorf("%s; add --reason \"...\"", asks)
	}
	fmt.Fprintln(a.stderr, a.fit(asks+"."))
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
	var reason string
	cmd := &cobra.Command{
		Use:   "set [key=value...]",
		Short: "Change settings in this terminal only, not the saved context",
		Long: `Change settings in this terminal only. The context in the config file stays as
it is; ` + "`coswitch save`" + ` writes the changes into it, ` + "`coswitch back`" + ` undoes them.

An UPPER_CASE key is a variable: API_URL=... . Any other is plugin.key, like
git.email, and the short name works when only one plugin has it (email). key=
with nothing after it unsets the setting here.

With no arguments, set lists every key, its value in this terminal and what it
changes. With a key and no =, it lists what the key can be (installed versions,
Docker contexts, workspaces, namespaces) to pick from.

A tool set to production, such as terraform=live, asks why first, as ` + "`coswitch" + `
lane` + "`" + ` does, once however many there are. --reason answers, and history keeps
it. Variables, namespace= and region= never ask why.

Keys:
` + a.keyHelp(),
		Example:           "  coswitch set API_URL=http://localhost:4000    # sets the variable API_URL",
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
			if !inShell() { // before the reason, as `lane` does
				return a.needShell()
			}
			return a.set(set, order, reason)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, for production (kept in history)")
	return cmd
}

// keyHelp lists every key with what it does, for `coswitch set --help`, within 80 columns.
func (a *app) keyHelp() string {
	var b strings.Builder
	for _, p := range a.reg.List {
		for _, k := range p.Keys() {
			name := a.reg.Said(p.Name() + "." + k.Name)
			for _, line := range wrapSpaces(k.Help, 49) {
				fmt.Fprintf(&b, "  %-28s %s\n", name, line)
				name = ""
			}
		}
	}
	return b.String()
}

func (a *app) set(set map[string]string, order []string, reason string) error {
	cur := a.state.Frame
	saved := a.savedSettings(cur.Context)
	next := terminal.Frame{Context: cur.Context, Set: map[string]string{}, Lanes: maps.Clone(cur.Lanes), Edited: cur.Edited, At: cur.At, Expires: cur.Expires}
	for k, v := range cur.Set {
		next.Set[k] = v
	}
	var header []string
	before := a.rawSettings(cur)
	edited := a.contextChangesFor(cur) // the terminal still has the value from before the context was changed
	next.Over = overAfter(cur, before, order)
	typed := next
	typed.Set = maps.Clone(next.Set)
	for _, k := range order {
		if strings.HasPrefix(k, "secrets.") {
			delete(typed.Set, otherKind(k))
		}
		typed.Set[k] = set[k]
	}
	after := a.rawSettings(typed)
	a.learn(before)
	a.learn(after)
	why, err := a.askTyped(before, after, order, reason)
	if err != nil {
		return err
	}
	next.Reason = why
	// History keeps a switch of a tool, as it does for `lane`, and any change a reason was given for.
	var changed, tool bool
	for _, k := range order {
		v, old, name := after[k], before[k], a.reg.Said(k)
		shown, shownOld := a.word(k, a.shown(after, k), after), a.word(k, a.shown(before, k), before)
		if variable, ok := strings.CutPrefix(k, "env."); ok && keptOnly(before, variable) {
			old = mask // there is a value, though none is written
		}
		n, stale := edited[k]
		if stale {
			old, shownOld = n.had, cmp.Or(n.had, "not set")
		}
		if a.reg.Same(k, v, before) && !stale {
			header = append(header, fmt.Sprintf("%s is already %s in this terminal.", name, shown))
			continue
		}
		shownOld = beside(shownOld, shown)
		changed, tool = true, tool || terminal.LaneOfSetting(k) != terminal.Variables
		if !a.reg.Same(k, v, before) {
			next = next.EditedHere(terminal.LaneOfSetting(k)) // changed by hand, whatever the lane was before
		}
		if strings.HasPrefix(k, "secrets.") {
			delete(next.Set, otherKind(k)) // the newer of the two
		}
		variable, isVariable := strings.CutPrefix(k, "env.")
		// Over a lane's secret, the context's own value is still a change.
		if a.reg.Same(k, v, saved) && !(isVariable && next.Over[variable] && next.Set["secrets."+variable] != "") {
			delete(next.Set, k) // back to the context's own value: not a change any more
		} else {
			next.Set[k] = v
		}
		switch {
		case a.reg.Same(k, v, saved) && cur.Context != "":
			header = append(header, fmt.Sprintf("%s is back to %s, as saved in %s (was %s).", name, shown, cur.Context, shownOld))
		case v == "" && old != "" && a.word(k, "", after) == "not set":
			header = append(header, fmt.Sprintf("Unset %s in this terminal only (was %s).", name, shownOld))
		default:
			header = append(header, fmt.Sprintf("Set %s to %s in this terminal only (was %s).", name, shown, shownOld))
		}
	}
	next = next.Settled()
	move := func(o switchOpts) error {
		err := a.switchTo(next, o)
		if (tool || changed && why != "") && switched(err) {
			a.logHistory("set", next)
		}
		return err
	}
	if maps.Equal(cur.Set, next.Set) {
		// Nothing to change in the settings, but what they drive may have drifted: set it again, and
		// say so only if something was off.
		return move(switchOpts{header: header, quiet: true})
	}
	header = append(header, a.askPlugins(cur, next, saved)...)
	footer := "No context: these settings live in this terminal only. Undo: coswitch back. Keep them as a context: coswitch save NAME"
	if cur.Context != "" && len(next.Set) == 0 {
		footer = fmt.Sprintf("This terminal has %s as saved, with no changes.", cur.Context)
	} else if cur.Context != "" {
		footer = fmt.Sprintf("%s is unchanged in %s. Undo: coswitch back. Keep: coswitch save", cur.Context, a.short(a.cfg.Path))
	}
	foot := []string{footer}
	// `coswitch save` would refuse these, so what keeps them is said instead.
	if names := a.typedOverSecrets(next, cur.Context); cur.Context != "" && len(names) > 0 {
		foot = []string{fmt.Sprintf("%s is unchanged in %s. Undo: coswitch back.", cur.Context, a.short(a.cfg.Path))}
		for _, name := range names {
			if next.Set["env."+name] != "" {
				foot = append(foot, fmt.Sprintf("To keep it: coswitch secret set %s -c %s", name, shellWord(cur.Context)))
			}
		}
	}
	return move(switchOpts{push: true, header: header, footer: foot})
}

// overAfter are the variables of frame cur that stand over a keychain secret once the keys in order are
// set, given what cur resolves to now.
func overAfter(cur terminal.Frame, before config.Settings, order []string) map[string]bool {
	over := maps.Clone(cur.Over)
	if over == nil {
		over = map[string]bool{}
	}
	for _, k := range order {
		if name, ok := strings.CutPrefix(k, "env."); ok {
			if _, set := cur.Set[k]; before["secrets."+name] != "" || set && cur.Over[name] {
				over[name] = true
			}
		} else if name, ok := strings.CutPrefix(k, "secrets."); ok {
			delete(over, name)
		}
	}
	return over
}

// otherKind is the other way a variable can be written: secrets.NAME for env.NAME and back.
func otherKind(key string) string {
	if name, ok := strings.CutPrefix(key, "env."); ok {
		return "secrets." + name
	}
	if name, ok := strings.CutPrefix(key, "secrets."); ok {
		return "env." + name
	}
	return ""
}

// typedOverSecrets are the variables of frame f whose values were typed here and would take a keychain
// secret's place in context into. A lane taken from another context and left as it was has that
// context's values, which its file has already.
func (a *app) typedOverSecrets(f terminal.Frame, into string) []string {
	if f.Lanes[terminal.Variables] != "" {
		return nil
	}
	kept := a.savedSettings(into)
	var taken, theirs config.Settings
	if from := f.Edited[terminal.Variables]; from != "" {
		taken = a.savedSettings(from)
		theirs, _ = a.theirs(from)
	}
	var names []string
	for _, key := range sortedKeys(f.Set) {
		name, ok := strings.CutPrefix(key, "env.")
		if !ok || f.Set[key] == terminal.Absent {
			continue
		}
		if v, has := theirs[key]; has && v == f.Set[key] {
			continue
		}
		if kept["secrets."+name] != "" || taken["secrets."+name] != "" || f.Over[name] {
			names = append(names, name)
		}
	}
	return names
}

// askPlugins lets plugins ask about a set before applying its effect.
func (a *app) askPlugins(cur, next terminal.Frame, saved map[string]string) []string {
	if !isTerminal() {
		return nil
	}
	before, after := cur.SettingsWithOverrides(saved), next.SettingsWithOverrides(saved)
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
		Short: "Put lanes and settings back as this terminal's context has them",
		Long: `Put back what changed in this terminal only: every lane and setting with no
argument, or only the ones named. A lane is variables, git, docker or any other
that ` + "`coswitch plugin`" + ` lists, whether it was switched alone or taken from
another context; a setting is a key, like API_URL. With no argument, it also
goes into the context's folder when the terminal is not in it. A reset brings
what the context says now: naming one the context was changed for after the
switch keeps the changes made here.`,
		Example:           "  coswitch reset    # every lane and setting",
		ValidArgsFunction: a.completeChanged,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			cur := a.state.Frame
			keys, lanes := sortedKeys(cur.Set), sortedKeys(cur.Lanes)
			if len(args) > 0 {
				keys, lanes = nil, nil
				edited := a.contextChangesFor(cur)
				if len(edited) > 0 {
					if p, err := a.planHere(cur); err == nil {
						edited = a.contextChanges(p) // a secret stored again shows only when the keychain is read
					}
				}
				anyEdited := func(match func(key string) bool) bool {
					return slices.ContainsFunc(sortedKeys(edited), match)
				}
				for _, k := range args {
					if lane, of := a.lanePlugins(k); len(of) > 0 {
						if kind, _ := cur.LaneSource(lane); kind == "context" {
							// Nothing of the terminal's own to drop: the switch brings what the context says now.
							if anyEdited(func(key string) bool { return terminal.LaneOfSetting(key) == lane }) {
								continue
							}
							return fmt.Errorf("%s is not changed in this terminal; `coswitch show` lists what is", k)
						}
						lanes = append(lanes, lane)
						continue
					}
					full, err := a.reg.Resolve(k)
					if err != nil {
						return fmt.Errorf("%w\n`coswitch set` lists the settings", err)
					}
					if _, ok := cur.Set[full]; !ok {
						if anyEdited(func(key string) bool { return key == full }) {
							continue
						}
						return fmt.Errorf("%s is not changed in this terminal; `coswitch show` lists what is", full)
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

// backLine is what reset prints for each lane and setting it puts back.
func backLine(what, now, context, was string) string {
	was = beside(was, now)
	if context == "" {
		return fmt.Sprintf("%s is back to %s (was %s).", what, now, was)
	}
	return fmt.Sprintf("%s is back to %s, as saved in %s (was %s).", what, now, context, was)
}

// putBack drops the named lanes and settings from this terminal's frame, or all of them. A reset of
// the whole terminal also goes into the context's folder.
func (a *app) putBack(cur terminal.Frame, lanes, keys []string, all bool) error {
	return a.putBackAs(cur, lanes, keys, all, nil)
}

// savedEither says whether saved sets the variable name, plainly or from the keychain. An empty value is
// set all the same.
func savedEither(saved map[string]string, name string) bool {
	_, plain := saved["env."+name]
	_, kept := saved["secrets."+name]
	return plain || kept
}

// putBackAs is putBack, telling what it did as the report when Here asks for it.
func (a *app) putBackAs(cur terminal.Frame, lanes, keys []string, all bool, report *hereReport) error {
	saved := a.savedSettings(cur.Context)
	next := cur
	var header []string
	a.learn(a.rawSettings(cur))
	raw := a.terminalSettings(cur) // what each was, in this terminal
	a.learn(saved)
	for _, lane := range lanes {
		kind, from := cur.LaneSource(lane)
		was := a.laneValue(lane, raw)
		if kind == "other" {
			was += ", taken from " + from
		}
		next = next.WithoutLane(lane)
		header = append(header, backLine(lane, a.laneValue(lane, saved), cur.Context, was))
	}
	next.Set, next.Over = maps.Clone(next.Set), maps.Clone(next.Over)
	for _, k := range keys {
		if _, ok := next.Set[k]; !ok {
			continue // went with its lane
		}
		delete(next.Set, k)
		if name, ok := strings.CutPrefix(k, "env."); ok {
			// The context's own, whichever way it writes it, and not a secret a lane brought. A plain one
			// goes on standing where that secret did, so the lines of the lane that use it still can.
			if savedEither(saved, name) {
				delete(next.Set, "secrets."+name)
			}
			if _, plain := saved[k]; !plain {
				delete(next.Over, name)
			}
		}
		old := a.word(k, a.shown(raw, k), raw)
		name, _ := strings.CutPrefix(k, "env.")
		if lane := next.Set["secrets."+name]; !savedEither(saved, name) && lane != "" && lane != terminal.Absent {
			// The context has none: what is there again is the secret a lane was taken with.
			from := cmp.Or(next.Lanes[terminal.Variables], next.Edited[terminal.Variables])
			now := a.rawSettings(next)
			header = append(header, fmt.Sprintf("%s is back to %s, as taken from %s (was %s).", a.reg.Said(k), a.word(k, a.shown(now, k), now), from, old))
			continue
		}
		header = append(header, backLine(a.reg.Said(k), a.word(k, a.shown(saved, k), saved), cur.Context, old))
	}
	next = next.Settled()
	if next.Lanes[terminal.Variables] == "" && next.Edited[terminal.Variables] == "" {
		next.Over = nil // no taken lane is left, so nothing reads a secret of one
	}
	footer := []string{}
	if cur.Context != "" && len(next.Set) == 0 && len(next.Lanes) == 0 {
		footer = append(footer, fmt.Sprintf("This terminal has %s as saved, with no changes.", cur.Context))
	}
	if report != nil { // the lanes it lists say what is as saved
		footer = nil
	}
	return a.switchTo(next, switchOpts{push: !cur.SameSelection(next), enter: all, header: header, footer: footer, quiet: len(lanes)+len(keys) == 0, report: report})
}

func (a *app) saveCmd() *cobra.Command {
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "save [name]",
		Short: "Save this terminal's changes to its context, or as a new one",
		Long: `Write this terminal's changes into the config file: into the context this
terminal uses, or, with a name, into a new context that extends it. It prints
each key it writes. With --dry-run, print the proposed changes without saving or
changing this terminal. In a terminal, ask before writing; --yes skips the
question.

A lane switched or taken here (coswitch lane, coswitch take) is saved as the
settings it brought. If it came from a context with confirm: true, the saved
context gets confirm: true too.`,
		Example:           "  coswitch save acme-dev-payments    # a new context from this terminal",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: a.completeContext,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.save(args, dryRun, yes)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview the saved settings; write and change nothing")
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
	if a.cfg.Contexts[target] == nil {
		if err := config.CheckName(target); err != nil {
			return err
		}
	}
	// With no context and nothing changed there is nothing a new context could be made of.
	if cur.Context == "" && len(cur.Set) == 0 && len(cur.Lanes) == 0 && (target == "" || !dryRun && a.cfg.Contexts[target] == nil) {
		return fmt.Errorf("this terminal has no context and nothing changed here, so there is nothing to save yet\nchange something with `coswitch set` first, or add a context with `coswitch edit`")
	}
	if target == "" {
		return fmt.Errorf("this terminal has no context to save into; name a new one, like `coswitch save my-context`")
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
	if err := a.refuseOverSecrets(cur, target, isNew); err != nil {
		return err
	}
	lines := []string{fmt.Sprintf("Saved to %s in %s:", target, a.short(a.cfg.Path))}
	if isNew {
		lines[0] = fmt.Sprintf("Created context %s in %s:", target, a.short(a.cfg.Path))
		if cur.Context != "" {
			lines = append(lines, "  extends: "+cur.Context)
		}
	}
	raw := a.rawSettings(cur)
	a.learn(raw)
	a.learn(saved)
	// A line of a taken lane may read, by its secret's name, what a plain value stands for here. It is
	// saved reading the variable: in the file that name alone would be the terminal's own.
	cur.Set = maps.Clone(cur.Set)
	for k, v := range cur.Set {
		if here, ok := raw[k]; ok && v != terminal.Absent {
			cur.Set[k] = here
		}
	}
	for _, k := range sortedKeys(cur.Set) {
		v := a.word(k, a.shown(raw, k), raw)
		was := a.word(k, a.shown(saved, k), saved)
		if namespaceKey(k) && cur.Set[k] == "" {
			continue // an unset namespace is written below, as the one kubectl uses
		}
		if isNew {
			lines = append(lines, fmt.Sprintf("  %s: %s", a.reg.Said(k), v))
		} else {
			lines = append(lines, fmt.Sprintf("  %s: %s → %s", a.reg.Said(k), was, beside(v, was)))
		}
		if name := a.plainSecret(k, raw); name != "" {
			lines = append(lines, "  "+plainNote(a.reg.Said(k), name))
		}
	}
	nsKey, nsValue := a.namespaceToWrite(cur, saved, target)
	if nsKey != "" {
		written := maps.Clone(raw)
		written[nsKey] = nsValue
		shown := a.shown(written, nsKey)
		if was := a.word(nsKey, a.shown(saved, nsKey), saved); isNew {
			lines = append(lines, fmt.Sprintf("  %s: %s", nsKey, shown))
		} else {
			lines = append(lines, fmt.Sprintf("  %s: %s → %s", nsKey, was, beside(shown, was)))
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
		switch {
		case cur.Set[k] == terminal.Absent:
			parent := cur.Context
			if !isNew {
				parent = a.cfg.Contexts[target].Extends
			}
			if _, inherited := a.savedSettings(parent)[k]; inherited {
				a.cfg.Clear(target, k)
			} else {
				a.cfg.Unset(target, k)
			}
		case !namespaceKey(k) || cur.Set[k] != "": // an unset namespace is written below, as the one kubectl uses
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
	return a.switchTo(next, switchOpts{push: isNew, header: lines, quiet: true})
}

// refuseOverSecrets keeps a value typed for a keychain secret out of the file, where save would write it,
// and says what keeps it. An empty value is no secret, but beside the keychain's in one context it would
// not be the one used, so that is refused too.
func (a *app) refuseOverSecrets(cur terminal.Frame, target string, isNew bool) error {
	into := target
	if isNew {
		into = cur.Context
	}
	var message []string
	var kept []string
	for _, name := range a.typedOverSecrets(cur, into) {
		switch {
		case cur.Set["env."+name] != "":
			kept = append(kept, name)
		case !isNew && a.cfg.Contexts[target].Settings["secrets."+name] != "":
			message = append(message,
				fmt.Sprintf("%s keeps %s in the keychain, so an empty value is not saved over it; nothing was saved", target, name),
				fmt.Sprintf("to stop %s setting it: `coswitch secret rm %s -c %s`", target, name, shellWord(target)),
				"then: coswitch reset "+name)
		}
	}
	if len(kept) > 0 {
		is, it := "is", "the new value"
		if len(kept) > 1 {
			is, it = "are", "the new values"
		}
		message = append(message, fmt.Sprintf("%s %s kept in the keychain, so what was typed here is not written to %s; nothing was saved", strings.Join(kept, ", "), is, a.short(a.cfg.Path)),
			"to keep "+it+":")
		for _, name := range kept {
			message = append(message, fmt.Sprintf("  coswitch secret set %s -c %s", name, shellWord(cur.Context)))
		}
		message = append(message, "then: coswitch reset "+strings.Join(kept, " "))
	}
	if len(message) == 0 {
		return nil
	}
	return errors.New(strings.Join(message, "\n"))
}

func plainNote(setting, name string) string {
	return fmt.Sprintf("note: %s is stored in the file in plain text; `coswitch secret set %s` keeps it in the keychain instead", setting, name)
}

// plainSecret is the variable a secret written into the file is for, "" when setting k is none.
func (a *app) plainSecret(k string, raw config.Settings) string {
	if raw[k] == "" || !a.reg.LooksSecret(k) {
		return ""
	}
	if name, ok := strings.CutPrefix(k, "env."); ok {
		return name
	}
	name, _, _ := strings.Cut(a.reg.Key(k).Changes, ", ")
	if !plugins.IsVariable(name) {
		return ""
	}
	return name
}

func (a *app) backCmd() *cobra.Command {
	var expired bool
	var reason string
	cmd := &cobra.Command{
		Use:   "back",
		Short: "Undo the last switch or change in this terminal",
		Long: `Undo the last switch or change in this terminal.

If it took you into a folder and you are still there, or below it, you go back
to the folder you left. If you have gone elsewhere since, you stay there.
If that brings back a context with confirm: true, a lane taken from one or a
production value, it asks why first.`,
		Example: "  coswitch back",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cur := a.state.Frame
			if expired {
				a.state.Back = pastSteps(a.state.Back, cur.Context, time.Now())
			}
			if len(a.state.Back) == 0 {
				if expired {
					return a.off(cur.Context+" expired; nothing came before it, so coswitch is off in this terminal.", true)
				}
				fmt.Fprintln(a.stderr, "Nothing to go back to in this terminal.")
				return nil
			}
			prev := a.state.Back[len(a.state.Back)-1]
			to := describe(prev)
			if prev.Empty() {
				to = "this terminal as it was before coswitch"
			}
			header := fmt.Sprintf("Back to %s (was %s).", to, describe(cur))
			if expired {
				header = fmt.Sprintf("%s expired; back to %s.", cur.Context, to)
			}
			if err := a.restore(prev, switchOpts{header: []string{header}, undo: true, expired: expired, warn: true}, reason); err != nil {
				if !expired || switched(err) {
					return err
				}
				// An expiry must end the context even when what came before no longer works.
				return a.off(fmt.Sprintf("%s expired, and %s could not be restored (%v), so coswitch is off in this terminal.", cur.Context, describe(prev), err), true)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&expired, "expired", false, "used by the shell hook when a context expires")
	cmd.Flags().StringVar(&reason, "reason", "", "why, when asked (kept in history)")
	_ = cmd.Flags().MarkHidden("expired")
	return cmd
}

// restore is switchTo for back: it asks why first when f brings what asks it. An expiry has nobody to
// ask, so there that is an error.
func (a *app) restore(f terminal.Frame, o switchOpts, reason string) error {
	if !inShell() {
		return a.needShell()
	}
	if err := a.load(); err != nil {
		return err
	}
	cur := a.state.Frame
	if o.expired {
		cur = terminal.Frame{} // what the expiring context had is not this terminal's to keep
	}
	q := a.entering(cur, f)
	if q != nil {
		if o.expired {
			return errors.New(q.why)
		}
		var err error
		if f.Reason, err = a.askWhy(q.what, q.before, q.because, reason); err != nil {
			return err
		}
		// Entering a context again with a new reason gives it its time again, as use does: else it
		// would end at the next prompt.
		if q.what == f.Context && f.Expires != 0 && f.Expires <= time.Now().Unix() {
			f.Expires = 0
			o.footer = a.expiryNote(f.Context, a.state.Back[:len(a.state.Back)-1])
		}
	}
	err := a.switchTo(f, o)
	if q != nil && switched(err) {
		a.logHistory("back", f)
	}
	return err
}

func (a *app) offCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "off",
		Short: "Put back what coswitch changed in this terminal",
		Long: `Put back every variable coswitch changed in this terminal.

If coswitch took you into a folder and you are still there, or below it, you go
back to where you were. If you have gone elsewhere since, you stay there.`,
		Example: "  coswitch off",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.off("coswitch is off in this terminal; every variable is as it was before.", false)
		},
	}
}

func (a *app) pickValue(key string) (string, error) {
	full, err := a.reg.Resolve(key)
	if err != nil {
		return "", err
	}
	if !isTerminal() {
		return "", fmt.Errorf("give a value, as in `coswitch set %s=VALUE`; in a terminal, `coswitch set %s` lists the choices", key, key)
	}
	p, err := a.planHere(a.state.Frame)
	if err != nil {
		return "", err
	}
	items, err := a.choices(full, p.input)
	if err != nil {
		return "", a.scrub(p, err)
	}
	return ui.Pick(full+" in this terminal (now: "+a.word(full, a.shown(p.raw, full), p.raw)+")", full, items, true, a.reg.LooksSecret(full))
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

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
