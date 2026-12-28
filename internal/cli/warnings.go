package cli

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// What a switch and `show` warn of: what the next command would take for the context's own, and is not.

// leftover is a variable the terminal has from outside coswitch, that the terminal's context says
// nothing about while another context sets it.
type leftover struct {
	name, shown string
	of          []string // the contexts that set it
}

// leftovers are those of a terminal that has plan p, where lookup reads its variables.
func (a *app) leftovers(p *plan, lookup func(string) (string, bool)) []leftover {
	if p.frame.Context == "" {
		return nil
	}
	named := map[string]bool{}
	for _, v := range p.effect.Vars {
		named[v.Name] = true
	}
	for key := range p.raw { // a quiet plan runs no script and reads no secret, and names them all the same
		for _, name := range a.reg.Gives(key) {
			named[name] = true
		}
	}
	// One that leaves kubectl alone on purpose has said what it wants of this.
	named["KUBECONFIG"] = named["KUBECONFIG"] || p.raw["kubernetes.kubectl"] == "false"
	found := map[string]*leftover{}
	secret := map[string]bool{}
	for _, context := range a.cfg.Order {
		_, raw, err := a.cfg.Resolve(context)
		if err != nil || context == p.frame.Context {
			continue
		}
		for _, key := range sortedKeys(raw) {
			if raw[key] == "" && terminal.LaneOfSetting(key) != terminal.Variables ||
				strings.HasPrefix(key, "kubernetes.") && raw["kubernetes.kubectl"] == "false" {
				continue
			}
			for _, name := range a.reg.Gives(key) {
				// What coswitch put there is not from outside, though the context may have been edited since.
				if named[name] || a.state.Sets(name) || name == "PATH" || name == "HOME" || strings.HasPrefix(name, "COSWITCH_") {
					continue
				}
				value, _ := lookup(name)
				if value == "" {
					continue
				}
				l := found[name]
				if l == nil {
					l = &leftover{name: name, shown: value}
					found[name] = l
				}
				if !slices.Contains(l.of, context) {
					l.of = append(l.of, context)
				}
				secret[name] = secret[name] || strings.HasPrefix(key, "secrets.") || a.sensitive(raw, key)
			}
		}
	}
	var out []leftover
	for _, name := range sortedKeys(found) {
		l := found[name]
		// Nobody told coswitch about this value, so its looks count too. GIT_CONFIG_VALUE_* is where git is
		// given its sign-in headers.
		hide := secret[name] || a.state.HoldsSecret(name) || strings.HasPrefix(name, "GIT_CONFIG_VALUE_") ||
			plugins.ValueLooksSecret(plugins.HidePasswords(name, l.shown))
		l.shown = clip(ui.ClipMiddle, a.said(name, l.shown, hide), 48)
		out = append(out, *l)
	}
	return out
}

// leftoverLine says them in one line, "" for none, each with the contexts that set it. At most most
// are named, all of them for 0.
func (a *app) leftoverLine(left []leftover, context string, most int) string {
	if len(left) == 0 {
		return ""
	}
	// Those that the same contexts set are said together.
	var order []string
	groups := map[string][]leftover{}
	for _, l := range left {
		of := strings.Join(l.of, "\n")
		if groups[of] == nil {
			order = append(order, of)
		}
		groups[of] = append(groups[of], l)
	}
	room, more := len(left), 0
	if most > 0 && len(left) > most {
		room, more = most-1, len(left)-most+1
	}
	var said []string
	for _, key := range order {
		group := groups[key][:min(room, len(groups[key]))]
		room -= len(group)
		if len(group) == 0 {
			continue
		}
		var values []string
		for _, l := range group {
			values = append(values, l.name+"="+strings.Map(printable, l.shown))
		}
		if len(order) == 1 && more > 0 {
			values = append(values, fmt.Sprintf("%d more", more))
		}
		of, sets, it := groups[key][0].of, "sets", "it"
		if len(of) > 1 {
			sets = "set"
		}
		if len(groups[key]) > 1 {
			it = "them"
		}
		whose := joined(atMost(of, 2)) + " " + sets + " " + it
		if len(order) == 1 {
			whose += ", " + context + " doesn't"
		}
		said = append(said, joined(values)+" ("+whose+")")
	}
	line := "Still set, not by coswitch: "
	if len(order) == 1 {
		return line + said[0]
	}
	if more > 0 {
		line += strings.Join(said, ", ") + fmt.Sprintf(" and %d more", more)
	} else {
		line += joined(said)
	}
	none := "neither"
	if len(left) > 2 {
		none = "none of them"
	}
	return line + "; " + context + " sets " + none
}

// elsewhere says whose folder dir is, when it is not the terminal's context's, "" when it is, or
// nobody's. Folders are told apart as hold tells them.
func (a *app) elsewhere(dir, context string) string {
	folder := a.otherContextFolder(dir, context)
	if folder == "" {
		return ""
	}
	is := "is on " + context
	if context == "" {
		is = "has no context"
	}
	return fmt.Sprintf("%s, but this terminal %s.", folder, is)
}

func (a *app) otherContextFolder(dir, context string) string {
	if dir == "" {
		return ""
	}
	_, owners := hold.At(a.holdPlaces(), hold.Directory("", dir, a.home))
	if len(owners) == 0 || slices.Contains(owners, context) {
		return ""
	}
	return "This folder belongs to " + joined(atMost(owners, 4))
}

// endsIn is the folder a switch to plan p leaves the terminal in, "" when it cannot be read.
func endsIn(p *plan) string {
	if p.cd != nil {
		return p.cd.to
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// warn prints a warning where it is seen without color too: "!" stands out of the lines above it.
func (a *app) warn(said string) {
	if said == "" {
		return
	}
	if a.width > 2 {
		said = wrapWords(said, a.width-2)
	}
	for i, line := range strings.Split(said, "\n") {
		mark := "! "
		if i > 0 {
			mark = "  "
		}
		a.reportLine(a.paint("1;33", mark+line))
	}
}

// markReplaced gives a variable's line the value it replaces where no line of the terminal's had it:
// one that was there before coswitch.
func (a *app) markReplaced(lanes []ui.HereLane, changes []terminal.Change) {
	for i := range lanes {
		l := &lanes[i]
		plugin, name, _ := strings.Cut(l.Key, ".")
		if (plugin != "env" && plugin != "secrets") || l.Was != "" || name == "PATH" {
			continue
		}
		j := slices.IndexFunc(changes, func(c terminal.Change) bool { return c.Name == name })
		if j < 0 {
			continue
		}
		if c := changes[j]; c.Old != nil && c.New != nil && *c.Old != *c.New {
			was := a.said(name, *c.Old, c.Secret || mayBeSecret(name, *c.Old))
			// Where the old one is all dots, or both read alike, markHidden says "changed".
			if !strings.Contains(l.Value, mask) || was != mask && was != l.Value {
				l.Was = beside(was, l.Value)
			}
		}
	}
}

// markHidden says of each hidden value of a list whether the terminal has it for the first time, has
// another than it had, or the same: dots look alike. changes are what the switch does to the variables,
// and behind the setting behind each of them.
func (a *app) markHidden(lanes []ui.HereLane, changes []terminal.Change, behind map[string]string) {
	moved := map[string]terminal.Change{}
	for _, c := range changes {
		moved[c.Name] = c
	}
	for i := range lanes {
		l := &lanes[i]
		if !strings.Contains(l.Value, mask) || l.Was != "" && l.Was != mask && l.Was != "not set" {
			continue // a "was" in other words says it already
		}
		var names []string
		for name, key := range behind {
			if key == l.Key {
				names = append(names, name)
			}
		}
		plugin, name, _ := strings.Cut(l.Key, ".")
		if (plugin == "env" || plugin == "secrets") && !slices.Contains(names, name) {
			names = append(names, name)
		}
		var had, has, changed bool
		for _, name := range names {
			c, differs := moved[name]
			_, there := a.lookup(name)
			had, changed = had || there, changed || differs
			has = has || differs && c.New != nil || !differs && there
		}
		switch {
		case !has:
			continue
		case !had:
			l.Mark = "new"
		case changed:
			l.Mark = "changed"
		default:
			l.Mark = "same"
		}
		l.Was = ""
	}
}

// printable keeps a value from drawing on the terminal.
func printable(r rune) rune {
	if unicode.IsControl(r) {
		return ' '
	}
	return r
}

// atMost is names, or when there are more than n of them, the first n-1 and how many are left.
func atMost(names []string, n int) []string {
	if len(names) <= n {
		return names
	}
	return append(slices.Clone(names[:n-1]), fmt.Sprintf("%d more", len(names)-n+1))
}

// joined is names as a sentence has them.
func joined(names []string) string {
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return strings.Join(names, "")
}
