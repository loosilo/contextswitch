package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func (a *app) showCmd() *cobra.Command {
	var asJSON, verbose bool
	cmd := &cobra.Command{
		Use:     "show [context] [key=value...]",
		Aliases: []string{"status"},
		Short:   "Show this terminal, or what switching to a context would change",
		Long: `With no context, show what this terminal has: each setting with where it comes
from, what changed here, and anything changed behind coswitch's back. -v adds
every variable it sets.

With a context, show its settings and every variable and file switching to it
would change, without switching.`,
		Example:           "  coswitch show    # what this terminal points at",
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return a.showTerminal(asJSON, verbose)
			}
			if err := a.load(); err != nil {
				return err
			}
			name, err := a.findContext(args[0])
			if err != nil {
				return err
			}
			set, _, err := a.parseAssignments(args[1:])
			if err != nil {
				return err
			}
			return a.showContext(terminal.Frame{Context: name, Set: set}, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON on stdout (secrets masked)")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "show full values, and the variables coswitch sets here")
	return cmd
}

// settingRow is one setting as show prints it.
type settingRow struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Written string `json:"written,omitempty"` // as written, when it uses ${...}
	Note    string `json:"note,omitempty"`
	Changed bool   `json:"changed_here,omitempty"`
	Saved   string `json:"saved,omitempty"`
	From    string `json:"from,omitempty"` // the other context a lane's setting was taken from
	Now     string `json:"now,omitempty"`  // what the context says now, when the terminal has something else
}

func (a *app) rows(p *plan) []settingRow {
	var out []settingRow
	add := func(k string) {
		r := settingRow{Key: k, Value: p.shown(k), Note: p.effect.Notes[k]}
		if w := a.shown(p.raw, k); w != mask && len(config.Refs(w)) > 0 {
			r.Written = w
		}
		if _, ok := p.frame.Set[k]; ok {
			r.Changed, r.Saved, r.From = true, a.shown(p.saved, k), p.frame.Lanes[terminal.LaneOfSetting(k)]
		}
		if l, ok := p.hand[k]; ok {
			r.Value, r.Written, r.Note = joinShown(l.DisplayValue(), l.Role), "", l.Note
		}
		if n, ok := p.changed[k]; ok { // what the terminal has is not what the context says now
			r.Value, r.Written, r.Note, r.Now = joinShown(n.had, n.role), "", n.note, n.now
		}
		out = append(out, r)
	}
	for _, key := range a.written(p) {
		add(key)
	}
	for _, key := range p.dropped() {
		n := p.changed[key]
		out = append(out, settingRow{Key: key, Value: joinShown(n.had, n.role), Note: n.note})
	}
	if n, ok := p.changed[folderKey]; ok {
		wd, _ := os.Getwd()
		out = append(out, settingRow{Key: folderKey, Value: a.short(wd), Note: n.note, Now: n.now})
	}
	return out
}

func (a *app) printRows(p *plan) {
	rows := a.rows(p)
	var cols [][2]string
	for _, r := range rows {
		left := fmt.Sprintf("%-22s %s", a.reg.Said(r.Key), a.word(r.Key, a.shortValue(r.Value), p.settings))
		var notes []string
		saved := func() string {
			said := a.word(r.Key, r.Saved, p.saved)
			if p.raw[r.Key] == p.saved[r.Key] {
				return said // set here to what is saved: nothing hidden differs
			}
			return beside(said, p.shown(r.Key)) // the setting of this terminal, not a value changed by hand
		}
		if r.Written != "" {
			notes = append(notes, "= "+r.Written)
		}
		if r.Note != "" {
			notes = append(notes, r.Note)
		}
		switch {
		case r.From != "":
			notes = append(notes, "from "+r.From+", saved: "+saved())
		case r.Changed:
			notes = append(notes, "changed here, saved: "+saved())
		}
		cols = append(cols, [2]string{left, strings.Join(notes, ", ")})
	}
	a.columns(cols)
}

// showTerminal prints this terminal's settings; verbose adds every variable coswitch sets in it.
func (a *app) showTerminal(asJSON, verbose bool) error {
	if err := a.checkContextsLink(); err != nil {
		return err
	}
	if !asJSON {
		fmt.Fprintf(a.stderr, "Contexts read from %s\n", a.short(config.DefaultPath(a.home)))
	}
	f := a.state.Frame
	if f.Empty() {
		if asJSON {
			return a.json(map[string]any{"context": nil})
		}
		fmt.Fprintln(a.stderr, "This terminal has no context. `coswitch use NAME` switches it; `coswitch list` shows the contexts.")
		return nil
	}
	plan := a.planHere
	if plugins.CannotSwitch() != nil && !verbose {
		plan = a.planQuiet // a plugin asks: the settings are known without running it again, its variables are not
	}
	p, err := plan(f)
	a.sayNameNotes(f, err != nil)
	if err != nil {
		return fmt.Errorf("this terminal is %s, but %v", describe(f), err)
	}
	p.changed = a.contextChanges(p)
	p.hand = a.handChanged(p)
	update := a.update(p, p.changed)
	drift := a.state.Drift(a.lookup)
	outranked := a.outranked(p)
	left := a.leftovers(p, a.lookup)
	overrides := a.overridden(p)
	var fileDrift []string
	for _, c := range a.fileChanges(terminalID(), p.effect.Files) {
		if !c.removed && !a.changedByContext(p, c.Path) {
			fileDrift = append(fileDrift, fmt.Sprintf("%s was changed outside coswitch. `coswitch use %s` makes it: %s", a.short(c.Path), terminal.Quote(f.Context), c.About))
		}
	}
	if asJSON {
		changed := map[string]string{}
		for k := range f.Set {
			changed[k] = a.shown(p.raw, k)
		}
		out := map[string]any{"context": f.Context, "changed_here": changed, "since": time.Unix(f.At, 0),
			"settings": a.rows(p), "lanes": a.laneRows(p), "drift": append(drift, fileDrift...)}
		if len(left) > 0 {
			var names []string
			for _, l := range left {
				names = append(names, l.name)
			}
			out["left_over"] = names
		}
		if all := slices.Concat(outranked, slices.Concat(slices.Collect(maps.Values(overrides))...)); len(all) > 0 {
			slices.Sort(all)
			out["outranked"] = all
		}
		if len(p.effect.Missing) > 0 {
			out["missing"] = p.effect.Missing
		}
		if len(p.effect.Cautions) > 0 {
			out["cautions"] = p.effect.Cautions
		}
		if update != "" {
			out["to_update"] = update
		}
		return a.json(out)
	}
	head := "This terminal: " + describe(f)
	if f.At > 0 {
		head += ", since " + time.Unix(f.At, 0).Format("15:04")
	}
	if f.Expires > 0 {
		head += ", switches back in " + human(time.Until(time.Unix(f.Expires, 0)))
	}
	fmt.Fprintln(a.stderr, head)
	a.printRows(p)
	if l := a.laneSources(p); l != "" {
		fmt.Fprintln(a.stderr, "  lanes: "+l)
	}
	if update != "" {
		a.sayUpdate(update)
	}
	if verbose {
		fmt.Fprintln(a.stderr, "\nVariables coswitch sets here:")
		var rows [][2]string
		for _, v := range a.varsHere(p) {
			var line string
			switch {
			case v.Value == nil:
				line = v.Name + " unset"
			default:
				line = v.Name + "=" + a.said(v.Name, *v.Value, v.Secret)
			}
			rows = append(rows, [2]string{line, a.source(p, v.From)})
		}
		if len(p.effect.Path) > 0 && len(p.changed) == 0 && !slices.Contains(drift, "PATH") {
			base, _ := a.state.BaseLookup(a.lookup)("PATH")
			var first []string
			for _, d := range p.dirs() {
				first = append(first, shownDir(d))
			}
			path := terminal.PrependPath(base, first)
			rows = append(rows, [2]string{"PATH=" + a.shortValue(path), a.pathSource(p)})
		} else if path, ok := a.lookup("PATH"); ok && len(a.state.Path) > 0 {
			var hidden []string
			for i, d := range a.state.Path {
				if i < len(a.state.Hidden) && a.state.Hidden[i] {
					hidden = append(hidden, d)
				}
			}
			rows = append(rows, [2]string{"PATH=" + a.shortValue(*shownPath(&path, hidden)), ""})
		}
		a.columns(rows)
	}
	for _, d := range drift {
		if (slices.Contains(outranked, d) || slices.ContainsFunc(slices.Collect(maps.Values(overrides)), func(names []string) bool { return slices.Contains(names, d) })) && !a.state.Sets(d) {
			continue // use unsets it rather than setting it again: told below
		}
		fmt.Fprintf(a.stderr, "%s %s was changed outside coswitch. `coswitch use %s` sets it again.\n", a.paint("31", "✗"), d, terminal.Quote(f.Context))
	}
	for _, d := range fileDrift {
		fmt.Fprintf(a.stderr, "%s %s\n", a.paint("31", "✗"), d)
	}
	for _, key := range sortedKeys(p.effect.Missing) {
		fmt.Fprintf(a.stderr, "%s %s\n", a.paint("31", "✗"), p.effect.Missing[key])
	}
	a.printCautions(p)
	a.printOutranked(p, outranked, drift)
	for _, key := range slices.Sorted(maps.Keys(overrides)) {
		for _, name := range overrides[key] {
			fmt.Fprintf(a.stderr, "%s %s can override %s.\n", a.paint("31", "✗"), name, a.reg.Label(key))
		}
		fmt.Fprintln(a.stderr, "  To fix: unset "+strings.Join(overrides[key], " "))
	}
	a.warn(a.leftoverLine(left, f.Context, 0))
	return nil
}

func (a *app) printCautions(p *plan) {
	for _, key := range sortedKeys(p.effect.Cautions) {
		fmt.Fprintf(a.stderr, "%s %s\n", a.paint("31", "✗"), p.effect.Cautions[key])
	}
}

// printOutranked warns of each variable that can override the profile, then says what to run.
func (a *app) printOutranked(p *plan, names, changed []string) {
	if len(names) == 0 {
		return
	}
	for _, name := range names {
		if !a.state.Sets(name) || !slices.Contains(changed, name) { // else told as changed outside coswitch
			fmt.Fprintf(a.stderr, "%s %s can override aws.profile.\n", a.paint("31", "✗"), name)
		}
	}
	command, unset := a.outrankedFix(p, names)
	if command != "" {
		fmt.Fprintln(a.stderr, "  To fix: "+command)
	}
	width := 0
	if a.width > 0 {
		width = a.width - len("  To fix: ")
	}
	for _, line := range ui.Unset(unset, width) {
		fmt.Fprintln(a.stderr, "  To fix: "+line)
	}
	// Unsetting what the context sets lasts until the next switch to it.
	var owners []string
	sets := map[string][]string{}
	for _, v := range p.vars() {
		if owner := a.owner(p.frame, v.From); owner != "" && v.Value != nil && slices.Contains(names, v.Name) {
			if sets[owner] == nil {
				owners = append(owners, owner)
			}
			sets[owner] = append(sets[owner], v.Name)
		}
	}
	for _, owner := range owners {
		said := a.fit(fmt.Sprintf("%s sets %s; to stop that:", owner, strings.Join(sets[owner], ", ")))
		fmt.Fprintln(a.stderr, "  "+strings.ReplaceAll(said, "\n", "\n  "))
		fmt.Fprintln(a.stderr, "    coswitch edit "+shellWord(owner)) // whole, to be copied
	}
}

// showContext prints what switching to f would do, from this terminal, without doing it.
func (a *app) showContext(f terminal.Frame, asJSON bool) error {
	p, err := a.planHere(f)
	a.sayNameNotes(f, err != nil)
	if err != nil {
		return err
	}
	p.cd, _ = a.folderMove(p) // a folder that is missing is told by use, which stops there
	sim := a.state.Copy()
	sim.Push(f)
	a.next = &f // the terminal stays where it is, and the addresses said here are those of f
	changes := sim.Apply(p.vars(), p.dirs(), a.lookup)
	files := a.fileChanges(terminalID(), p.effect.Files)
	p.kubeIs = a.kubeAgain(p, files)
	if asJSON {
		var vs []map[string]any
		for _, c := range changes {
			if c.Internal {
				continue
			}
			hidden := func(value *string) *string {
				if value = shownPath(value, c.Hidden); value == nil {
					return nil
				}
				shown := plugins.HidePasswords(c.Name, *value)
				return &shown
			}
			v := map[string]any{"name": c.Name, "from": c.From, "value": hidden(c.New), "was": hidden(c.Old)}
			if sensitiveVar(c.Name, c.Secret) {
				said := func(value *string) string {
					if value != nil {
						if shown, ok := a.valueAddress(c.Name, *value); ok {
							return shown
						}
					}
					return mask
				}
				v["value"], v["was"] = said(c.New), said(c.Old)
			}
			vs = append(vs, v)
		}
		var fs []map[string]any
		for _, c := range files {
			fs = append(fs, map[string]any{"path": c.Path, "removed": c.removed, "created": c.created, "about": c.About})
		}
		out := map[string]any{"context": f.Context, "settings": a.rows(p), "changes": vs, "files": fs}
		if len(p.effect.Cautions) > 0 {
			out["cautions"] = p.effect.Cautions
		}
		return a.json(out)
	}
	head := f.Context
	if p.context.Description != "" {
		head += ": " + p.context.Description
	}
	if p.context.Extends != "" {
		head += " (extends " + p.context.Extends + ")"
	}
	fmt.Fprintln(a.stderr, head)
	a.printRows(p)
	a.printCautions(p)
	if p.context.Folder != "" {
		fmt.Fprintf(a.stderr, "  folder: %s\n", p.context.Folder)
	}
	if p.context.Confirm {
		fmt.Fprintln(a.stderr, "  confirm: asks why before switching, and keeps the reason in history")
	}
	if p.context.Expires > 0 {
		fmt.Fprintf(a.stderr, "  expires: switches back after %s\n", human(p.context.Expires))
	}
	fmt.Fprintln(a.stderr, "\nSwitching this terminal to it would change:")
	for _, l := range p.effect.Logins {
		fmt.Fprintln(a.stderr, "  first, "+l.About)
	}
	a.printChanges(p, changes, files)
	return nil
}

// listKeys prints every key of every plugin, with this terminal's value.
func (a *app) listKeys() error {
	var p *plan
	if !a.state.Frame.Empty() {
		if p, _ = a.planHere(a.state.Frame); p != nil {
			p.changed = a.contextChanges(p)
			p.hand = a.handChanged(p)
		}
	}
	head := "Settings, and their values in this terminal (" + describe(a.state.Frame) + ")."
	fmt.Fprintln(a.stderr, head+" Change one with `coswitch set key=value`.")
	var unasked error
	for _, pl := range a.reg.List {
		fmt.Fprintf(a.stderr, "\n%s  %s\n", a.paint("1", pl.Name()), a.dim(pl.About()))
		var rows [][2]string
		keys := pl.Keys()
		unasked = cmp.Or(unasked, a.reg.Unasked(config.Settings{pl.Name(): ""}))
		for _, k := range keys {
			if k.Name == plugins.AnyName {
				var have []string
				if p != nil {
					for _, setting := range p.input.Section(pl.Name()) {
						have = append(have, setting.Key)
					}
				}
				val := strings.Join(have, " ")
				rows = append(rows, [2]string{fmt.Sprintf("%-22s %s", pl.Name()+"."+k.Name, val), k.Help}, [2]string{"", "example: " + k.Example})
				continue
			}
			full := pl.Name() + "." + k.Name
			val := "-"
			if p != nil && p.settings[full] != "" {
				val = a.shortValue(p.shown(full))
				if _, changed := p.frame.Set[full]; changed {
					val += "*"
				}
			}
			if p != nil {
				if l, ok := p.hand[full]; ok {
					val = joinShown(l.DisplayValue(), l.Role)
				}
				if n, ok := p.changed[full]; ok {
					val = cmp.Or(joinShown(n.had, n.role), "-")
				}
			}
			changes := "changes " + k.Changes
			if a.width > 4 {
				changes = wrapWords(changes, a.width-4) // a long list breaks between names
			}
			rows = append(rows, [2]string{fmt.Sprintf("%-22s %s", a.reg.Said(full), val), k.Help}, [2]string{"", changes})
		}
		a.columns(rows)
	}
	fmt.Fprintln(a.stderr, "\n* changed in this terminal. In values, ${git.email} is another setting and ${HOME} a variable.")
	return unasked
}

func (a *app) listCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List the contexts",
		Example: "  coswitch list",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.checkContextsLink(); err != nil {
				return err
			}
			if err := a.load(); err != nil {
				return err
			}
			if asJSON {
				var out []map[string]any
				for _, n := range a.cfg.Order {
					ctx, s, _ := a.cfg.Resolve(n)
					if err := a.reg.Unasked(s); err != nil {
						return inContext(n, err)
					}
					shown := config.Settings{}
					for k := range s {
						shown[k] = a.shown(s, k)
					}
					out = append(out, map[string]any{"name": n, "description": ctx.Description, "extends": ctx.Extends,
						"confirm": ctx.Confirm, "settings": shown, "current": n == a.state.Context})
				}
				return a.json(out)
			}
			if len(a.cfg.Order) == 0 {
				fmt.Fprintf(a.stderr, "No contexts in %s yet; %s\n", a.short(a.cfg.Path), a.firstContextHint())
				return nil
			}
			var rows [][2]string
			for _, n := range a.cfg.Order {
				ctx, _, _ := a.cfg.Resolve(n)
				mark := " "
				if n == a.state.Context {
					mark = "●"
				}
				name := mark + " " + n
				if ctx.Confirm {
					name += " !"
				}
				rows = append(rows, [2]string{name, ctx.Description})
			}
			if !term.IsTerminal(int(os.Stdout.Fd())) { // piped: names only, one per line
				for _, n := range a.cfg.Order {
					fmt.Fprintln(a.stdout, n)
				}
				return nil
			}
			a.columns(rows)
			fmt.Fprintln(a.stderr, a.dim("  ● this terminal   ! asks why before switching"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON on stdout")
	return cmd
}

func (a *app) json(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *app) checkContextsLink() error {
	if os.Getenv("COSWITCH_CONFIG") != "" {
		return nil
	}
	if _, err := os.Readlink(filepath.Join(config.Dir(a.home), "config.yaml")); err != nil {
		return nil
	}
	path := config.DefaultPath(a.home)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return fmt.Errorf("contexts file %s (saved link target) is missing; run coswitch doctor", a.short(path))
	} else if err != nil {
		return fmt.Errorf("read contexts file %s: %s", a.short(path), a.shortValue(err.Error()))
	}
	return nil
}
