// What Tab offers. `coswitch __complete`, which the shell asks on every Tab, reads files and starts
// nothing: no plugin's program, no tool a plugin would ask, and not the keychain.

package cli

import (
	"cmp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

// readable is what Tab offers from: the file, past any mistake in it.
func (a *app) readable() *config.Config { return config.Readable(config.DefaultPath(a.home)) }

// contextNames are the contexts of the file, each with its description, but for those in skip.
func (a *app) contextNames(skip ...string) []string {
	var out []string
	cfg := a.readable()
	for _, name := range cfg.Order {
		if !slices.Contains(skip, name) {
			out = append(out, name+"\t"+a.shortValue(cfg.Contexts[name].Description))
		}
	}
	return out
}

// completeContexts is for a command that takes a context, then settings typed beside it.
func (a *app) completeContexts(cmd *cobra.Command, args []string, typed string) ([]string, cobra.ShellCompDirective) {
	// Cobra ends what it parses for a Tab with a -- of its own, so only one before the last word was typed.
	dash := cmd.ArgsLenAtDash()
	switch {
	case dash >= 0 && dash < len(args): // the command that run is given: the shell completes files
		return nil, cobra.ShellCompDirectiveDefault
	case len(args) > 0:
		return a.completeSettings(typed)
	}
	return a.contextNames(), cobra.ShellCompDirectiveNoFileComp
}

// completeContext is for a command that takes one context.
func (a *app) completeContext(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return a.contextNames(), cobra.ShellCompDirectiveNoFileComp
}

// completeContextFlag is for --context.
func (a *app) completeContextFlag(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return a.contextNames(), cobra.ShellCompDirectiveNoFileComp
}

// completeLane offers the lanes one value can switch, then the values that are known without asking.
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
		if key := a.leading(args[0]); key != "" {
			if out = a.knownValues(key); len(out) == 0 {
				return nil, cobra.ShellCompDirectiveDefault // a path, say
			}
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeDiff offers a context, then the others.
func (a *app) completeDiff(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 1 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return a.contextNames(args...), cobra.ShellCompDirectiveNoFileComp
}

// completeTake offers the lanes, then the contexts that set the one typed. Where the file has a mistake
// that hides which those are, every context is offered, and take says what is wrong.
func (a *app) completeTake(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	var out []string
	switch {
	case len(args) > 1:
	case len(args) == 0:
		all := a.load() != nil
		for _, lane := range a.laneNames() { // a part no context has cannot be taken
			if all || slices.ContainsFunc(a.cfg.Order, func(n string) bool { return a.hasLane(n, lane) == nil }) {
				out = append(out, lane)
			}
		}
	case a.load() != nil:
		out = a.contextNames()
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

func (a *app) completeKeys(_ *cobra.Command, _ []string, typed string) ([]string, cobra.ShellCompDirective) {
	return a.completeSettings(typed)
}

// completeSettings offers the settings to type as key=value, and after the = the values known for it.
func (a *app) completeSettings(typed string) ([]string, cobra.ShellCompDirective) {
	key, _, valued := strings.Cut(typed, "=")
	if !valued {
		return a.completeKeysEq(), cobra.ShellCompDirectiveNoSpace | cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	if full, err := a.reg.Resolve(key); err == nil {
		for _, v := range a.knownValues(full) {
			out = append(out, key+"="+v)
		}
	}
	if len(out) == 0 {
		return nil, cobra.ShellCompDirectiveDefault // a path, say
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeKeysEq() []string {
	var out []string
	for _, p := range a.reg.List {
		if _, theirs := p.(*plugins.External); theirs {
			out = append(out, p.Name()+"=\t"+"your plugin") // its keys are known only by running it
			continue
		}
		for _, k := range p.Keys() {
			if k.Name != plugins.AnyName {
				out = append(out, a.reg.Said(p.Name()+"."+k.Name)+"=\t"+k.Help)
			}
		}
	}
	for _, name := range a.variableNames("env", "secrets") {
		out = append(out, name+"=\tvariable")
	}
	return out
}

// variableNames are the variables the contexts write under env or secrets, as kinds says: their names
// alone, never a value or the name of a keychain item.
func (a *app) variableNames(kinds ...string) []string {
	var out []string
	for _, ctx := range a.readable().Contexts {
		for key := range ctx.Settings {
			kind, name, _ := strings.Cut(key, ".")
			if slices.Contains(kinds, kind) && plugins.IsVariable(name) {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// completeSecret offers the secrets of the context that secret set and rm would change: the one --context
// names, or this terminal's. With neither, they would change none. It reads the file, not the keychain.
func (a *app) completeSecret(context *string) cobra.CompletionFunc {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		var out []string
		if asked := cmp.Or(*context, a.state.Context); len(args) == 0 && asked != "" {
			a.cfg = a.readable() // findContext reads a part of a name as the command does
			if name, err := a.findContext(asked); err == nil {
				for key := range a.cfg.Contexts[name].Settings {
					if variable, ok := strings.CutPrefix(key, "secrets."); ok && plugins.IsVariable(variable) {
						out = append(out, variable)
					}
				}
			}
		}
		slices.Sort(out)
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

// knownValues are what Tab offers for a setting, each with a note after a tab: what its plugin lists by
// reading files, else what your contexts give it. A value that is, or may hold, a password is left out,
// as is every value of a plugin that is a script, which only running it could tell apart.
func (a *app) knownValues(full string) []string {
	plugin, name, _ := strings.Cut(full, ".")
	var out []string
	switch a.reg.Get(plugin).(type) {
	case *plugins.External, plugins.Env, plugins.Secrets:
		return nil
	case plugins.AWS, plugins.Versions:
		out = a.listed(full)
	case plugins.Kubernetes:
		if name == "context" { // namespaces would take kubectl asking the cluster
			out = a.listed(full)
		}
	}
	if len(out) > 0 || a.reg.LooksSecret(full) {
		return out
	}
	cfg := a.readable()
	for _, n := range cfg.Order {
		v := cfg.Contexts[n].Settings[full]
		if v != "" && !strings.ContainsAny(v, "\t\n") && !strings.Contains(v, "${") &&
			plugins.HidePasswords(full, v) == v && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// listed is what a plugin that only reads files says a setting can be.
func (a *app) listed(full string) []string {
	items, _ := a.choices(full, &plugins.Input{World: a.world, Base: a.state.BaseLookup(a.lookup)})
	var out []string
	for _, it := range items {
		out = append(out, it.Value+"\t"+it.Note)
	}
	return out
}

func (a *app) completeChanged(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	var out []string
	for _, lane := range a.laneNames() {
		if kind, _ := a.state.LaneSource(lane); kind != "context" {
			out = append(out, lane)
		}
	}
	return append(out, sortedKeys(a.state.Set)...), cobra.ShellCompDirectiveNoFileComp
}
