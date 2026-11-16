package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) showCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show [context] [key=value...]",
		Short: "Show this terminal, or what switching to a context would change",
		Long: `With no context, show what this terminal has: each setting with where it comes from, what
changed here, and anything changed behind coswitch's back.

With a context, show its settings and every variable and file switching to it would change,
without switching.`,
		Example:           "  coswitch show\n  coswitch show -v           # and every variable, in full\n  coswitch show acme-prod\n  coswitch show acme-prod namespace=payments",
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return a.showTerminal(asJSON)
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
	cmd.Flags().BoolVarP(&a.full, "verbose", "v", false, "show values in full, and the variables coswitch sets in this terminal")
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
}

func (a *app) rows(p *plan) []settingRow {
	var out []settingRow
	add := func(k string) {
		r := settingRow{Key: k, Value: p.show(k, p.settings[k]), Note: p.effect.Notes[k]}
		if len(config.Refs(p.raw[k])) > 0 {
			r.Written = p.raw[k] // as written, ${...} shows no value
		}
		if _, ok := p.frame.Set[k]; ok {
			r.Changed, r.Saved = true, p.show(k, p.saved[k])
		}
		out = append(out, r)
	}
	for _, pl := range a.reg.List {
		for _, key := range pl.Keys() {
			if key.Name != plugins.AnyName {
				if _, ok := p.settings[pl.Name()+"."+key.Name]; ok {
					add(pl.Name() + "." + key.Name)
				}
				continue
			}
			for _, k := range sortedKeys(p.settings) {
				if strings.HasPrefix(k, pl.Name()+".") {
					add(k)
				}
			}
		}
	}
	return out
}

func (a *app) printRows(rows []settingRow) {
	var cols [][2]string
	for _, r := range rows {
		left := fmt.Sprintf("%-22s %s", r.Key, show(r.Value))
		var notes []string
		if r.Written != "" {
			notes = append(notes, "= "+r.Written)
		}
		if r.Note != "" {
			notes = append(notes, r.Note)
		}
		if r.Changed {
			notes = append(notes, "changed here, saved: "+orNone(r.Saved))
		}
		cols = append(cols, [2]string{left, strings.Join(notes, ", ")})
	}
	a.columns(cols)
}

func (a *app) showTerminal(asJSON bool) error {
	f := a.state.Frame
	if f.Empty() {
		if asJSON {
			return a.json(map[string]any{"context": nil})
		}
		fmt.Fprintln(a.stderr, "This terminal has no context. `coswitch use NAME` switches it; `coswitch list` shows the contexts.")
		return nil
	}
	p, err := a.plan(f, a.state.BaseLookup(a.lookup), terminalID())
	if err != nil {
		return fmt.Errorf("this terminal is %s, but %v", describe(f), err)
	}
	drift := a.state.Drift(a.lookup)
	var fileDrift []string
	for _, c := range a.fileChanges(p.effect.Files) {
		if !c.removed {
			fileDrift = append(fileDrift, fmt.Sprintf("%s was changed outside coswitch. `coswitch use %s` makes it: %s", a.short(c.Path), f.Context, c.About))
		}
	}
	if asJSON {
		changed := map[string]string{}
		for k, v := range f.Set {
			changed[k] = shownSetting(k, v)
		}
		return a.json(map[string]any{"context": f.Context, "changed_here": changed, "since": time.Unix(f.At, 0),
			"settings": a.rows(p), "drift": append(drift, fileDrift...)})
	}
	head := "This terminal: " + describe(f)
	if f.At > 0 {
		head += ", since " + time.Unix(f.At, 0).Format("15:04")
	}
	if f.Expires > 0 {
		head += ", switches back in " + human(time.Until(time.Unix(f.Expires, 0)))
	}
	fmt.Fprintln(a.stderr, head)
	a.printRows(a.rows(p))
	if a.full {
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
		fmt.Fprintf(a.stderr, "%s %s was changed outside coswitch. `coswitch use %s` sets it again.\n", a.paint("31", "✗"), d, f.Context)
	}
	for _, d := range fileDrift {
		fmt.Fprintf(a.stderr, "%s %s\n", a.paint("31", "✗"), d)
	}
	return nil
}

// showContext prints what switching to f would do, from this terminal, without doing it.
func (a *app) showContext(f terminal.Frame, asJSON bool) error {
	p, err := a.plan(f, a.state.BaseLookup(a.lookup), terminalID())
	if err != nil {
		return err
	}
	sim := a.state.Copy()
	sim.Push(f)
	changes := sim.Apply(p.vars(), dirs(p.effect), a.lookup)
	files := a.fileChanges(p.effect.Files)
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
	a.printRows(a.rows(p))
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
		p, _ = a.plan(a.state.Frame, a.state.BaseLookup(a.lookup), terminalID())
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
					for _, kv := range p.input.Section(pl.Name()) {
						have = append(have, kv[0])
					}
				}
				val := strings.Join(have, " ")
				rows = append(rows, [2]string{fmt.Sprintf("%-22s %s", pl.Name()+"."+k.Name, val), k.Help}, [2]string{"", "example: " + k.Example})
				continue
			}
			full := pl.Name() + "." + k.Name
			val := "-"
			if p != nil && p.settings[full] != "" {
				val = p.show(full, p.settings[full])
				if _, changed := p.frame.Set[full]; changed {
					val += "*"
				}
			}
			rows = append(rows, [2]string{fmt.Sprintf("%-22s %s", full, val), k.Help}, [2]string{"", "changes " + k.Changes})
		}
		a.columns(rows)
	}
	fmt.Fprintln(a.stderr, "\n* changed in this terminal. In values, ${kubernetes.namespace} is another setting and ${HOME} a variable.")
	return nil
}

func (a *app) listCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the contexts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			if asJSON {
				var out []map[string]any
				for _, n := range a.cfg.Order {
					ctx, s, _ := a.cfg.Resolve(n)
					out = append(out, map[string]any{"name": n, "description": ctx.Description, "extends": ctx.Extends,
						"confirm": ctx.Confirm, "settings": s, "current": n == a.state.Context})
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
