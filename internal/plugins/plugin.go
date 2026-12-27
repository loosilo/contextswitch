// Package plugins turns settings into changes to one terminal. Each part of a context (variables, git,
// docker, aws, ...) is a Plugin, and the rest of coswitch treats them all alike. Most tools need no
// code: a few lines of YAML say which variable a setting sets (see tool.go), for the ones coswitch
// brings and for the user's own. A plugin can also be an executable (see external.go).
package plugins

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// A Plugin owns the settings under its name: the kubernetes plugin owns kubernetes.context and
// kubernetes.namespace. Apply reads them and says what the terminal needs. It never changes the
// world itself: the caller writes the files, runs the sign-ins and changes the shell, so that
// `coswitch show` can print the same effect without doing anything.
type Plugin interface {
	Name() string
	About() string // one line: what the plugin is for
	Keys() []Key
	Apply(in *Input, out *Effect) error
}

// Part is what a plugin's settings are called when they are shown and switched as one.
type Part struct {
	Name  string   // what `coswitch take`, `lane` and `reset` call it
	Label string   // what the screen calls it
	Also  []string // other words for it
	Main  string   // the key one value stands for, as in `docker: colima`; "" when none leads
	Each  bool     // each key is a part of its own, called as the key is: node, python and go
}

// Parter is a plugin that names its part. One that does not is called by its own name, and its first
// key leads.
type Parter interface{ Part() Part }

// Outranked is a plugin whose tool listens to other variables before the ones a key sets. They are unset with
// it, unless the context sets them itself, and told when they turn up in the terminal later.
type Outranked interface{ Outranking(key string) []string }

func unsetOutranking(in *Input, out *Effect, names []string, from string) {
	for _, name := range names {
		_, theirs := in.Settings["env."+name]
		_, secret := in.Settings["secrets."+name]
		if _, there := in.Base(name); there && !theirs && !secret {
			out.Unset(name, from)
		}
	}
}

// Checker is a plugin that can say quickly why a value points at nothing on this machine, "" when it is there
// or nobody can tell. The terminal still switches: the value is right, what it names is still to be made.
type Checker interface {
	Missing(in *Input, key string) string
}

// noteMissing tells what a plugin's settings point at that is not there.
func noteMissing(c Checker, in *Input, out *Effect, plugin, key string) {
	if in.Quiet {
		return
	}
	if why := c.Missing(in, key); why != "" {
		if !strings.Contains(why, plugin) {
			why = plugin + ": " + why
		}
		if out.Missing == nil {
			out.Missing = map[string]string{}
		}
		out.Missing[plugin+"."+key] = why
	}
}

// Cautioner is a plugin that can say quickly why a value may not do what it says on this machine, "" when it
// does or nobody can tell. A switch says it once; what shows the terminal keeps saying it.
type Cautioner interface {
	Caution(in *Input, key string) string
}

// noteCaution tells what of a plugin's settings may not do what it says.
func noteCaution(c Cautioner, in *Input, out *Effect, plugin, key string) {
	if in.Quiet {
		return
	}
	if why := c.Caution(in, key); why != "" {
		if out.Cautions == nil {
			out.Cautions = map[string]string{}
		}
		out.Cautions[plugin+"."+key] = plugin + ": " + why
	}
}

// Reader is a plugin that can say what a terminal has for a key, from its variables; "" for nothing.
type Reader interface {
	Now(lookup func(string) (string, bool), key string) string
}

// Chooser is a plugin that can list what a key may be set to, for pickers.
type Chooser interface {
	Choices(in *Input, key string) ([]Choice, error)
}

// SetQuestioner can ask before a terminal's settings change. It returns follow-up lines
// and may add overrides; it never applies the effect itself. Called only in a terminal.
type SetQuestioner interface {
	AskSet(change *SetChange) []string
}

// SetChange carries the raw settings before and after set, and its planned effect.
type SetChange struct {
	Before, After map[string]string
	Overrides     map[string]string               // terminal-only changes; the plugin may pin a setting here
	Plan          func() (*Input, *Effect, error) // resolve settings and preview their effect
	Lookup        func(string) (string, bool)     // the terminal's current variables
	Ask           func(string, bool) bool         // ask a yes/no question with the given default
	FirstTime     func(string) bool               // claim a named tip; true only on its first showing
}

// AnyName is the key of plugins that take any variable name (env, secrets).
const AnyName = "NAME"

// Key describes one setting for `coswitch set`, Here, --help and the default config.
type Key struct {
	Name  string
	Label string // what the screen calls it: "git email"; "" for the plugin's name and the key's
	Ask   string // the question the form puts, when "What should <label> be?" will not do
	Then  string // the key the form asks for after this one
	// With are the keys that mean nothing without this one: they go when it is removed.
	With    []string
	Empty   bool     // "" is a value of its own here, not the same as leaving it out
	Secret  bool     // its value must not be shown: it sets a variable named like a secret
	Help    string   // what it does
	Changes string   // what it changes in the terminal, as help says it
	Vars    []string // the variables it sets, PATH aside; none when only running the plugin tells
	Example string
}

type Choice struct {
	Value string
	Note  string
}

// Input is what a plugin reads.
type Input struct {
	// Owner names the context that saves a setting, "" for one typed for this terminal.
	Owner func(key string) string
	// AWSProfileBackup names the saved SSO session of a missing managed profile, when available.
	AWSProfileBackup func(path, profile string) string
	ContextName      string                      // empty without a named context
	Quiet            bool                        // only to say what a terminal has or would have: start nothing
	Settings         map[string]string           // every setting of this terminal, ${...} already filled in
	Terminal         string                      // a name for this terminal's own files (see TerminalFile)
	Base             func(string) (string, bool) // a variable as it was before coswitch changed it
	World            World
	Secret           func(key string) bool // whether a setting's value must not be shown; nil: none is
	Now              *Input                // the terminal's settings as they are; nil: not known
	store            SecretStore
	secrets          map[string]string
}

// Mask stands for a value that is not shown.
const Mask = "••••••"

func (in *Input) secret(key string) bool { return in != nil && in.Secret != nil && in.Secret(key) }

// Shown is a setting as an error, a note or a question may say it.
func (in *Input) Shown(key string) string {
	if v := in.Settings[key]; v == "" || !in.secret(key) {
		return HidePasswords(key, v)
	}
	return Mask
}

// World is where things live: the home directory, coswitch's own directories, the secret store.
type World struct {
	Home     string
	StateDir string // ~/.local/state/coswitch
	ConfDir  string // ~/.config/coswitch
	Secrets  func() (SecretStore, error)
}

// SecretStore is where secret values live (see package secret). Get returns secret.ErrNotFound for
// an item the store does not have.
type SecretStore interface {
	Get(item string) (string, error)
	Where() string
}

// repair is what to do about a setting that cannot be applied: change it where it is saved, or, for a
// value typed for this terminal, typed.
func (in *Input) repair(key, typed string) string {
	if context := in.savedIn(key); context != "" {
		return "`coswitch edit " + context + "` changes the saved value"
	}
	return typed
}

// savedIn is the context that saves a setting, as a shell takes it, "" for a value typed here.
func (in *Input) savedIn(key string) string {
	if in.Owner == nil {
		return ""
	}
	context := in.Owner(key)
	if context != "" && !plainName.MatchString(context) {
		context = terminal.Quote(context)
	}
	return context
}

var plainName = regexp.MustCompile(`^[A-Za-z0-9_.@/-]+$`)

// TerminalFile is where a plugin keeps a file for this terminal alone: StateDir/dir/<terminal>.ext.
// coswitch removes it when no setting asks for it any more, and once the terminal's shell exits.
func (in *Input) TerminalFile(dir, ext string) string {
	return filepath.Join(in.World.StateDir, dir, in.Terminal+"."+ext)
}

// Get returns one of this plugin's settings.
func (in *Input) Get(plugin, key string) string { return in.Settings[plugin+"."+key] }

// Setting is a key and value within a plugin's section.
type Setting struct {
	Key   string
	Value string
}

// Section returns a plugin's settings sorted by key.
func (in *Input) Section(plugin string) []Setting {
	var out []Setting
	for k, v := range in.Settings {
		if rest, ok := strings.CutPrefix(k, plugin+"."); ok {
			out = append(out, Setting{Key: rest, Value: v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Effect is what a terminal needs for its settings.
type Effect struct {
	Vars      []Var
	Path      []Dir  // directories to put first on PATH, in order
	Files     []File // files of coswitch's own to write
	Logins    []Login
	Notes     map[string]string // setting -> how it stands: "signed in, 7h59m left"
	Missing   map[string]string // setting -> what it points at that is not on this machine
	Cautions  map[string]string // setting -> why it may not do what it says
	Conflicts []string          // lines told as notes: what one setting replaced, what was left as it was
}

// Var is one variable to set (Value non-nil) or unset.
type Var struct {
	Name   string
	Value  *string
	Secret bool
	From   string // the setting behind it: "aws.profile"
}

type Dir struct{ Path, From string }

// File is a file coswitch writes for this terminal. The caller reads what is there now (nil when
// nothing is) and passes it to Describe and Same.
type File struct {
	Path     string
	Data     []byte
	From     string
	Describe func(old []byte) string // what is in Data, and how that differs from old
	Same     func(old []byte) bool   // optional: whether old already does what Data does
}

// Login is a sign-in needed before the switch, like an expired AWS SSO token.
type Login struct {
	About string
	Run   func() error
}

func (e *Effect) put(v Var) {
	for i, old := range e.Vars {
		if old.Name == v.Name {
			if old.From != v.From {
				e.Conflicts = append(e.Conflicts, fmt.Sprintf("%s: %s replaces %s", v.Name, v.From, old.From))
			}
			e.Vars[i] = v
			return
		}
	}
	e.Vars = append(e.Vars, v)
}

func (e *Effect) Set(name, value, from string) { e.put(Var{Name: name, Value: &value, From: from}) }
func (e *Effect) Unset(name, from string)      { e.put(Var{Name: name, From: from}) }
func (e *Effect) SetSecret(name, value, from string) {
	e.put(Var{Name: name, Value: &value, Secret: true, From: from})
}
func (e *Effect) PathFirst(dir, from string) { e.Path = append(e.Path, Dir{dir, from}) }
func (e *Effect) Note(setting, text string) {
	if e.Notes == nil {
		e.Notes = map[string]string{}
	}
	e.Notes[setting] = text
}
