package cli

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// here opens Here, the screen of what this terminal points at, and does what the person chose in
// it: switch, put back, make or edit a context, discover.
func (a *app) here(reason string) error {
	if !inShell() { // before the screen opens: choosing a context there could not switch to it
		return a.needShell()
	}
	if err := a.load(); err != nil {
		return err
	}
	for {
		d := &hereData{a: a}
		res, err := ui.Here(d, reason)
		if err != nil {
			return err
		}
		if res.Reason == "" {
			res.Reason = reason
		}
		switch res.Action {
		case ui.HereActionUse:
			return a.useAs(res.Context, nil, res.Reason, d.report("Switched to "+res.Context, res.Context))
		case ui.HereActionTake:
			c := ui.HereContext{Name: res.Context}
			return a.takeAs(res.Lane, res.Context, res.Reason, d.reportLane("Took "+res.Lane+" from "+res.Context, res.Lane, c))
		case ui.HereActionLane:
			c := ui.HereContext{Name: res.Value, Kind: "value"}
			return a.laneAs(res.Lane, res.Value, nil, res.Reason, d.reportLane("Switched "+res.Lane+" alone", res.Lane, c))
		case ui.HereActionSave:
			return a.save([]string{res.Context}, false, true)
		case ui.HereActionReset:
			cur := a.state.Frame
			return a.putBackAs(cur, sortedKeys(cur.Lanes), sortedKeys(cur.Set), true, d.report("Put back "+cur.Context, cur.Context))
		case ui.HereActionNew, ui.HereActionEdit:
			made, waits, err := a.editScreen(res.Context)
			a.tell(err)
			if waits {
				return nil
			}
			if made != "" {
				a.cfg = nil
				if err := a.load(); err != nil {
					return err
				}
				return a.useAs(made, nil, reason, (&hereData{a: a}).report("Switched to "+made, made))
			}
		case ui.HereActionDiscover:
			var exit exitError
			if err := a.discover(discoverOpts{regions: a.cfg.Regions}); err != nil && !errors.As(err, &exit) {
				a.tell(err)
			}
		default:
			return exitError(2)
		}
		a.cfg = nil
		if err := a.load(); err != nil {
			return err
		}
	}
}

// report is what switching to a context, or putting this terminal back to it, will print; nil when
// the lanes cannot be worked out, and the command then prints its own lines.
func (d *hereData) report(title, context string) *hereReport {
	if context == "" {
		return nil
	}
	return d.reportFrame(title, terminal.Frame{Context: context})
}

// reportFrame is report for a context with this terminal's own changes on it, as use key=value has.
func (d *hereData) reportFrame(title string, f terminal.Frame) *hereReport {
	return hereReportFor(title, d.bringFrame(f))
}

// tell prints an error that does not end coswitch: Here opens again after it.
func (a *app) tell(err error) {
	var status exitError
	if err != nil && !errors.As(err, &status) {
		fmt.Fprintln(a.stderr, "coswitch: "+err.Error())
	}
}

// hereData is what Here shows, worked out from this terminal and the config.
type hereData struct {
	quiet bool // for the list `use` prints: run no plugin of the person's and read no secret
	a     *app
	now   *ui.HereTerminal
}

func (d *hereData) Terminal() ui.HereTerminal {
	if d.now == nil {
		t := d.a.hereTerminal(d.quiet)
		d.now = &t
	}
	return *d.now
}

// hereTerminal is this terminal's lanes, each read from the terminal itself and compared with what
// its context says.
func (a *app) hereTerminal(quiet ...bool) ui.HereTerminal {
	f := a.state.Frame
	if f.Empty() {
		return ui.HereTerminal{Lanes: a.bareLanes()}
	}
	t := ui.HereTerminal{Name: f.Context, Production: f.Guarded}
	p, err := a.plan(f, a.state.BaseLookup(a.lookup), terminalID(), quiet...)
	if err != nil {
		t.Problem = err.Error()
		return t
	}
	if p.context != nil && p.context.Confirm {
		t.Production = true
	}
	t.Lanes = a.hereLanes(p, true)
	t.Update = a.update(p, p.changed)
	t.Mix = len(f.Set)+len(f.Lanes) > 0
	t.Putback = t.Mix
	for _, l := range t.Lanes {
		t.Putback = t.Putback || l.Off
	}
	return t
}

// joinShown is a profile's account and role on one line.
func joinShown(value, role string) string {
	if role == "" {
		return value
	}
	return value + "  " + role
}

// Bring is what switching to a context would bring, and for each lane that it would change, what
// this terminal has now.
func (d *hereData) Bring(name string) ui.HereTerminal {
	return d.bringFrame(terminal.Frame{Context: name})
}

func (d *hereData) bringFrame(f terminal.Frame) ui.HereTerminal {
	a := d.a
	t := ui.HereTerminal{Name: f.Context}
	p, err := a.planHere(f)
	if err != nil {
		t.Problem = err.Error()
		return t
	}
	d.bringPlan(&t, p)
	return t
}

// bringPlan fills t with what plan p would make of this terminal.
func (d *hereData) bringPlan(t *ui.HereTerminal, p *plan) {
	a := d.a
	t.Production = p.context != nil && p.context.Confirm
	t.Lanes = a.hereLanes(p, false)
	d.markChanges(t)
	// A switch goes into the context's folder when the terminal is not in it already.
	for i, l := range t.Lanes {
		if l.Label == "folder" {
			t.Lanes[i].Was = ""
			if mv, err := a.folderMove(p); err == nil && mv != nil && mv.was != "" {
				t.Lanes[i].Was = a.short(mv.was)
			}
		}
	}
	// What this terminal has now and the context does not set goes back to what it had before coswitch
	// changed it, which is not always nothing: it is listed with that value, so nothing a switch
	// removes or restores is a surprise.
	vars := map[string][]string{} // setting -> the variables it sets now
	if cur, err := d.planNow(); err == nil {
		for _, v := range cur.vars() {
			vars[v.From] = append(vars[v.From], v.Name)
		}
	}
	before := a.state.BaseLookup(a.lookup)
	for _, l := range d.Terminal().Lanes {
		if slices.ContainsFunc(t.Lanes, func(x ui.HereLane) bool { return x.Label == l.Label }) || l.Label == "folder" { // a switch does not leave the folder
			continue
		}
		gone := ui.HereLane{Key: l.Key, Label: l.Label, Empty: l.Empty, Was: joinShown(l.Value, l.Role)}
		if l.Value == "" { // no cluster is something to leave too
			gone.Was = l.Empty
		}
		plugin, name, _ := strings.Cut(l.Key, ".")
		var from string // the variable the lane is read from
		if names := vars[l.Key]; len(names) > 0 {
			from = names[0]
		} else if plugin == "env" || plugin == "secrets" { // no longer set: its variable goes back
			from = name
		}
		if from != "" {
			gone.Value, _ = before(from)
		} else if reader, ok := a.reg.Get(plugin).(plugins.Reader); ok {
			gone.Value = reader.Now(before, name)
		}
		raw := gone.Value
		whole := a.shortValue(raw)
		gone.Value = plugins.HidePasswords(cmp.Or(from, l.Key), whole)
		hidden := false
		switch {
		case gone.Value == "":
		case sensitiveVar(from, false):
			gone.Value, hidden = mask, true
		case l.Value == mask || a.state.HoldsSecret(from):
			// It takes the place of a secret: shown only where nothing in it can be read two ways.
			gone.Value, hidden = a.said(from, raw, true), true
		}
		if !hidden {
			gone.Whole = partly(gone.Value, whole)
		}
		if !a.part(plugin).goesTo(p, &gone) {
			continue // nobody can say
		}
		if now := joinShown(gone.DisplayValue(), gone.Role); gone.Was == now {
			switch have, _ := a.lookup(from); {
			case hidden && from != "" && have != raw:
				gone.Was = "" // dots look alike: the changes say it moved
			case l.Whole == gone.Whole:
				continue // it is still what it was
			default:
				gone.Was = beside(gone.Was, now)
			}
		}
		t.Lanes = append(t.Lanes, gone)
	}
}

// planNow is the plan of what this terminal has.
func (d *hereData) planNow() (*plan, error) {
	if d.quiet {
		return d.a.planQuiet(d.a.state.Frame)
	}
	return d.a.planHere(d.a.state.Frame)
}

// markChanges gives each lane of t what this terminal has now, when that is different.
func (d *hereData) markChanges(t *ui.HereTerminal) {
	now := map[string]ui.HereLane{}
	for _, l := range d.Terminal().Lanes {
		now[l.Label] = l
	}
	for i, l := range t.Lanes {
		if old, ok := now[l.Label]; ok && (old.DisplayValue() != l.DisplayValue() || old.Role != l.Role || old.Whole != l.Whole) {
			t.Lanes[i].Was = strings.TrimSpace(joinShown(old.Value, old.Role))
			if old.Value == "" {
				t.Lanes[i].Was = old.DisplayValue()
			}
			t.Lanes[i].Was = beside(t.Lanes[i].Was, strings.TrimSpace(joinShown(l.Value, l.Role)))
		}
	}
}

// BringLane is this terminal with one lane taken from a context, or switched by hand to a value of its
// own, and for each lane that changes, what this terminal has now.
func (d *hereData) BringLane(lane string, c ui.HereContext) ui.HereTerminal {
	a := d.a
	cur := a.state.Frame
	t := ui.HereTerminal{Name: cur.Context, Putback: true, Mix: true}
	var next terminal.Frame
	if c.Kind != "" {
		var err error
		if next, err = a.laneFrame(cur, lane, c.Name, nil); err != nil {
			t.Problem = err.Error()
			return t
		}
	} else {
		theirs, err := a.theirs(c.Name)
		if err != nil {
			t.Problem = err.Error()
			return t
		}
		next = cur.WithLane(lane, theirs, a.savedSettings(cur.Context), c.Name)
	}
	plan := a.planHere
	if c.Typed { // it may be half a word: no script of the person's runs with it
		plan = a.planQuiet
	}
	p, err := plan(next)
	if err != nil {
		t.Problem = err.Error()
		return t
	}
	t.Production = p.context != nil && p.context.Confirm || len(a.guardingLanes(next)) > 0
	t.Lanes = a.hereLanes(p, false)
	d.markChanges(&t)
	for i, l := range t.Lanes {
		if l.Label == "folder" {
			t.Lanes[i].Was = "" // a lane switch stays where the terminal is
		}
	}
	return t
}

// Lanes are the lanes that can be switched alone: the ones this terminal or some context has, each with
// what this terminal has for it.
func (d *hereData) Lanes() []ui.HereLane {
	a := d.a
	now := a.terminalSettings(a.state.Frame)
	all := []config.Settings{now}
	for _, n := range a.cfg.Order {
		if _, raw, err := a.cfg.Resolve(n); err == nil {
			all = append(all, raw)
		}
	}
	var out []ui.HereLane
	for _, lane := range a.lanesIn(all...) {
		l := ui.HereLane{Key: lane, Label: lane}
		if slices.Contains(a.lanesIn(now), lane) {
			l.Value = a.laneValue(lane, now)
		}
		out = append(out, l)
	}
	return out
}

// LaneChoices is what a lane can take: the contexts that set it, then the values its plugin lists.
func (d *hereData) LaneChoices(lane string) []ui.HereContext {
	a := d.a
	part, key := a.lanePart(lane), a.leading(lane)
	now := a.rawSettings(a.state.Frame)
	var out []ui.HereContext
	_, all := d.contexts()
	for _, c := range all {
		ctx, raw, err := a.cfg.Resolve(c.Name)
		if err != nil || !slices.ContainsFunc(sortedKeys(raw), func(k string) bool { return terminal.LaneOfSetting(k) == lane && raw[k] != "" }) {
			continue
		}
		c.Production = c.Production && c.Name != a.state.Context // taking the lane back is no new switch to production
		// found by this lane's own values: another lane's would match what is not there
		c.Search = ctx.Description + " " + part.search(raw)
		out = append(out, c)
	}
	if key == "" {
		return out
	}
	base := a.state.BaseLookup(a.lookup)
	items, _ := a.choices(key, &plugins.Input{Settings: now, World: a.world, Base: base, Secret: func(key string) bool { return a.sensitive(now, key) }})
	slices.SortStableFunc(items, func(x, y ui.Item) int { return strings.Compare(x.Value, y.Value) })
	for _, it := range items {
		out = append(out, ui.HereContext{Name: it.Value, Kind: part.kind(), Search: it.Note + " " + part.words(it.Value),
			Production: !a.same(it.Value, now[key]) && a.productionValue(lane, it.Value)}) // `coswitch lane` does not ask for the value the lane already has
	}
	return out
}

// Typed is a value of a lane's own that is typed. AWS and kubectl take what is on this machine, which their
// lists have whole, and a secret one is not typed where it would be drawn.
func (d *hereData) Typed(lane, value string) (ui.HereContext, bool) {
	a := d.a
	key := a.leading(lane)
	if key == "" || lane == "aws" || lane == "kubectl" || a.reg.LooksSecret(key) {
		return ui.HereContext{}, false
	}
	return ui.HereContext{Name: value, Kind: a.lanePart(lane).kind(), Production: a.productionValue(lane, value)}, true
}

// Import says what can make contexts out of what this machine has already, "" for nothing.
func (d *hereData) Import() string {
	if cfg, err := aws.Load(d.a.home); err == nil && len(cfg.Sessions) > 0 {
		return "import from AWS"
	}
	return ""
}

// reportLane is what is printed when Here ends in a lane switch: the lanes as the screen showed them.
func (d *hereData) reportLane(title, lane string, c ui.HereContext) *hereReport {
	return hereReportFor(title, d.BringLane(lane, c))
}

// CheckName says why a name cannot be the new context a mix is saved as: it has a space, which a
// shell would split, or it is a context already (the terminal's own would be saved into, not made).
func (d *hereData) CheckName(name string) string {
	if strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return "a name cannot have a space; try " + strings.Join(strings.Fields(name), "-")
	}
	if d.a.cfg.Contexts[name] != nil {
		return name + " is already a context"
	}
	return ""
}

// Contexts lists the contexts used last that have no number key, and every context with its key.
func (d *hereData) Contexts() (recent, all []ui.HereContext, numbersUnavailable bool) {
	last, all := d.contexts()
	numbers, was, err := d.a.hereNumbers()
	if err != nil {
		d.a.tell(err)
		numbersUnavailable = true
	}
	for i := range all {
		all[i].Number = numbers[all[i].Name]
		all[i].Was = was[all[i].Number]
	}
	for _, c := range last {
		if numbers[c.Name] == 0 && len(recent) < ui.HereNumberKeys {
			recent = append(recent, c)
		}
	}
	return recent, all, numbersUnavailable
}

// Keep records that the person has been told whose a number key now is.
func (d *hereData) Keep(number int) {
	_ = d.a.keepHereNumber(number) // the screen is up: a save that fails only means being told again
}

// contexts lists the contexts used last, then every context, with the five used last first.
func (d *hereData) contexts() (recent, all []ui.HereContext) {
	a := d.a
	byName := map[string]ui.HereContext{}
	for _, n := range a.cfg.Order {
		c := ui.HereContext{Name: n}
		ctx, raw, err := a.cfg.Resolve(n)
		if err != nil {
			byName[n] = c
			continue
		}
		c.Production = ctx.Confirm
		c.Search = ctx.Description
		for _, part := range a.parts() {
			c.Search += " " + part.search(raw)
		}
		byName[n] = c
	}
	for _, n := range a.recentContexts() {
		if c, ok := byName[n]; ok && n != a.state.Context {
			recent = append(recent, c)
		}
	}
	all = append(all, recent[:min(len(recent), ui.HereNumberKeys)]...)
	for _, n := range slices.Sorted(maps.Keys(byName)) {
		if !slices.ContainsFunc(all, func(c ui.HereContext) bool { return c.Name == n }) {
			all = append(all, byName[n])
		}
	}
	return recent, all
}
