package cli

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// Every plugin's settings are a part of a context, and every command and the screen treat all parts
// alike: they are shown, checked, taken, switched alone and put back by the same code, which is plainPart
// and this file. A tool written in YAML gets all of it with no code. Two built-in parts know more than
// their settings say, and add it here: part_aws.go and part_kubernetes.go.
type part interface {
	kind() string                                                  // what a value of it is, on the screen: "role"
	lanes(p *plan, live bool) []ui.HereLane                        // its lanes, as plan p has them
	now() []ui.HereLane                                            // its lanes in a terminal with no context
	value(raw config.Settings) string                              // what it points at, in one line
	word(key string, raw config.Settings) string                   // what an empty setting is called, "" for "not set"
	typed(want config.Settings, value string, more []string) error // `coswitch lane PART value more`
	search(raw config.Settings) string                             // more words to find a context by
	words(value string) string                                     // more words to find a value by
	production(value string) string                                // another name of a value that may say it is production
	goesTo(p *plan, l *ui.HereLane) bool                           // l after a switch to p, which does not set it; false: not known
	switched(p *plan, lanes []ui.HereLane)                         // after the switch: what the lanes told before may say now
	check(p *plan) error                                           // why the plan must not be made
	validate(key, value, shown string, choices func() ([]ui.Item, error)) error
	example() string // a value this machine has, for the starting config
}

// plainPart is a part that knows no more than its settings.
type plainPart struct {
	of   *app
	name string // the plugin's
	key  string // the one key that is this lane, "" for all of the plugin's
}

func (a *app) part(plugin string) part {
	plain := plainPart{of: a, name: plugin}
	switch plugin {
	case "aws":
		return awsPart{plain, a}
	case "kubernetes":
		return kubePart{plain, a}
	}
	return plain
}

// parts are the parts of the plugins in use, in their order.
func (a *app) parts() []part {
	var out []part
	for _, pl := range a.reg.List {
		out = append(out, a.part(pl.Name()))
	}
	return out
}

func (t plainPart) kind() string {
	if main := t.main(); main != "" && main != "name" {
		return main
	}
	return t.name
}

func (t plainPart) main() string {
	if t.key != "" {
		return t.key
	}
	return t.of.reg.Main(t.of.reg.Get(t.name))
}

func (t plainPart) lanes(*plan, bool) []ui.HereLane { return nil }

func (t plainPart) now() []ui.HereLane {
	reader, ok := t.of.reg.Get(t.name).(plugins.Reader)
	if !ok {
		return nil
	}
	var out []ui.HereLane
	for _, k := range t.of.reg.Get(t.name).Keys() {
		if v := reader.Now(t.of.lookup, k.Name); v != "" {
			key := t.name + "." + k.Name
			whole := t.of.shortValue(v)
			l := ui.HereLane{Key: key, Label: t.of.reg.Label(key), Value: plugins.HidePasswords(key, whole)}
			if t.of.reg.LooksSecret(key) {
				l.Value = mask
			}
			l.Whole = partly(l.Value, whole)
			out = append(out, l)
		}
	}
	return out
}

// value is the leading setting, or every one with its name when none leads. Variables are counted: the
// changes a switch prints say which.
func (t plainPart) value(raw config.Settings) string {
	main := t.name + "." + t.main()
	if raw[main] != "" {
		return t.of.shown(raw, main)
	}
	if t.key != "" {
		return "not set"
	}
	var parts []string
	for _, k := range sortedKeys(raw) {
		if strings.HasPrefix(k, t.name+".") && raw[k] != "" {
			parts = append(parts, strings.TrimPrefix(k, t.name+".")+" "+t.of.shown(raw, k))
		}
	}
	if len(parts) == 0 {
		return "not set"
	}
	return strings.Join(parts, ", ")
}

func (t plainPart) word(string, config.Settings) string { return "" }

// typed makes the lane the value alone: what the context has beside it, another client's project or SSH
// key, goes.
func (t plainPart) typed(want config.Settings, value string, more []string) error {
	key := t.name + "." + t.main()
	lane := terminal.LaneOfSetting(key)
	if len(more) > 0 {
		// What is hidden of a value cannot be typed back, so there is no command to give with one.
		shown := t.of.shown(config.Settings{key: value}, key)
		if shown != value && strings.Contains(shown, mask) {
			return fmt.Errorf("%s takes one value", lane)
		}
		return fmt.Errorf("%s takes one value: coswitch lane %s %s", lane, lane, shellWord(shown))
	}
	for k := range want {
		if terminal.LaneOfSetting(k) == lane {
			delete(want, k)
		}
	}
	want[key] = value
	return nil
}

func (t plainPart) search(raw config.Settings) string {
	var out []string
	for _, k := range sortedKeys(raw) {
		if strings.HasPrefix(k, t.name+".") && (t.key == "" || k == t.name+"."+t.key) && terminal.LaneOfSetting(k) != terminal.Variables {
			out = append(out, t.of.shown(raw, k))
		}
	}
	return strings.Join(out, " ")
}

func (t plainPart) words(string) string                                        { return "" }
func (t plainPart) production(string) string                                   { return "" }
func (t plainPart) goesTo(*plan, *ui.HereLane) bool                            { return true }
func (t plainPart) switched(*plan, []ui.HereLane)                              {}
func (t plainPart) check(*plan) error                                          { return nil }
func (t plainPart) example() string                                            { return "" }
func (t plainPart) validate(_, _, _ string, _ func() ([]ui.Item, error)) error { return nil }

// lanePlugins are the plugins whose settings a lane holds: one, or env and secrets for variables. The
// plugin's own name is taken too, so `take kubernetes` is `take kubectl`.
func (a *app) lanePlugins(lane string) (name string, found []string) {
	for _, pl := range a.reg.List {
		part := a.reg.Part(pl)
		if part.Each {
			key := pl.Name() + "." + strings.TrimPrefix(lane, pl.Name()+".")
			if lane != "" && terminal.LaneOfSetting(key) == lane && a.reg.Key(key).Help != "" {
				return lane, []string{pl.Name()}
			}
			continue
		}
		if part.Name == lane || pl.Name() == lane && part.Name != "plugin:"+lane || slices.Contains(part.Also, lane) {
			name, found = part.Name, append(found, pl.Name())
		}
	}
	if name == terminal.Variables {
		found = []string{"env", "secrets"}
	}
	return name, found
}

// laneNames lists what can be switched alone, variables first, as the messages and completion say them.
func (a *app) laneNames() []string {
	out := []string{terminal.Variables}
	for _, pl := range a.reg.List {
		part := a.reg.Part(pl)
		if part.Each {
			for _, k := range pl.Keys() {
				out = append(out, terminal.LaneOfSetting(pl.Name()+"."+k.Name))
			}
		} else if !slices.Contains(out, part.Name) {
			out = append(out, part.Name)
		}
	}
	return out
}

// lanesIn are the lanes some settings have, in the order of laneNames.
func (a *app) lanesIn(settings ...config.Settings) []string {
	have := map[string]bool{}
	for _, s := range settings {
		for k := range s {
			have[terminal.LaneOfSetting(k)] = true
		}
	}
	return slices.DeleteFunc(a.laneNames(), func(lane string) bool { return !have[lane] })
}

// leading is the setting one value of a lane goes to, "" for a lane with none that leads.
func (a *app) leading(lane string) string {
	if _, of := a.lanePlugins(lane); len(of) == 1 {
		if a.reg.Part(a.reg.Get(of[0])).Each {
			return of[0] + "." + strings.TrimPrefix(lane, of[0]+".")
		}
		if main := a.reg.Main(a.reg.Get(of[0])); main != "" {
			return of[0] + "." + main
		}
	}
	return ""
}

// lanePart is the part of a lane that has one plugin. The variables have two, and count as env.
func (a *app) lanePart(lane string) part {
	_, of := a.lanePlugins(lane)
	if len(of) == 0 {
		return plainPart{of: a, name: lane}
	}
	if a.reg.Part(a.reg.Get(of[0])).Each {
		return plainPart{a, of[0], strings.TrimPrefix(lane, of[0]+".")}
	}
	return a.part(of[0])
}

// laneValue is what a lane points at, from the settings that apply.
func (a *app) laneValue(lane string, raw config.Settings) string {
	if lane != terminal.Variables {
		return a.lanePart(lane).value(raw)
	}
	n := 0
	for k := range raw {
		if terminal.LaneOfSetting(k) == lane {
			n++
		}
	}
	if n == 0 {
		return "none"
	}
	return count(n, "variable", "variables")
}

// word is a setting's value as coswitch says it, so that an empty one has one name everywhere.
func (a *app) word(key, value string, raw config.Settings) string {
	if value != "" {
		return value
	}
	// A variable kept in the keychain has no value written, and is set all the same.
	if name, ok := strings.CutPrefix(key, "env."); ok && keptOnly(raw, name) {
		return mask
	}
	plugin, _, _ := strings.Cut(key, ".")
	if said := a.part(plugin).word(key, raw); said != "" {
		return said
	}
	return "not set"
}

// keptOnly says whether the variable name comes from the keychain in s.
func keptOnly(s config.Settings, name string) bool {
	_, plain := s["env."+name]
	return !plain && s["secrets."+name] != ""
}

// written is the settings of plan p in the order the context's file has them, then the ones only this
// terminal has: what a person wrote first, they see first.
func (a *app) written(p *plan) []string {
	var out []string
	if p.context != nil {
		out = slices.DeleteFunc(slices.Clone(p.context.Written), func(k string) bool { _, ok := p.settings[k]; return !ok })
	}
	a.reg.EachSet(p.settings, func(_ plugins.Plugin, _ plugins.Key, key string) {
		if _, ok := p.settings[key]; ok && !slices.Contains(out, key) {
			out = append(out, key)
		}
	})
	return out
}

// hereLanes is what a plan sets, as lanes in the order it is written, then the folder. With live, each one
// is read from this terminal and checked: the lane shows what the terminal has, and what it should be when
// that is not the context's value.
func (a *app) hereLanes(p *plan, live bool) []ui.HereLane {
	var out []ui.HereLane
	if live {
		p.changed = a.contextChanges(p)
	}
	asked := map[string]bool{}
	special := map[string][]ui.HereLane{}
	for _, pl := range a.reg.List {
		if lanes := a.part(pl.Name()).lanes(p, live); lanes != nil {
			special[pl.Name()] = lanes
		}
	}
	add := func(plugin string) {
		if asked[plugin] {
			return
		}
		asked[plugin] = true
		for i, l := range special[plugin] {
			if l.Key == "" {
				l.Key = plugin + "."
			}
			if i == 0 {
				l.Source = laneSource(p.frame, terminal.LaneOfSetting(l.Key))
			}
			out = append(out, l)
		}
	}
	for _, key := range a.written(p) {
		plugin, _, _ := strings.Cut(key, ".")
		if _, knows := a.part(plugin).(plainPart); !knows {
			add(plugin)
			continue
		}
		l := a.plainLane(p, key, live)
		if _, changed := p.frame.Set[key]; changed {
			l.Source = laneSource(p.frame, terminal.LaneOfSetting(key))
		}
		out = append(out, l)
	}
	for _, pl := range a.reg.List { // what a variable of the context points it at
		add(pl.Name())
	}
	if p.context != nil && p.context.Folder != "" {
		l := ui.HereLane{Label: "folder", Value: p.context.Folder}
		if live {
			if dir, err := a.folderMove(p); err != nil {
				l.Off, l.Note = true, err.Error()
			} else if dir != nil {
				was, _ := os.Getwd()
				l.Off, l.Value, l.Note = true, a.short(was), p.should(p.context.Folder, folderKey)
			}
		}
		out = append(out, l)
	}
	if live {
		out = append(out, a.goneLanes(p, out)...)
	}
	for i := range out {
		out[i].Check = live && !out[i].Off && !out[i].Missing
	}
	return out
}

// overridden is, for each setting of plan p, the variables in this terminal that its tool listens to first.
// One the context sets is there on purpose.
func (a *app) overridden(p *plan) map[string][]string {
	out := map[string][]string{}
	for key, value := range p.settings {
		plugin, name, _ := strings.Cut(key, ".")
		tool, ok := a.reg.Get(plugin).(plugins.Outranked)
		if !ok || value == "" {
			continue
		}
		for _, v := range tool.Outranking(name) {
			if _, there := a.lookup(v); there && !slices.ContainsFunc(p.vars(), func(x terminal.Var) bool { return x.Name == v && x.Value != nil }) {
				out[key] = append(out[key], v)
			}
		}
	}
	return out
}

// plainLane is one setting as a lane.
func (a *app) plainLane(p *plan, key string, live bool) ui.HereLane {
	plugin, name, _ := strings.Cut(key, ".")
	l := ui.HereLane{Key: key, Label: a.reg.Label(key), Value: a.shortValue(p.shown(key))}
	if plugin == "secrets" {
		l.Value = mask
	}
	// Two secrets are not told apart by their lanes: a plan that did not open the keychain would make
	// an address that stayed look like one with another password. The changes of a switch say which.
	secret := p.sensitive(key)
	if !secret {
		l.Whole = partly(l.Value, a.shortValue(p.settings[key]))
	}
	if live {
		if names := a.overridden(p)[key]; len(names) > 0 {
			l.Off, l.Outranked, l.Unset, l.Ignored = true, names, names, a.reg.Get(plugin).Name()+" may not use this"
		}
	}
	if !live {
		return l
	}
	if n, ok := p.changed[key]; ok {
		l.Value, l.Off, l.Note = n.had, true, n.note
		if !secret {
			l.Whole = partly(n.had, n.hadWhole)
		}
		return l
	}
	if !a.changedOutside(p, key) {
		// A caution outranks a folder that is not there yet: it is to be read before signing in.
		if why := cmp.Or(p.effect.Cautions[key], p.effect.Missing[key]); why != "" && !l.Off {
			l.Missing, l.Note = true, strings.TrimPrefix(why, plugin+": ")
		}
		return l
	}
	l.Off, l.Note = true, changedOutsideNote
	var have string
	if reader, ok := a.reg.Get(plugin).(plugins.Reader); ok {
		have = reader.Now(a.lookup, name)
	} else if plugin == "env" {
		have, _ = a.lookup(name)
	} else {
		return l
	}
	of := key
	if plugin == "env" {
		of = name
	}
	whole, want := a.shortValue(have), l.Value
	l.Note, l.Value = shouldBe+want, plugins.HidePasswords(of, whole)
	l.Whole = partly(l.Value, whole)
	if sensitiveVar(name, secret) {
		l.Value, l.Whole = mask, ""
		if plugin == "env" {
			l.Value = a.said(name, have, true)
		}
		if want == mask {
			l.Note = shouldBe + mask
			return l
		}
	}
	if beside(want, l.Value) == sameButHidden {
		l.Note = changedOutsideNote
	}
	return l
}

// What a lane says when something other than its context gave the terminal another value.
const shouldBe, changedOutsideNote = "should be ", "changed outside coswitch"

// handChanged are the settings something else changed in this terminal, each as the screen has it: what a
// program gets, and what it should be.
func (a *app) handChanged(p *plan) map[string]ui.HereLane {
	out := map[string]ui.HereLane{}
	for _, l := range a.hereLanes(p, true) {
		if l.Off && (strings.HasPrefix(l.Note, shouldBe) || l.Note == changedOutsideNote) {
			out[l.Key] = l
		}
	}
	return out
}

// changedOutside says whether a variable that a setting of plan p set has another value now.
func (a *app) changedOutside(p *plan, key string) bool {
	drift := a.state.Drift(a.lookup)
	return slices.ContainsFunc(p.vars(), func(v terminal.Var) bool { return v.From == key && slices.Contains(drift, v.Name) })
}

// masked hides a lane whose setting is sensitive, the value the terminal has instead of it too.
func (p *plan) masked(key string, l ui.HereLane) ui.HereLane {
	l.Key = key
	if !p.sensitive(key) {
		return l
	}
	if l.Value != "" {
		l.Value = mask
	}
	if l.Role = ""; l.Note != "" {
		l.Note = p.should(mask, key)
	}
	return l
}

// bareLanes is a terminal with no context: what it has, which nothing is checking. A part it has nothing
// of is not spoken of.
func (a *app) bareLanes() []ui.HereLane {
	var out []ui.HereLane
	for _, part := range a.parts() {
		out = append(out, part.now()...)
	}
	if wd, err := os.Getwd(); err == nil {
		out = append(out, ui.HereLane{Label: "folder", Value: a.short(wd)})
	}
	return out
}

// laneSource says where a lane that differs from the heading's context comes from, as Here shows it:
// "from acme-prod" (taken from that context) or "by hand". A lane that is the context's own says nothing,
// since the heading already does.
func laneSource(f terminal.Frame, lane string) string {
	switch kind, from := f.LaneSource(lane); kind {
	case "other":
		return "from " + from
	case "hand":
		return "by hand"
	}
	return ""
}
