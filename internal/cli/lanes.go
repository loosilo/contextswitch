package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// A context has four lanes: aws, kubectl, variables and a folder. The terminal's frame holds what
// differs from its context as settings (Frame.Set); the lane's source is derived from it:
//
//	Frame.Lanes[lane] = X       the lane was taken from context X
//	a key of the lane in Set    the lane was changed by hand
//	neither                     the lane is the terminal's own context's
//
// aws and kubectl are the lanes a terminal can switch alone.
var switchableLanes = []string{"aws", "kubectl"}

// laneOf says which lane a setting belongs to, "" for versions, git and the rest.
func laneOf(key string) string {
	switch plugin, _, _ := strings.Cut(key, "."); plugin {
	case "aws":
		return "aws"
	case "kubernetes":
		return "kubectl"
	case "env", "secrets":
		return "variables"
	}
	return ""
}

// dropLane is f with the lane back at its context's values. Frames in the back stack share maps with
// the one being replaced, so it copies them.
func dropLane(f terminal.Frame, lane string) terminal.Frame {
	set := map[string]string{}
	for k, v := range f.Set {
		if laneOf(k) != lane {
			set[k] = v
		}
	}
	f.Set = set
	f.Lanes = maps.Clone(f.Lanes)
	delete(f.Lanes, lane)
	return f
}

// setLane is f with the lane's settings taken from want, recorded as changes where they differ from
// the context's own saved settings. source is the context want came from, "" when it was typed.
func setLane(f terminal.Frame, lane string, want, saved config.Settings, source string) terminal.Frame {
	f = dropLane(f, lane)
	keys := map[string]bool{}
	for k := range want {
		keys[k] = true
	}
	for k := range saved {
		keys[k] = true
	}
	for k := range keys {
		if laneOf(k) == lane && want[k] != saved[k] {
			f.Set[k] = want[k]
		}
	}
	if source != "" && source != f.Context {
		if f.Lanes == nil {
			f.Lanes = map[string]string{}
		}
		f.Lanes[lane] = source
	}
	return f
}

// laneSource says where a lane's value comes from: "context", "other" (a context it was taken from,
// named) or "hand".
func laneSource(f terminal.Frame, lane string) (kind, from string) {
	if from = f.Lanes[lane]; from != "" {
		return "other", from
	}
	for k := range f.Set {
		if laneOf(k) == lane {
			return "hand", ""
		}
	}
	return "context", f.Context
}

// laneValue is what a lane points at, from the settings that apply: the profile, or the cluster and
// its namespace.
func (a *app) laneValue(lane string, raw config.Settings) string {
	switch lane {
	case "aws":
		return a.word("aws.profile", raw["aws.profile"], "")
	case "kubectl":
		ctx, ns := raw["kubernetes.context"], raw["kubernetes.namespace"]
		if ctx == "" {
			return "none"
		}
		if ns == "" {
			ns = a.clusterNamespace(ctx)
		}
		return ctx + ", namespace " + ns
	}
	return ""
}

// laneMove is what a lane pointed at, and what it points at now: "acme-dev → acme-prod".
func (a *app) laneMove(lane string, before, after config.Settings) string {
	return a.laneValue(lane, before) + " → " + a.laneValue(lane, after)
}

// rawSettings are the settings a frame asks for, before ${...} is filled in.
func (a *app) rawSettings(f terminal.Frame) config.Settings {
	raw := config.Settings{}
	maps.Copy(raw, a.savedSettings(f.Context))
	maps.Copy(raw, f.Set)
	return raw
}

// laneSources says which lane comes from where: "aws from acme-prod; kubectl by hand; variables and
// folder from acme-dev". It is empty when every lane is the context's own.
func laneSources(f terminal.Frame) string {
	var parts, own []string
	for _, lane := range []string{"aws", "kubectl", "variables", "folder"} {
		switch kind, from := laneSource(f, lane); kind {
		case "other":
			parts = append(parts, lane+" from "+from)
		case "hand":
			parts = append(parts, lane+" by hand")
		default:
			own = append(own, lane)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if len(own) > 0 && f.Context != "" {
		list := strings.Join(own, ", ")
		if i := strings.LastIndex(list, ", "); i >= 0 {
			list = list[:i] + " and " + list[i+2:]
		}
		parts = append(parts, list+" from "+f.Context)
	}
	return strings.Join(parts, "; ")
}

// laneRow is one lane in `show --json`: where its value comes from.
type laneRow struct {
	Lane   string `json:"lane"`
	Source string `json:"source"`         // context, other or hand
	From   string `json:"from,omitempty"` // the context it comes from, when it is not by hand
}

func laneRows(f terminal.Frame) []laneRow {
	var out []laneRow
	for _, lane := range []string{"aws", "kubectl", "variables", "folder"} {
		kind, from := laneSource(f, lane)
		out = append(out, laneRow{lane, kind, from})
	}
	return out
}

// guardingLanes says, for each lane of f taken from a context that asks why, "aws comes from
// acme-prod, which asks why", and for each one typed by hand that is production, "kubectl is
// prod-eks, which looks like production".
func (a *app) guardingLanes(f terminal.Frame) []string {
	var parts []string
	for _, lane := range switchableLanes {
		if from := f.Lanes[lane]; from != "" {
			if ctx, _, err := a.cfg.Resolve(from); err == nil && ctx.Confirm {
				parts = append(parts, lane+" comes from "+from+", which asks why")
			}
		} else if kind, _ := laneSource(f, lane); kind == "hand" {
			if value := a.laneProfile(lane, a.rawSettings(f)); a.productionValue(lane, value) {
				parts = append(parts, lane+" is "+value+", which looks like production")
			}
		}
	}
	return parts
}

// laneProfile is the profile or kube context a lane points at.
func (a *app) laneProfile(lane string, raw config.Settings) string {
	if lane == "aws" {
		return raw["aws.profile"]
	}
	return raw["kubernetes.context"]
}

// productionValue says whether a profile or kube context typed by hand is production: a context that
// asks why uses it, or its name (or its account's) says so in a part of its own, as discover reads an
// account's name.
func (a *app) productionValue(lane, value string) bool {
	if value == "" {
		return false
	}
	for _, name := range a.cfg.Order {
		if ctx, raw, err := a.cfg.Resolve(name); err == nil && ctx.Confirm && a.laneProfile(lane, raw) == value {
			return true
		}
	}
	names := []string{value}
	if cfg, err := aws.Load(a.home); err == nil && lane == "aws" && cfg.Profiles[value] != nil {
		names = append(names, cfg.Profiles[value].Account)
	}
	for _, n := range names {
		if production(strings.ReplaceAll(n, "/", "-")) {
			return true
		}
	}
	return false
}

// guardNote says why saving f's mix into target must set confirm: a lane came from a context that
// asks why, and target would not ask by itself. It is empty when nothing needs setting.
func (a *app) guardNote(f terminal.Frame, target string, isNew bool) string {
	own := target
	if isNew {
		own = f.Context // the new context extends it
	}
	if own != "" { // a terminal with no context has none to ask
		if ctx, _, err := a.cfg.Resolve(own); err == nil && ctx.Confirm {
			return ""
		}
	}
	return strings.Join(a.guardingLanes(f), " and ")
}

// sameFrame says whether two frames ask for the same thing, so that switching between them is not
// a step to undo.
func sameFrame(a, b terminal.Frame) bool {
	return a.Context == b.Context && maps.Equal(a.Set, b.Set) && maps.Equal(a.Lanes, b.Lanes)
}

func isLane(name string) bool { return slices.Contains(switchableLanes, name) }

func (a *app) checkLane(name string) error {
	if isLane(name) {
		return nil
	}
	switch name {
	case "variables", "folder":
		return fmt.Errorf("the %s lane comes only with a whole context in this version\n`coswitch list` shows the contexts, and `coswitch use` with one of them brings every lane", name)
	}
	return fmt.Errorf("%q is not a lane you can switch alone; the lanes are aws and kubectl\n`coswitch lane --help` says more", name)
}

func (a *app) laneCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "lane aws|kubectl VALUE [NAMESPACE]",
		Short: "Switch one lane of this terminal alone",
		Long: `Switch one lane of this terminal alone: aws (a profile of ~/.aws/config) or
kubectl (a kube context, and a namespace). The other lanes, the config file and
other terminals stay as they are; ` + "`coswitch reset aws`" + ` puts the lane back and
` + "`coswitch back`" + ` undoes the switch.

kubectl without a namespace uses the cluster's own. A profile or cluster that is
production, because a context with confirm: true uses it or its name says so,
asks why first; the reason is kept in history.`,
		Example: "  coswitch lane aws acme-staging/ReadOnly",
		Args:    a.laneArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.checkLane(args[0]); err != nil {
				return err
			}
			if args[0] == "aws" && len(args) == 3 {
				return fmt.Errorf("aws takes a profile only: coswitch lane aws %s", shellWord(args[1]))
			}
			if err := a.load(); err != nil {
				return err
			}
			if !inShell() {
				return a.needShell()
			}
			namespace := ""
			if len(args) == 3 {
				namespace = args[2]
			}
			return a.laneAs(args[0], args[1], namespace, reason, nil)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, for production (kept in history)")
	return cmd
}

// laneFrame is cur with one lane at a profile or kube context typed by hand. A kube context with no
// namespace uses the cluster's own.
func laneFrame(cur terminal.Frame, saved config.Settings, lane, value, namespace string) terminal.Frame {
	want := maps.Clone(saved)
	if want == nil {
		want = config.Settings{}
	}
	if lane == "aws" {
		want["aws.profile"] = value
	} else {
		want["kubernetes.context"], want["kubernetes.namespace"], want["kubernetes.kubectl_namespace"] = value, "", ""
		if namespace != "" {
			want["kubernetes.namespace"] = namespace
		}
	}
	return setLane(cur, lane, want, saved, "")
}

// laneAs switches one lane to a profile or kube context typed by hand. A production one asks why
// first. report is what Here prints instead of the lines of the command.
func (a *app) laneAs(lane, value, namespace, reason string, report *hereReport) error {
	cur := a.state.Frame
	next := laneFrame(cur, a.savedSettings(cur.Context), lane, value, namespace)
	if a.productionValue(lane, value) && a.laneProfile(lane, a.rawSettings(cur)) != value {
		why, err := a.askWhy(lane+" "+value, "switching", "production", reason)
		if err != nil {
			return err
		}
		next.Reason = why
	}
	head := []string{fmt.Sprintf("Switched %s alone, in this terminal only.", lane),
		"  " + a.laneMove(lane, a.rawSettings(cur), a.rawSettings(next))}
	return a.changeLane("lane", cur, next, head, report)
}

// laneArgs says which of a lane and its value is missing.
func (a *app) laneArgs(_ *cobra.Command, args []string) error {
	switch {
	case len(args) == 0:
		return fmt.Errorf("lane needs a lane, aws or kubectl, and a value for it\n`coswitch lane --help` says more")
	case len(args) == 1 && args[0] == "aws":
		return fmt.Errorf("lane aws needs a profile: coswitch lane aws PROFILE\n`coswitch set aws.profile` lists the profiles to pick from")
	case len(args) == 1 && args[0] == "kubectl":
		return fmt.Errorf("lane kubectl needs a kube context: coswitch lane kubectl CONTEXT [NAMESPACE]\n`coswitch set kubernetes.context` lists the kube contexts to pick from")
	case len(args) == 1:
		return a.checkLane(args[0])
	case len(args) > 3:
		return fmt.Errorf("lane takes a lane, a value and at most a namespace\n`coswitch lane --help` says more")
	}
	return nil
}

func (a *app) takeCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "take aws|kubectl CONTEXT",
		Short: "Take one lane from another context, leaving the others as they are",
		Long: `Take one lane (aws or kubectl) from another context, for this terminal only: the
mix of this terminal's context with one lane of another. coswitch save NAME
keeps the mix as a new context. Taking a lane from a context with confirm: true
asks why before the lane is taken, and keeps the reason in history.`,
		Example:           "  coswitch take kubectl acme-staging",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: a.completeContexts,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.checkLane(args[0]); err != nil {
				return err
			}
			if err := a.load(); err != nil {
				return err
			}
			from, err := a.findContext(args[1])
			if err != nil {
				return err
			}
			if err := a.hasLane(from, args[0]); err != nil {
				return err
			}
			if !inShell() {
				return a.needShell()
			}
			return a.takeAs(args[0], from, reason, nil)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, for a context with confirm: true (kept in history)")
	return cmd
}

// hasLane says whether a context sets anything for a lane, so there is something to take.
func (a *app) hasLane(context, lane string) error {
	_, theirs, err := a.cfg.Resolve(context)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(slices.Collect(maps.Keys(theirs)), func(k string) bool { return laneOf(k) == lane }) {
		return fmt.Errorf("%s sets nothing for %s, so there is nothing to take; `coswitch show %s` lists what it sets", context, lane, shellWord(context))
	}
	return nil
}

// takeAs takes one lane from another context, asking why first when it is production. report is what
// Here prints instead of the lines of the command.
func (a *app) takeAs(lane, from, reason string, report *hereReport) error {
	_, theirs, err := a.cfg.Resolve(from)
	if err != nil {
		return err
	}
	cur := a.state.Frame
	var why string
	if from != cur.Context {
		ctx, _, err := a.cfg.Resolve(from)
		if err != nil {
			return err
		}
		why = reason
		if ctx.Confirm {
			if why, err = a.askWhy(from, "taking its "+lane+" lane", "confirm: true", reason); err != nil {
				return err
			}
		}
	}
	next := setLane(cur, lane, theirs, a.savedSettings(cur.Context), from)
	if why != "" { // a lane from an ordinary context keeps the reason given for production
		next.Reason = why
	}
	head := []string{fmt.Sprintf("Took %s from %s, in this terminal only.", lane, from),
		"  " + a.laneMove(lane, a.rawSettings(cur), a.rawSettings(next))}
	return a.changeLane("take", cur, next, head, report)
}

// changeLane moves this terminal from frame cur to next, for lane and take.
func (a *app) changeLane(command string, cur, next terminal.Frame, head []string, report *hereReport) error {
	foot := "Other lanes and " + a.short(a.cfg.Path) + " are unchanged. Undo: coswitch back"
	if cur.Context != "" {
		foot = cur.Context + "'s other lanes and " + a.short(a.cfg.Path) + " are unchanged. Undo: coswitch back"
	}
	if err := a.switchTo(command, next, switchOpts{push: !sameFrame(cur, next), header: head, footer: []string{a.fit(foot)}, report: report}); err != nil {
		return err
	}
	a.logHistory(command, next)
	return nil
}

// wrapWords wraps at spaces, so that a name is not cut at its hyphen. A text with a word longer than
// the line has to be cut somewhere, and then fills each line.
func wrapWords(s string, width int) string {
	for _, word := range strings.Fields(s) {
		if ansi.StringWidth(word) > width {
			return ansi.Wrap(s, width, "")
		}
	}
	return strings.Join(wrapSpaces(s, width), "\n")
}

// fit breaks a line at its spaces to the terminal's width, so a long context name does not make the
// terminal wrap it in the middle of a word. Where output is not read in a terminal it is left whole.
func (a *app) fit(s string) string {
	if a.width <= 0 {
		return s
	}
	return wrapWords(s, a.width)
}

// clusterNamespace is the namespace kubectl uses on a kube context that is given none: the context's own
// in the kubeconfig, and "default" only when it has none either.
func (a *app) clusterNamespace(context string) string {
	kubeconfig, _ := a.state.BaseLookup(a.lookup)("KUBECONFIG")
	if ns := kube.Read(plugins.SharedKubeconfigs(kubeconfig, a.world)).Contexts[context].Namespace; ns != "" {
		return ns
	}
	return "default"
}
