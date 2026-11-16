// Package plugins turns settings into changes to one terminal. Each part of a context (aws,
// kubernetes, versions, ...) is a Plugin; a user's own plugins are executables adapted to the same
// interface (see external.go).
package plugins

import (
	"fmt"
	"sort"
	"strings"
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

// Chooser is a plugin that can list what a key may be set to, for pickers.
type Chooser interface {
	Choices(in *Input, key string) ([]Choice, error)
}

// AnyName is the key of plugins that take any variable name (env, secrets).
const AnyName = "NAME"

// Key describes one setting for `coswitch set`, the panel, --help and the default config.
type Key struct {
	Name    string
	Help    string // what it does
	Changes string // what it changes in the terminal
	Example string
}

type Choice struct {
	Value string
	Note  string
}

// Input is what a plugin reads.
type Input struct {
	Settings map[string]string // every setting of this terminal, ${...} already filled in
	Raw      map[string]string // the same, as written
	Context  string            // the context's name, or "" for a terminal with changes only
	Terminal string            // a name for this terminal's own files
	Base     func(string) (string, bool)
	World    World
}

// World is the part of the outside world plugins read, so tests can replace it.
type World struct {
	Home     string
	StateDir string // ~/.local/state/coswitch
	ConfDir  string // ~/.config/coswitch
	Run      func(name string, args ...string) ([]byte, error)
	Secrets  func() (SecretStore, error)
}

// SecretStore is where secret values live (see package secret).
type SecretStore interface {
	Get(item string) (string, error)
	Where() string
}

// Get returns one of this plugin's settings.
func (in *Input) Get(plugin, key string) string { return in.Settings[plugin+"."+key] }

// Section returns a plugin's settings by key, sorted by key.
func (in *Input) Section(plugin string) [][2]string {
	var out [][2]string
	for k, v := range in.Settings {
		if rest, ok := strings.CutPrefix(k, plugin+"."); ok {
			out = append(out, [2]string{rest, v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// Effect is what a terminal needs for its settings.
type Effect struct {
	Vars      []Var
	Path      []Dir  // directories to put first on PATH, in order
	Files     []File // files of coswitch's own to write
	Logins    []Login
	Notes     map[string]string // setting -> how it stands: "signed in, 7h59m left"
	Conflicts []string
}

// Var is one variable to set (Value non-nil) or unset.
type Var struct {
	Name   string
	Value  *string
	Secret bool
	From   string // the setting behind it: "aws.profile"
}

type Dir struct{ Path, From string }

// File is a file coswitch writes for this terminal. About says what is in it, and how that differs
// from what was there.
type File struct {
	Path  string
	Data  []byte
	About string
	From  string
	Same  func(old []byte) bool // optional: whether an existing file already does what Data does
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

// Builtins are the plugins that ship with coswitch, in the order they apply. env and secrets come
// last so a variable written by hand wins over one a plugin sets.
func Builtins() []Plugin {
	return []Plugin{AWS{}, Kubernetes{}, Versions{}, Venv{}, Git{}, Docker{}}
}

// Last are applied after every other plugin, the user's included.
func Last() []Plugin { return []Plugin{Env{}, Secrets{}} }
