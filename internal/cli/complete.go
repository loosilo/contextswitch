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
	return sortedKeys(a.state.Set), cobra.ShellCompDirectiveNoFileComp
}
