package cli

import (
	"fmt"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// panel opens the panel, and does what the person chose in it: switch, edit the file, discover.
func (a *app) panel() error {
	if err := a.load(); err != nil {
		return err
	}
	start := ""
	for {
		res, err := ui.Panel(panelData{a}, start)
		if err != nil {
			return err
		}
		start = res.Context
		switch res.Action {
		case "use":
			return a.use(res.Context, nil, "")
		case "edit":
			if err := a.editAt(res.Context); err != nil {
				fmt.Fprintln(a.stderr, "coswitch: "+err.Error())
			}
		case "discover":
			if err := a.discover(a.cfg.Regions, false); err != nil {
				fmt.Fprintln(a.stderr, "coswitch: "+err.Error())
			}
		default:
			return nil
		}
		a.cfg = nil
		if err := a.load(); err != nil {
			return err
		}
	}
}

func (a *app) editAt(context string) error {
	line := 0
	if ctx := a.cfg.Contexts[context]; ctx != nil {
		line = ctx.Line
	}
	if !a.cfg.Exists {
		return a.editCmd().RunE(nil, nil)
	}
	return a.edit(a.cfg.Path, a.cfg, line)
}

type panelData struct{ a *app }

func (d panelData) Header() string {
	return fmt.Sprintf("coswitch · this terminal: %s · %s", describe(d.a.state.Frame), d.a.short(d.a.cfg.Path))
}

func (d panelData) Contexts() []ui.PanelContext {
	var out []ui.PanelContext
	for _, n := range d.a.cfg.Order {
		ctx, _, _ := d.a.cfg.Resolve(n)
		out = append(out, ui.PanelContext{Name: n, Description: ctx.Description, Current: n == d.a.state.Context, Confirm: ctx.Confirm})
	}
	return out
}

// Rows lists every key of every plugin for a context, with what the plugins report about it.
func (d panelData) Rows(context string) ([]ui.PanelRow, string) {
	a := d.a
	_, raw, err := a.cfg.Resolve(context)
	if err != nil {
		return nil, err.Error()
	}
	notes := map[string]string{}
	problem := ""
	show := func(k, v string) string { return shownSetting(k, v) }
	if p, err := a.plan(terminal.Frame{Context: context}, a.state.BaseLookup(a.lookup), "panel"); err != nil {
		problem = err.Error()
	} else {
		for k, v := range p.effect.Notes {
			notes[k] = v
		}
		show = p.show
		for k, v := range p.settings {
			if len(config.Refs(raw[k])) > 0 {
				notes[k] = strings.TrimSpace("= " + p.show(k, v) + " " + notes[k])
			}
		}
	}
	var rows []ui.PanelRow
	for _, pl := range a.reg.List {
		for _, k := range pl.Keys() {
			help := k.Help + "; changes " + k.Changes
			if k.Name == plugins.AnyName {
				for _, full := range sortedKeys(raw) {
					if name, ok := strings.CutPrefix(full, pl.Name()+"."); ok {
						rows = append(rows, ui.PanelRow{Plugin: pl.Name(), Key: full, Value: show(full, raw[full]), Note: notes[full], Help: strings.ReplaceAll(help, "NAME", name)})
					}
				}
				continue
			}
			full := pl.Name() + "." + k.Name
			rows = append(rows, ui.PanelRow{Plugin: pl.Name(), Key: full, Value: show(full, raw[full]), Note: notes[full], Help: help})
		}
	}
	return rows, problem
}

func (d panelData) Choices(context, key string) ([]ui.Item, error) {
	a := d.a
	p, err := a.plan(terminal.Frame{Context: context}, a.state.BaseLookup(a.lookup), "panel")
	if err != nil {
		return nil, err
	}
	return a.choices(key, p.input)
}

func (d panelData) Save(context, key, value string) (string, error) {
	a := d.a
	_, raw, _ := a.cfg.Resolve(context)
	old := raw[key]
	a.cfg.Set(context, key, value)
	if err := a.cfg.Save(); err != nil {
		return "", err
	}
	a.cfg = nil
	if err := a.load(); err != nil {
		return "", err
	}
	msg := fmt.Sprintf("Saved %s: %s in %s (was %s).", key, shownSetting(key, value), context, orNone(shownSetting(key, old)))
	if context == a.state.Context {
		msg += " `coswitch use " + context + "` applies it here."
	}
	return msg, nil
}
