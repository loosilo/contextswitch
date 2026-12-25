package cli

import (
	"encoding/json"
	"fmt"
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
}

func (a *app) rows(p *plan) []settingRow {
	var out []settingRow
	add := func(k string) {
		r := settingRow{Key: k, Value: p.shown(k, p.settings[k]), Note: p.effect.Notes[k]}
		if w := a.writtenSetting(k, p.frame.Context, p.raw); w != mask && len(config.Refs(w)) > 0 {
			r.Written = w
		}
		if _, ok := p.frame.Set[k]; ok {
			r.Changed, r.Saved, r.From = true, p.shown(k, p.saved[k]), p.frame.Lanes[terminal.LaneOfSetting(k)]
		}
		out = append(out, r)
	}
	a.reg.Each(p.settings, func(_ plugins.Plugin, _ plugins.Key, full string) {
		if _, ok := p.settings[full]; ok {
			add(full)
		}
	})
	return out
}

func (a *app) printRows(p *plan) {
	rows := a.rows(p)
	kubeContext, savedContext := p.settings["kubernetes.context"], p.saved["kubernetes.context"]
	var cols [][2]string
	for _, r := range rows {
		left := fmt.Sprintf("%-22s %s", r.Key, a.word(r.Key, r.Value, kubeContext))
		var notes []string
		if r.Written != "" {
			notes = append(notes, "= "+r.Written)
		}
		if r.Note != "" {
			notes = append(notes, r.Note)
		}
		switch {
		case r.From != "":
			notes = append(notes, "from "+r.From+", saved: "+a.word(r.Key, r.Saved, savedContext))
		case r.Changed:
			notes = append(notes, "changed here, saved: "+a.word(r.Key, r.Saved, savedContext))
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
	p, err := a.planHere(f)
	if err != nil {
		return fmt.Errorf("this terminal is %s, but %v", describe(f), err)
	}
	drift := a.state.Drift(a.lookup)
	outranked := a.outranked(p)
	var fileDrift []string
	for _, c := range a.fileChanges(terminalID(), p.effect.Files) {
		if !c.removed {
			fileDrift = append(fileDrift, fmt.Sprintf("%s was changed outside coswitch. `coswitch use %s` makes it: %s", a.short(c.Path), terminal.Quote(f.Context), c.About))
		}
	}
	if asJSON {
		changed := map[string]string{}
		for k, v := range f.Set {
			changed[k] = shownSetting(k, v)
		}
		out := map[string]any{"context": f.Context, "changed_here": changed, "since": time.Unix(f.At, 0),
			"settings": a.rows(p), "lanes": laneRows(f), "drift": append(drift, fileDrift...)}
		if len(outranked) > 0 {
			out["outranked"] = outranked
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
	if l := laneSources(f); l != "" {
		fmt.Fprintln(a.stderr, "  lanes: "+l)
	}
	if verbose {
		fmt.Fprintln(a.stderr, "\nVariables coswitch sets here:")
		var rows [][2]string
		for _, v := range p.vars() {
			line := v.Name + "=" + mask
			switch {
			case v.Value == nil:
				line = v.Name + " unset"
			case !v.Secret:
				line = v.Name + "=" + a.shortValue(*v.Value)
			}
			rows = append(rows, [2]string{line, a.source(p, v.From)})
		}
		if len(p.effect.Path) > 0 {
			base, _ := a.state.BaseLookup(a.lookup)("PATH")
			path := terminal.PrependPath(base, dirs(p.effect))
			rows = append(rows, [2]string{"PATH=" + a.shortValue(path), a.pathSource(p)})
		}
		a.columns(rows)
	}
	for _, d := range drift {
		if slices.Contains(outranked, d) && !a.state.Sets(d) {
			continue // use unsets it rather than setting it again: told below
		}
		fmt.Fprintf(a.stderr, "%s %s was changed outside coswitch. `coswitch use %s` sets it again.\n", a.paint("31", "✗"), d, terminal.Quote(f.Context))
	}
	for _, d := range fileDrift {
		fmt.Fprintf(a.stderr, "%s %s\n", a.paint("31", "✗"), d)
	}
	a.printOutranked(p, outranked, drift)
	return nil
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
	if err != nil {
		return err
	}
	p.cd, _ = a.folderMove(p) // a folder that is missing is told by use, which stops there
	sim := a.state.Copy()
	sim.Push(f)
	changes := sim.Apply(p.vars(), dirs(p.effect), a.lookup)
	files := a.fileChanges(terminalID(), p.effect.Files)
	if asJSON {
		var vs []map[string]any
		for _, c := range changes {
			if c.Internal {
				continue
			}
			v := map[string]any{"name": c.Name, "from": c.From, "value": c.New, "was": c.Old}
			if sensitiveVar(c.Name, c.Secret) {
				v["value"], v["was"] = mask, mask
			}
			vs = append(vs, v)
		}
		var fs []map[string]any
		for _, c := range files {
			fs = append(fs, map[string]any{"path": c.Path, "removed": c.removed, "created": c.created, "about": c.About})
		}
		return a.json(map[string]any{"context": f.Context, "settings": a.rows(p), "changes": vs, "files": fs})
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
		p, _ = a.planHere(a.state.Frame)
	}
	head := "Settings, and their values in this terminal (" + describe(a.state.Frame) + ")."
	fmt.Fprintln(a.stderr, head+" Change one with `coswitch set key=value`.")
	for _, pl := range a.reg.List {
		fmt.Fprintf(a.stderr, "\n%s  %s\n", a.paint("1", pl.Name()), a.dim(pl.About()))
		var rows [][2]string
		for _, k := range pl.Keys() {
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
				val = p.shown(full, p.settings[full])
				if _, changed := p.frame.Set[full]; changed {
					val += "*"
				}
			}
			changes := "changes " + k.Changes
			if a.width > 4 {
				changes = wrapWords(changes, a.width-4) // a long list breaks between names
			}
			rows = append(rows, [2]string{fmt.Sprintf("%-22s %s", full, val), k.Help}, [2]string{"", changes})
		}
		a.columns(rows)
	}
	fmt.Fprintln(a.stderr, "\n* changed in this terminal. In values, ${kubernetes.namespace} is another setting and ${HOME} a variable.")
	return nil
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
					shown := config.Settings{} // s stays as written: each value is expanded against it
					for k := range s {
						shown[k] = a.writtenSetting(k, n, s)
					}
					out = append(out, map[string]any{"name": n, "description": ctx.Description, "extends": ctx.Extends,
						"confirm": ctx.Confirm, "settings": shown, "current": n == a.state.Context})
				}
				return a.json(out)
			}
			if len(a.cfg.Order) == 0 {
				fmt.Fprintf(a.stderr, "No contexts in %s yet. `coswitch discover` creates them from your AWS accounts; `coswitch edit` opens the file.\n", a.short(a.cfg.Path))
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
