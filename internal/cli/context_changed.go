package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// A context can change after a terminal was switched to it: another terminal saves into it, the file is
// edited, or a secret is stored again. The terminal keeps what it was given until it switches again, so
// that is what is said to be its own, with what the context says now beside it.

// contextChange is a setting the context says something else for than this terminal has.
type contextChange struct {
	had  string // what the terminal has, as coswitch may show it; "" for nothing
	role string // the role beside an AWS account
	now  string // what the context says now, as coswitch may show it; "" when it no longer sets it
	note string // "context now says sunday"
	gone bool   // the context no longer sets it
	// hadWhole is what had is a part of, never printed; "" when had is all of it.
	hadWhole string
}

// folderKey stands for a context's folder among its settings.
const folderKey = "folder"

// recordSettings keeps the settings this terminal is switched to plan p with. It is called before the
// terminal's frame becomes p's.
func (a *app) recordSettings(p *plan) {
	folder, had := a.state.Given[folderKey]
	known := a.state.Given != nil && a.state.Context == p.frame.Context
	secret := map[string]bool{}
	for _, v := range p.vars() {
		secret[v.From] = secret[v.From] || v.Secret
	}
	a.state.Given = map[string]terminal.Given{}
	unread := a.unread(p)
	for key, value := range p.settings {
		made := keychainDerived(p.raw, key, p.reg)
		if made {
			value = unread[key]
		}
		a.state.Given[key] = terminal.AsGiven(value, made || secret[key] || p.sensitive(key))
	}
	if p.context == nil || p.context.Folder == "" {
		return
	}
	// A changed folder is the terminal's once it is there. A command that stays leaves it the one it had,
	// so that the change goes on being told.
	switch {
	case !known || a.inFolder(p):
		a.state.Given[folderKey] = terminal.AsGiven(p.context.Folder, false)
	case had:
		a.state.Given[folderKey] = folder
	}
}

// inFolder says whether the switch to plan p leaves the terminal in its context's folder.
func (a *app) inFolder(p *plan) bool {
	dir, err := os.Getwd()
	if p.cd != nil {
		dir, err = p.cd.to, nil
	}
	return err != nil || within(dir, a.folderPath(p.context.Folder))
}

// unread is plan p's settings with what the keychain holds left out: a value made with a password is
// compared so, and a change of the context is then told from a change of the password.
func (a *app) unread(p *plan) config.Settings {
	if p.input.Quiet {
		return p.settings
	}
	s, err := a.expandSettings(p.raw, p.frame.Context, a.state.BaseLookup(a.lookup), maskedKeychainValue)
	if err != nil {
		return p.settings
	}
	return s
}

// contextChanges are the settings of plan p that this terminal does not have as p says them, because the context or
// the keychain changed since it was switched. A variable changed by hand or by another program is not one.
func (a *app) contextChanges(p *plan) map[string]contextChange {
	vars := map[string][]terminal.Var{}
	for _, v := range p.vars() {
		if v.From != "" && (v.Value != nil || v.From == "env."+v.Name) {
			vars[v.From] = append(vars[v.From], v)
		}
	}
	quiet := p.input.Quiet
	// regiven says whether p would give a variable of key another value than the one the switch gave it.
	regiven := func(key string) bool {
		return slices.ContainsFunc(vars[key], func(v terminal.Var) bool { return !a.state.Gave(v.Name, v.Value) })
	}
	// has says whether the terminal has what p gives key all the same. kubectl reads a file, not a variable.
	has := func(key string) bool {
		if len(vars[key]) == 0 || strings.HasPrefix(key, "kubernetes.") {
			return false
		}
		return !slices.ContainsFunc(vars[key], func(v terminal.Var) bool {
			value, there := a.lookup(v.Name)
			return there != (v.Value != nil) || there && value != *v.Value
		})
	}
	// redirected says whether p would put a directory on PATH for key that the switch did not: a language
	// version is no variable.
	redirected := func(key string) bool {
		return slices.ContainsFunc(p.effect.Path, func(d plugins.Dir) bool { return d.From == key && !slices.Contains(a.state.Path, d.Path) })
	}
	out := map[string]contextChange{}
	unread := a.unread(p)
	for key, value := range p.settings {
		made := keychainDerived(p.raw, key, p.reg)
		if made {
			value = unread[key]
		}
		held := made || strings.HasPrefix(key, "secrets.") // the keychain holds some of what a program gets
		g, given := a.state.Given[key]
		var edited bool
		switch {
		case a.state.Given != nil:
			edited = !given || !g.Is(value)
		default: // switched by a coswitch that kept the variables and directories alone
			_, theirs := a.reg.Get(pluginOf(key)).(*plugins.External)
			edited = !theirs && !(quiet && held) && (regiven(key) || redirected(key))
		}
		keychain := !edited && held && !quiet && regiven(key) // nothing was read in a quiet plan
		if !edited && !keychain || has(key) {
			continue
		}
		n := contextChange{now: a.saysNow(p, key)}
		n.had, n.role, n.hadWhole = a.hasFor(p, key)
		switch {
		case keychain:
			n.note = "keychain now has another"
		case n.now == mask && (a.state.Given == nil || given):
			n.note = "context now has another"
		case n.now == mask:
			n.note = "context now sets it"
		case beside(n.had, n.now) == sameButHidden:
			n.note = "context now has another"
		default:
			n.note = "context now says " + n.now
		}
		out[key] = n
	}
	a.noLongerSet(p, out)
	if p.context != nil && p.context.Folder != "" {
		if g, given := a.state.Given[folderKey]; a.state.Given != nil && (!given || !g.Is(p.context.Folder)) {
			if move, err := a.folderMove(p); err != nil || move != nil { // one that is not there is told too
				out[folderKey] = contextChange{now: p.context.Folder, note: "context now says " + p.context.Folder}
			}
		}
	}
	return out
}

// noLongerSet adds what this terminal was given and plan p does not set.
func (a *app) noLongerSet(p *plan, out map[string]contextChange) {
	var keys []string
	for key := range a.state.Given {
		keys = append(keys, key)
	}
	if a.state.Given == nil {
		for _, key := range a.state.By {
			keys = append(keys, key)
		}
	}
	before := a.state.BaseLookup(a.lookup)
	for _, key := range keys {
		if _, ok := p.settings[key]; ok || key == folderKey {
			continue
		}
		plugin, name, _ := strings.Cut(key, ".")
		// A terminal that reads what it did before coswitch has nothing to update.
		if plugin == "env" || plugin == "secrets" {
			had, there := a.lookup(name)
			was, wasThere := before(name)
			if had == was && there == wasThere {
				continue
			}
		} else if reader, ok := a.reg.Get(plugin).(plugins.Reader); ok {
			if had := reader.Now(a.lookup, name); had != "" && had == reader.Now(before, name) {
				continue
			}
		}
		n := contextChange{gone: true, note: "context no longer sets it"}
		n.had, n.role, n.hadWhole = a.hasFor(p, key)
		out[key] = n
	}
}

func pluginOf(key string) string {
	plugin, _, _ := strings.Cut(key, ".")
	return plugin
}

// saysNow is what plan p says for key, as coswitch may show it.
func (a *app) saysNow(p *plan, key string) string {
	value := p.settings[key]
	switch {
	case strings.HasPrefix(key, "secrets."):
		return mask
	case value != "" && p.sensitive(key):
		return p.shown(key)
	case key == "aws.profile":
		return joinShown(a.awsShown(value))
	case value == "":
		return a.word(key, value, p.raw)
	}
	return plugins.HidePasswords(key, a.shortValue(value))
}

// hasFor is what this terminal has for key: the variable where one can be read, else what it was given.
// whole is that value when only a part of it may be shown.
func (a *app) hasFor(p *plan, key string) (value, role, whole string) {
	plugin, name, _ := strings.Cut(key, ".")
	g := a.state.Given[key]
	secret := g.Hashed || p.sensitive(key)
	switch reader, reads := a.reg.Get(plugin).(plugins.Reader); {
	case plugin == "env" || plugin == "secrets":
		value, _ = a.lookup(name)
		secret = secret || sensitiveVar(name, a.state.HoldsSecret(name))
	case reads && reader.Now(a.lookup, name) != "":
		value = reader.Now(a.lookup, name)
		secret = secret || a.reg.LooksSecret(key)
	case g.Hashed:
		return mask, "", ""
	// An earlier coswitch kept the directory it put on PATH, not the value that chose it.
	case a.state.Given == nil && len(a.state.Path) > 0 && slices.ContainsFunc(p.effect.Path, func(d plugins.Dir) bool { return d.From == key }):
		return "an earlier one", "", ""
	default:
		value = g.Value
	}
	switch {
	case value != "" && secret && plugin == "env":
		return a.said(name, value, true), "", ""
	case value != "" && secret:
		return mask, "", ""
	case key == "aws.profile" && value != "":
		value, role = a.awsShown(value)
		return value, role, ""
	}
	of := key
	if plugin == "env" || plugin == "secrets" {
		of = name
	}
	whole = a.shortValue(value)
	value = plugins.HidePasswords(of, whole)
	return value, "", partly(value, whole)
}

// terminalSettings are the settings this terminal has for frame f, as they are written: the frame's, but for
// those the context has said something else for since.
func (a *app) terminalSettings(f terminal.Frame) config.Settings {
	raw := a.rawSettings(f)
	for key, n := range a.contextChangesFor(f) {
		switch {
		case key == folderKey:
		case n.had == "" && !n.gone:
			delete(raw, key)
		default:
			raw[key] = n.had
		}
	}
	return raw
}

// contextChangesFor are contextChanges for the frame this terminal has, asking no plugin of the person's and
// no keychain.
func (a *app) contextChangesFor(f terminal.Frame) map[string]contextChange {
	if f.Empty() {
		return nil
	}
	p, err := a.planQuiet(f)
	if err != nil {
		return nil // nothing can be worked out, and the command says why when it needs to
	}
	return a.contextChanges(p)
}

// update is the command that brings what the context says now and keeps what was changed here, "" when
// the terminal has it all.
func (a *app) update(p *plan, n map[string]contextChange) string {
	if len(n) == 0 {
		return ""
	}
	f := p.frame
	use := "coswitch use " + shellWord(f.Context)
	if len(f.Set)+len(f.Lanes) == 0 {
		return use
	}
	// A reset of what the context changed drops nothing, and the switch behind it brings every setting. A
	// folder left behind is named once those are in.
	for _, key := range sortedKeys(n) {
		if _, theirs := f.Set[key]; !theirs && key != folderKey {
			return "coswitch reset " + a.reg.Said(key)
		}
	}
	for _, key := range sortedKeys(n) {
		if value, theirs := f.Set[key]; theirs && a.shown(p.raw, key) == value {
			return "coswitch set " + a.reg.Said(key) + "=" + shellWord(value)
		}
	}
	// `use` says why, of a folder that cannot be entered.
	if _, err := a.folderMove(p); err == nil && len(n) == 1 && n[folderKey] != (contextChange{}) {
		return "cd " + a.shellPath(filepath.Clean(a.folderPath(p.context.Folder)))
	}
	return use
}

// should is what a lane that is not as the plan has it says of it: that the context says something else
// now, when one of keys did change, else that the terminal should have it.
func (p *plan) should(want string, keys ...string) string {
	if !slices.ContainsFunc(keys, func(key string) bool { _, ok := p.changed[key]; return ok }) {
		return shouldBe + want
	}
	if want == mask {
		return "context now has another"
	}
	return "context now says " + want
}

// dropped are the settings the terminal has that the context no longer sets. A variable the context now
// writes the other way, plain for secret or back, is told where it is written.
func (p *plan) dropped() []string {
	var out []string
	for _, key := range sortedKeys(p.changed) {
		plugin, name, _ := strings.Cut(key, ".")
		_, plain := p.settings["env."+name]
		_, secret := p.settings["secrets."+name]
		if p.changed[key].gone && !((plugin == "env" || plugin == "secrets") && (plain || secret)) {
			out = append(out, key)
		}
	}
	return out
}

// changedByContext says whether a file of this terminal differs from what plan p would write because the context
// changed, not because something else wrote it: the lanes say that already.
func (a *app) changedByContext(p *plan, path string) bool {
	owners := []string{"git."} // the ssh config of a key of the context's
	if path == (plugins.Kubernetes{}).Kubeconfig(p.input) {
		owners = []string{"kubernetes.", "aws."}
	}
	return slices.ContainsFunc(sortedKeys(p.changed), func(key string) bool {
		return slices.ContainsFunc(owners, func(owner string) bool { return strings.HasPrefix(key, owner) })
	})
}

// varsHere are the variables coswitch set in this terminal, each with what the terminal has: plan p's, but
// for those the context or something else has changed since.
func (a *app) varsHere(p *plan) []terminal.Var {
	var out []terminal.Var
	drift := a.state.Drift(a.lookup)
	here := func(name, from string, secret bool) {
		v := terminal.Var{Name: name, From: from, Secret: sensitiveVar(name, secret || a.state.HoldsSecret(name))}
		if value, ok := a.lookup(name); ok {
			v.Value = &value
		}
		out = append(out, v)
	}
	listed := map[string]bool{}
	for _, v := range p.vars() {
		listed[v.Name] = true
		if _, changed := p.changed[v.From]; !changed && !slices.Contains(drift, v.Name) {
			out = append(out, v)
		} else if _, set := a.state.Applied[v.Name]; set {
			here(v.Name, v.From, v.Secret)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.state.By)) {
		if key := a.state.By[name]; !listed[name] && p.changed[key].gone {
			here(name, key, false)
		}
	}
	return out
}

// sayUpdate says how to have what the context says now, the command whole on its line.
func (a *app) sayUpdate(command string) {
	if said := "  To update: " + command; a.width <= 0 || visible(said) <= a.width {
		fmt.Fprintln(a.stderr, said)
		return
	}
	fmt.Fprintln(a.stderr, "  To update, run:\n"+command)
}

// goneLanes are the lanes of what this terminal has that the context no longer sets.
func (a *app) goneLanes(p *plan, lanes []ui.HereLane) []ui.HereLane {
	var out []ui.HereLane
	// kubectl's lanes are read from the terminal, so they tell what it has of a setting that is gone.
	kubectl := slices.ContainsFunc(lanes, func(l ui.HereLane) bool { return strings.HasPrefix(l.Key, "kubernetes.") })
	for _, key := range p.dropped() {
		if kubectl && pluginOf(key) == "kubernetes" {
			continue
		}
		n := p.changed[key]
		out = append(out, ui.HereLane{Key: key, Label: a.reg.Label(key), Value: n.had, Role: n.role, Off: true, Note: n.note})
	}
	return out
}
