package cli

import (
	"github.com/spf13/cobra"
	"slices"

	"github.com/loosilo/contextswitch/internal/plugins"
)

func (a *app) completeContexts(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 || a.load() != nil {
		return a.completeKeysEq(), cobra.ShellCompDirectiveNoSpace
	}
	var out []string
	for _, n := range a.cfg.Order {
		out = append(out, n+"\t"+a.cfg.Contexts[n].Description)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeLane offers the lanes one value can switch, then the values the lane's plugin lists.
func (a *app) completeLane(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	var out []string
	switch len(args) {
	case 0:
		for _, lane := range a.laneNames() {
			if a.leading(lane) != "" {
				out = append(out, lane)
			}
		}
	case 1:
		key := a.leading(args[0])
		if key == "" || a.load() != nil {
			break
		}
		items, _ := a.choices(key, &plugins.Input{Settings: a.rawSettings(a.state.Frame), World: a.world, Base: a.state.BaseLookup(a.lookup)})
		for _, it := range items {
			out = append(out, it.Value+"\t"+it.Note)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeDiff offers a context, then the others.
func (a *app) completeDiff(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	var out []string
	if len(args) < 2 && a.load() == nil {
		for _, n := range a.cfg.Order {
			if !slices.Contains(args, n) {
				out = append(out, n+"\t"+a.cfg.Contexts[n].Description)
			}
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeTake offers the lanes, then the contexts that set the one typed.
func (a *app) completeTake(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	var out []string
	switch {
	case len(args) > 1 || a.load() != nil:
	case len(args) == 0:
		for _, lane := range a.laneNames() { // a part no context has cannot be taken
			if slices.ContainsFunc(a.cfg.Order, func(n string) bool { return a.hasLane(n, lane) == nil }) {
				out = append(out, lane)
			}
		}
	default:
		lane, _ := a.lanePlugins(args[0])
		for _, n := range a.cfg.Order {
			if a.hasLane(n, lane) == nil {
				out = append(out, n+"\t"+a.cfg.Contexts[n].Description)
			}
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeKeys(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	return a.completeKeysEq(), cobra.ShellCompDirectiveNoSpace
}

func (a *app) completeKeysEq() []string {
	var out []string
	for _, p := range a.reg.List {
		for _, k := range p.Keys() {
			if k.Name != plugins.AnyName {
				out = append(out, a.reg.Said(p.Name()+"."+k.Name)+"=\t"+k.Help)
			}
		}
	}
	return out
}

func (a *app) completeChanged(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	var out []string
	for _, lane := range a.laneNames() {
		if kind, _ := a.state.LaneSource(lane); kind != "context" {
			out = append(out, lane)
		}
	}
	return append(out, sortedKeys(a.state.Set)...), cobra.ShellCompDirectiveNoFileComp
}
