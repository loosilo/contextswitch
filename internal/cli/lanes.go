package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// A lane is one part of a context: its variables, its git identity, its Docker context, its cloud account,
// a tool of the person's own. The terminal's frame holds what differs from its context as settings
// (Frame.Set); the lane's source is derived from it:
//
//	Frame.Lanes[lane] = X       the lane was taken from context X
//	a key of the lane in Set    the lane was changed by hand
//	neither                     the lane is the terminal's own context's
//
// Any lane can be switched alone. The folder is the context's own, and comes only with it.

// laneMove is a switched lane's report: its title, and what it pointed at and points at now,
// "acme-dev → acme-prod". Variables have no one value to tell; their own lines follow.
func (a *app) laneMove(title, lane string, before, after config.Settings) []string {
	a.learn(before)
	a.learn(after)
	if lane == terminal.Variables {
		return []string{title}
	}
	was := a.laneValue(lane, before)
	now := a.laneValue(lane, after)
	if !maps.Equal(before, after) {
		now = beside(now, was)
	}
	lines := []string{title, "  " + was + " → " + now}
	var gone []string
	for _, k := range sortedKeys(before) {
		if terminal.LaneOfSetting(k) == lane && k != a.leading(lane) && !namespaceKey(k) && before[k] != "" && after[k] == "" {
			gone = append(gone, a.reg.Label(k)+" "+a.shown(before, k))
		}
	}
	if len(gone) > 0 {
		lines = append(lines, "  cleared: "+strings.Join(gone, ", "))
	}
	return lines
}

// rawSettings are the settings a frame asks for, before ${...} is filled in.
func (a *app) rawSettings(f terminal.Frame) config.Settings {
	return f.SettingsWithOverrides(a.savedSettings(f.Context))
}

// laneSources says which lane comes from where: "aws from acme-prod; git by hand; variables and
// folder from acme-dev". It is empty when every lane is the context's own.
func (a *app) laneSources(p *plan) string {
	f := p.frame
	var parts, own []string
	for _, lane := range a.lanesOf(p) {
		switch kind, from := f.LaneSource(lane); kind {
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

// lanesOf are the lanes plan p has: of its context, of what was changed here, and its folder.
func (a *app) lanesOf(p *plan) []string {
	out := a.lanesIn(p.saved, p.raw)
	for lane := range p.frame.Lanes {
		if !slices.Contains(out, lane) {
			out = append(out, lane) // it was taken from a context that says nothing for it any more
		}
	}
	if p.context != nil && p.context.Folder != "" {
		out = append(out, "folder")
	}
	return out
}

// laneRow is one lane in `show --json`: where its value comes from.
type laneRow struct {
	Lane   string `json:"lane"`
	Source string `json:"source"`         // context, other or hand
	From   string `json:"from,omitempty"` // the context it comes from, when it is not by hand
}

func (a *app) laneRows(p *plan) []laneRow {
	out := []laneRow{}
	for _, lane := range a.lanesOf(p) {
		kind, from := p.frame.LaneSource(lane)
		out = append(out, laneRow{lane, kind, from})
	}
	return out
}

// laneGuard is a lane of a frame that asks why: taken from a context that does, or typed by hand as
// production.
type laneGuard struct {
	lane string
	from string // the context it was taken from, "" for a value typed by hand
	key  string // of a value typed by hand: the setting that holds it
	why  string // "aws comes from acme-prod, which asks why"
}

// laneGuards are the lanes of f that ask why, whether or not a value of them was changed since.
func (a *app) laneGuards(f terminal.Frame) []laneGuard {
	var out []laneGuard
	raw := a.rawSettings(f)
	for _, lane := range a.laneNames() {
		from := f.Lanes[lane]
		if from == "" {
			from = f.Edited[lane]
		}
		if a.confirms(from) {
			out = append(out, laneGuard{lane: lane, from: from, why: lane + " comes from " + from + ", which asks why"})
			continue
		}
		if kind, _ := f.LaneSource(lane); kind == "hand" {
			if key := a.leading(lane); key != "" && a.productionValue(lane, raw[key]) {
				out = append(out, laneGuard{lane: lane, key: key, why: lane + " is " + a.shown(raw, key) + ", which looks like production"})
			}
		}
	}
	return out
}

// guardingLanes says why, for each lane of f that asks it.
func (a *app) guardingLanes(f terminal.Frame) []string {
	var parts []string
	for _, g := range a.laneGuards(f) {
		parts = append(parts, g.why)
	}
	return parts
}

// confirms says whether a context asks why.
func (a *app) confirms(context string) bool {
	if context == "" {
		return false
	}
	ctx, _, err := a.cfg.Resolve(context)
	return err == nil && ctx.Confirm
}

// question is what a terminal is asked before it goes back: askWhy's words, and why in a sentence for
// where nobody can be asked.
type question struct{ what, before, because, why string }

// entering is the question for going from cur to f, nil when f brings nothing that asks why and that
// cur does not have already.
func (a *app) entering(cur, f terminal.Frame) *question {
	if f.Context != cur.Context && a.confirms(f.Context) {
		return &question{f.Context, "switching", "confirm: true", f.Context + " asks why"}
	}
	for _, g := range a.laneGuards(f) {
		if g.from != "" {
			if g.from != cur.Context && cur.Lanes[g.lane] != g.from && cur.Edited[g.lane] != g.from {
				return &question{g.from, "taking its " + g.lane + " lane", "confirm: true", g.why}
			}
			continue
		}
		raw := a.rawSettings(f)
		if !a.same(a.rawSettings(cur)[g.key], raw[g.key]) {
			a.learn(raw)
			return &question{g.lane + " " + a.shown(raw, g.key), "switching", "production", g.why}
		}
	}
	return nil
}

// productionValue says whether a lane's value typed by hand is production: only contexts that ask why use
// it, or its name (or another it has) says so in a part of its own, as discover reads an account's name. An
// email or a Docker engine that production shares with the rest says nothing.
func (a *app) productionValue(lane, value string) bool {
	if value == "" {
		return false
	}
	key := a.leading(lane)
	guarded := false
	for _, name := range a.cfg.Order {
		if ctx, raw, err := a.cfg.Resolve(name); err == nil && a.same(raw[key], value) {
			if !ctx.Confirm {
				guarded = false
				break
			}
			guarded = true
		}
	}
	return guarded || a.looksProduction(lane, value)
}

// same says whether two values of a setting are one: a shell fills in the ~ that the file keeps.
func (a *app) same(x, y string) bool {
	return plugins.ExpandHome(x, a.home) == plugins.ExpandHome(y, a.home)
}

// looksProduction says whether a value's name, or another it has, says it is production.
func (a *app) looksProduction(lane, value string) bool {
	words := strings.NewReplacer("/", "-", ":", "-")
	return production(words.Replace(value)) || production(words.Replace(a.lanePart(lane).production(value)))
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

// lane is the lane a person named, by its name or its plugin's.
func (a *app) lane(typed string) (string, error) {
	if name, of := a.lanePlugins(typed); len(of) > 0 {
		return name, nil
	}
	if typed == "folder" {
		return "", fmt.Errorf("the folder comes only with a whole context\n`coswitch use` with a context's name brings it")
	}
	hint := "the lanes are " + strings.Join(a.laneNames(), ", ")
	if near := plugins.Closest(typed, a.laneNames()); near != "" {
		hint = "did you mean " + near + "?"
	}
	return "", fmt.Errorf("%q is not a lane; %s\n`coswitch plugin` lists them", typed, hint)
}

func (a *app) laneCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "lane LANE VALUE",
		Short: "Switch one lane of this terminal alone",
		Long: `Switch one lane of this terminal alone: docker, terraform, git, aws, kubectl or
any other that ` + "`coswitch plugin`" + ` lists, to a value of your own. The other lanes,
the config file and other terminals stay as they are; ` + "`coswitch reset LANE`" + ` puts
it back and ` + "`coswitch back`" + ` undoes the switch.

A value that is production, because only contexts with confirm: true use it or
its name says so, asks why first; the reason is kept in history. kubectl takes a
namespace after the kube context, and uses the cluster's own without one.`,
		Example:           "  coswitch lane docker colima",
		Args:              a.laneArgs,
		ValidArgsFunction: a.completeLane,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			lane, err := a.lane(args[0])
			if err != nil {
				return err
			}
			if _, err := a.laneFrame(a.state.Frame, lane, args[1], args[2:]); err != nil {
				return err
			}
			if !inShell() {
				return a.needShell()
			}
			return a.laneAs(lane, args[1], args[2:], reason, nil)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, for production (kept in history)")
	return cmd
}

// laneFrame is cur with one lane at a value typed by hand.
func (a *app) laneFrame(cur terminal.Frame, lane, value string, more []string) (terminal.Frame, error) {
	saved := a.savedSettings(cur.Context)
	want := maps.Clone(saved)
	if err := a.lanePart(lane).typed(want, value, more); err != nil {
		return cur, err
	}
	return cur.WithLane(lane, want, saved, ""), nil
}

// askTyped asks why before values typed by hand take a terminal from the settings before to after, for
// each of keys that is a lane's value, production, and not in before. It asks once, naming them all. It
// returns the reason for this move: the one given, or answered. `lane`, `set`, `use` and `run` ask here.
func (a *app) askTyped(before, after config.Settings, keys []string, given string) (string, error) {
	var asked []string
	for _, key := range keys {
		lane := terminal.LaneOfSetting(key)
		if key == a.leading(lane) && a.productionValue(lane, after[key]) && !a.same(before[key], after[key]) {
			asked = append(asked, key)
		}
	}
	if len(asked) > 0 {
		a.learn(after) // which of them is a secret; it can run a person's own plugin, so only for a question
	}
	var what []string
	for _, key := range asked {
		what = append(what, terminal.LaneOfSetting(key)+" "+a.shown(after, key))
	}
	switch last := len(what) - 1; last {
	case -1:
		return given, nil
	case 0:
		return a.askWhy(what[0], "switching", "production", given)
	default:
		all := strings.Join(what[:last], ", ") + " and " + what[last]
		return a.reasonFor(all+" ask why before switching (production)", given)
	}
}

// askNamed asks why for `use` and `run`, which name a context and may have values typed beside it. A
// context that asks does so itself, once; with any other, the values are asked about.
func (a *app) askNamed(name, given string, before, after config.Settings, keys []string) (string, error) {
	why, err := a.askReason(name, given)
	if err != nil || a.confirms(name) {
		return why, err
	}
	return a.askTyped(before, after, keys, given)
}

// laneAs switches one lane to a value typed by hand. A production one asks why first. report is what
// Here prints instead of the lines of the command.
func (a *app) laneAs(lane, value string, more []string, reason string, report *hereReport) error {
	cur := a.state.Frame
	next, err := a.laneFrame(cur, lane, value, more)
	if err != nil {
		return err
	}
	why, err := a.askTyped(a.rawSettings(cur), a.rawSettings(next), []string{a.leading(lane)}, reason)
	if err != nil {
		return err
	}
	if why != "" {
		next.Reason = why
	}
	head := a.laneMove(fmt.Sprintf("Switched %s alone, in this terminal only.", lane), lane, a.terminalSettings(cur), a.rawSettings(next))
	return a.changeLane("lane", cur, next, head, report)
}

// laneArgs says which of a lane and its value is missing, or that the lane takes none.
func (a *app) laneArgs(_ *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("lane needs a name and a value for it, as in `coswitch lane docker colima`\n`coswitch plugin` lists the lanes")
	}
	lane, err := a.lane(args[0])
	if err != nil {
		return err
	}
	if lane == terminal.Variables {
		return fmt.Errorf("a variable is set by its name: coswitch set NAME=value\n`coswitch take variables CONTEXT` takes all of another context's")
	}
	key := a.leading(lane)
	if key == "" {
		_, of := a.lanePlugins(lane)
		var keys []string
		for _, k := range a.reg.Get(of[0]).Keys() {
			keys = append(keys, k.Name)
		}
		return fmt.Errorf("%s has %s; change one with `coswitch set %s=VALUE`", lane, strings.Join(keys, ", "), keys[0])
	}
	if len(args) == 1 {
		return fmt.Errorf("lane %s needs a value: coswitch lane %s VALUE\n`coswitch set %s` lists what it can be", lane, lane, key)
	}
	return nil
}

func (a *app) takeCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "take LANE CONTEXT",
		Short: "Take one lane from another context, leaving the others as they are",
		Long: `Take one lane from another context, for this terminal only: its variables, git,
docker, terraform, aws, kubectl or any other that ` + "`coswitch plugin`" + ` lists. The
terminal then has a mix, and coswitch save NAME keeps it as a new context.
Taking a lane from a context with confirm: true asks why first, and keeps the
reason in history.`,
		Example:           "  coswitch take variables acme-staging",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: a.completeTake,
		RunE: func(cmd *cobra.Command, args []string) error {
			lane, err := a.lane(args[0])
			if err != nil {
				return err
			}
			if err := a.load(); err != nil {
				return err
			}
			from, err := a.findContext(args[1])
			if err != nil {
				return err
			}
			if err := a.hasLane(from, lane); err != nil {
				return err
			}
			if !inShell() {
				return a.needShell()
			}
			return a.takeAs(lane, from, reason, nil)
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
	if !slices.ContainsFunc(slices.Collect(maps.Keys(theirs)), func(k string) bool { return terminal.LaneOfSetting(k) == lane }) {
		return fmt.Errorf("%s sets nothing for %s, so there is nothing to take; `coswitch show %s` lists what it sets", context, lane, shellWord(context))
	}
	return nil
}

// theirs is what a context has for this terminal to take. ${context} in it stays the name of that context.
func (a *app) theirs(from string) (config.Settings, error) {
	_, raw, err := a.cfg.Resolve(from)
	if err != nil || from == a.state.Context {
		return raw, err
	}
	out := config.Settings{}
	for k, v := range raw {
		out[k] = config.Named(v, from)
	}
	return out, nil
}

// takeAs takes one lane from another context, asking why first when it is production. report is what
// Here prints instead of the lines of the command.
func (a *app) takeAs(lane, from, reason string, report *hereReport) error {
	theirs, err := a.theirs(from)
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
	next := cur.WithLane(lane, theirs, a.savedSettings(cur.Context), from)
	if why != "" { // a lane from an ordinary context keeps the reason given for production
		next.Reason = why
	}
	head := a.laneMove(fmt.Sprintf("Took %s from %s, in this terminal only.", lane, from), lane, a.terminalSettings(cur), a.rawSettings(next))
	return a.changeLane("take", cur, next, head, report)
}

// changeLane moves this terminal from frame cur to next, for lane and take.
func (a *app) changeLane(command string, cur, next terminal.Frame, head []string, report *hereReport) error {
	foot := "Other lanes and " + a.short(a.cfg.Path) + " are unchanged. Undo: coswitch back"
	if cur.Context != "" {
		foot = cur.Context + "'s other lanes and " + a.short(a.cfg.Path) + " are unchanged. Undo: coswitch back"
	}
	err := a.switchTo(next, switchOpts{push: !cur.SameSelection(next), header: head, footer: []string{a.fit(foot)}, report: report})
	if switched(err) {
		a.logHistory(command, next)
	}
	return err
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
