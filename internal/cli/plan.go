package cli

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// plan is what a frame means: its settings and the effect the plugins say it has.
type plan struct {
	frame      terminal.Frame
	context    *config.Context // nil without a context
	saved      config.Settings // the context's settings, as written
	raw        config.Settings // with this terminal's changes on top
	settings   config.Settings // with ${...} filled in
	effect     plugins.Effect
	input      *plugins.Input
	reg        *plugins.Registry
	address    func(s config.Settings, key, context string) (address, bool)
	asIs       func(string) bool        // of a quiet plan: whether a value a script was given is in a secret's variable here
	kubeIs     string                   // where kubectl is again, leaving a terminal that had no cluster
	cd         *folderMove              // set when the terminal changes folder
	folderNote string                   // set when undoing leaves it where it is
	folderWhy  bool                     // that note says why the terminal could not go back
	changed    map[string]contextChange // what the context says something else for than the terminal has
	hand       map[string]ui.HereLane   // what something else changed in this terminal, as the screen has it
}

// terminalID names this terminal's own files.
func terminalID() string {
	if pid := os.Getenv("COSWITCH_PID"); pid != "" {
		return pid
	}
	return strconv.Itoa(os.Getppid())
}

// planHere works out a frame's effect on this terminal.
func (a *app) planHere(f terminal.Frame) (*plan, error) {
	return a.plan(f, a.state.BaseLookup(a.lookup), terminalID())
}

// inSecretHere says whether a value is in a variable of this terminal that coswitch set and that is named
// like a secret. When such a variable was changed since, nobody can tell, and the answer is yes.
func (a *app) inSecretHere(value string) bool {
	value = strings.TrimSpace(value)
	drift := a.state.Drift(a.lookup)
	for name := range a.state.Applied {
		if !sensitiveVar(name, a.state.HoldsSecret(name)) || !a.state.Sets(name) {
			continue
		}
		if have, _ := a.lookup(name); slices.Contains(drift, name) || strings.Contains(have, value) {
			return true
		}
	}
	return false
}

// planQuiet is planHere for saying what the terminal has: it runs no plugin of the person's and reads
// no secret, either of which may ask for something.
func (a *app) planQuiet(f terminal.Frame) (*plan, error) {
	return a.plan(f, a.state.BaseLookup(a.lookup), terminalID(), true)
}

// plan works out a frame's effect, from the terminal as it was before coswitch.
func (a *app) plan(f terminal.Frame, base func(string) (string, bool), id string, quiet ...bool) (*plan, error) {
	if err := a.load(); err != nil {
		return nil, err
	}
	p := &plan{frame: f, saved: config.Settings{}, reg: a.reg, address: a.addressOf}
	if f.Context != "" {
		ctx, s, err := a.cfg.Resolve(f.Context)
		if err != nil {
			return nil, fmt.Errorf("%v (`coswitch list` shows the contexts)", err)
		}
		for name := f.Context; name != ""; name = a.cfg.Contexts[name].Extends {
			if a.stopped[name] != nil {
				return nil, a.stopped[name]
			}
		}
		p.context, p.saved = ctx, s
	}
	p.raw = f.SettingsWithOverrides(p.saved)
	if err := a.reg.Unasked(p.raw); err != nil {
		return nil, inContext(f.Context, err)
	}
	readOnly := len(quiet) > 0 && quiet[0]
	in, err := a.resolveSettings(f, p.raw, base, readOnly)
	if err != nil {
		return nil, inContext(a.blame(f, p.raw, "", err), err)
	}
	p.settings, p.input = in.Settings, in
	if readOnly {
		p.asIs = a.inSecretHere
	}
	p.input.Terminal = id
	p.input.Secret, p.input.Now = p.sensitive, a.inputNow(base)
	p.input.AWSProfileBackup = a.awsProfileBackupSession
	for _, pl := range a.reg.List {
		if readOnly {
			if _, theirs := pl.(*plugins.External); theirs || pl.Name() == "secrets" {
				continue
			}
		}
		if err := pl.Apply(p.input, &p.effect); err != nil {
			return nil, inContext(a.blame(f, p.raw, pl.Name(), err), a.scrub(p, err))
		}
	}
	for _, part := range a.parts() {
		if err := part.check(p); err != nil {
			return nil, inContext(f.Context, err)
		}
	}
	return p, nil
}

// blame is the context that a broken setting of frame f comes from, which is not the frame's own when
// its lane was taken from another. The setting is the one the error begins with, else the first that
// the failing plugin reads.
func (a *app) blame(f terminal.Frame, raw config.Settings, plugin string, err error) string {
	key, _, _ := strings.Cut(err.Error(), " ")
	key = strings.TrimSuffix(key, ":")
	if _, ok := raw[key]; !ok {
		for _, k := range sortedKeys(raw) {
			if strings.HasPrefix(k, plugin+".") {
				key = k
				break
			}
		}
	}
	lane := terminal.LaneOfSetting(key)
	if from := f.Lanes[lane]; from != "" {
		return from
	}
	// Changed by hand since it was taken: the settings left as they were are still that context's.
	if from := f.Edited[lane]; from != "" && a.savedSettings(from)[key] == raw[key] {
		return from
	}
	return f.Context
}

// resolveSettings is the part of planning that doctor can check without running a person's plugins.
func (a *app) resolveSettings(f terminal.Frame, raw config.Settings, base func(string) (string, bool), quiet bool) (*plugins.Input, error) {
	in := &plugins.Input{
		ContextName: f.Context, World: a.world, Base: base, Quiet: quiet,
		Owner:  func(key string) string { return a.secretOwner(f, key) },
		Secret: func(key string) bool { return a.sensitive(raw, key) },
	}
	for _, key := range sortedKeys(raw) {
		if keychainDerived(raw, key, a.reg) && !a.acceptsKeychainValue(key) {
			return nil, fmt.Errorf("%s cannot use a keychain value; put the reference in an environment variable under env", key)
		}
	}
	read := in.ReadSecret
	if quiet {
		read = maskedKeychainValue
	}
	var err error
	in.Settings, err = a.expandSettings(raw, f.Context, base, read)
	if err != nil {
		return nil, a.expandError(f, raw, err)
	}
	return in, nil
}

// A keychain value can go into the environment, but must never become an argument, a file,
// a path kept in terminal state, or an input whose handling an executable plugin controls.
func (a *app) acceptsKeychainValue(key string) bool {
	plugin, name, _ := strings.Cut(key, ".")
	switch plugin {
	case "env":
		return name != "PATH" && !strings.HasPrefix(name, "COSWITCH_")
	case "git":
		return name != "ssh_key"
	case "docker":
		return true
	case "aws":
		return name == "region"
	}
	_, ok := a.reg.Get(plugin).(*plugins.Tool)
	return ok
}

func maskedKeychainValue(_, _ string) (string, error) { return mask, nil }

// expandSettings fills in ${...} and, where a variable begins with ~, the home directory.
// With keys, only those and what they refer to are filled in.
func (a *app) expandSettings(raw config.Settings, context string, base func(string) (string, bool), read func(key, item string) (string, error), keys ...string) (config.Settings, error) {
	// Before ${...}: a variable that refers to another then gets its path, wherever in the value.
	// The home directory is doubled where it would read as a reference.
	written := fillHome(raw, strings.ReplaceAll(a.home, "${", "$${"), nil)
	settings, err := config.ExpandSecrets(written, context, a.reg.Resolve, base, read, keys...)
	// A tool's setting may also begin with ~. Bytes from the keychain are literal.
	filled := fillHome(settings, a.home, func(key string) bool { return keychainDerived(raw, key, a.reg) })
	see(filled)
	return filled, err
}

// fillHome is a copy of s with home for the ~ that begins a variable.
func fillHome(s config.Settings, home string, literal func(string) bool) config.Settings {
	out := maps.Clone(s)
	for key, value := range out {
		if strings.HasPrefix(key, "env.") && (value == "~" || strings.HasPrefix(value, "~/")) && (literal == nil || !literal(key)) {
			// Keep the path after ~ as written, including .. after a symlink.
			out[key] = home + value[1:]
		}
	}
	return out
}

// inputNow is the settings this terminal has, so that a plugin can say what changes without showing a
// secret one.
func (a *app) inputNow(base func(string) (string, bool)) *plugins.Input {
	raw := a.rawSettings(a.state.Frame)
	settings, err := a.expandSettings(raw, a.state.Context, base, maskedKeychainValue)
	if err != nil {
		settings = raw // the terminal keeps what it had when the config was changed since
	}
	return &plugins.Input{Settings: settings, Secret: func(key string) bool { return a.sensitive(raw, key) }}
}

// signIn runs the sign-ins a plan needs, saying each first.
func (a *app) signIn(logins []plugins.Login) error {
	for _, l := range logins {
		fmt.Fprintln(a.stderr, l.About)
		if err := l.Run(); err != nil {
			fmt.Fprintf(a.stderr, "coswitch: %v; sign-in needed, this terminal is unchanged\n", err)
			return exitError(4)
		}
	}
	return nil
}

// owner is the context whose file entry holds key's value for frame f, following extends; "" when the
// value was typed for this terminal and is saved nowhere.
func (a *app) owner(f terminal.Frame, key string) string {
	context := f.Context
	if _, here := f.Set[key]; here {
		kind, from := f.LaneSource(terminal.LaneOfSetting(key))
		if kind != "other" {
			return ""
		}
		context = from
	}
	for seen := map[string]bool{}; context != "" && !seen[context]; {
		seen[context] = true
		c := a.cfg.Contexts[context]
		if c == nil {
			break
		}
		if _, ok := c.Settings[key]; ok {
			return context
		}
		context = c.Extends
	}
	return ""
}

// secretOwner is the context to run `secret set` on to fill the item of key for frame f: the one whose
// entry holds it, unless that entry names another item in each context that has it.
func (a *app) secretOwner(f terminal.Frame, key string) string {
	owner := a.owner(f, key)
	if c := a.cfg.Contexts[owner]; c == nil || !strings.Contains(c.Settings[key], "${") {
		return owner
	}
	if _, here := f.Set[key]; here { // a lane taken from another context
		_, from := f.LaneSource(terminal.LaneOfSetting(key))
		return from
	}
	return f.Context
}

func inContext(context string, err error) error {
	if context == "" {
		return err
	}
	return fmt.Errorf("%s: %w", context, err)
}

// vars are the variables a plan sets. Sensitive ones are masked when shown and hashed in the
// terminal's state.
func (p *plan) vars() []terminal.Var {
	var out []terminal.Var
	for _, v := range p.effect.Vars {
		secret := sensitiveVar(v.Name, v.Secret) || p.sensitive(v.From)
		out = append(out, terminal.Var{Name: v.Name, Value: v.Value, Secret: secret, From: v.From})
	}
	return out
}

// dirs are the directories a plan puts first on PATH. One a sensitive setting gave is masked too.
func (p *plan) dirs() []terminal.Dir {
	var out []terminal.Dir
	for _, d := range p.effect.Path {
		out = append(out, terminal.Dir{Path: d.Path, Secret: p.sensitive(d.From)})
	}
	return out
}

func dirPaths(e plugins.Effect) []string {
	var out []string
	for _, d := range e.Path {
		out = append(out, d.Path)
	}
	return out
}

// parseAssignments reads key=value arguments into full setting names.
func (a *app) parseAssignments(args []string) (config.Settings, []string, error) {
	out := config.Settings{}
	var order []string
	for _, arg := range args {
		k, v, ok := strings.Cut(arg, "=")
		if !ok {
			return nil, nil, fmt.Errorf("%q is not key=value; `coswitch set` lists the settings", arg)
		}
		full, err := a.reg.Resolve(strings.TrimSpace(k))
		if err != nil {
			return nil, nil, fmt.Errorf("%w\n`coswitch set` lists the settings", err)
		}
		if _, dup := out[full]; !dup {
			order = append(order, full)
		}
		out[full] = v
	}
	return out, order, nil
}
