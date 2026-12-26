// Package terminal holds one terminal's state and works out the variables to change in it.
//
// The state lives in the terminal's own environment (COSWITCH_STATE), so it belongs to that
// terminal by construction: another terminal cannot see it, and a shell started from this one
// inherits it.
package terminal

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Variables coswitch keeps for itself. Prompts can read COSWITCH_CONTEXT and COSWITCH_PROMPT.
const (
	VarState   = "COSWITCH_STATE"
	VarContext = "COSWITCH_CONTEXT" // the context's name
	VarPrompt  = "COSWITCH_PROMPT"  // the name, with * when changed here and ! when confirm is on
	VarExpires = "COSWITCH_EXPIRES" // unix time the context expires at, read by the shell hook
)

// Frame is what the terminal was asked for: a context, and changes made in this terminal only.
type Frame struct {
	Context string            `json:"c,omitempty"`
	Set     map[string]string `json:"s,omitempty"`
	Lanes   map[string]string `json:"l,omitempty"` // lane (aws, kubectl) -> the other context it was taken from
	Edited  map[string]string `json:"e,omitempty"` // lane -> the context it was taken from, before a value of it was changed by hand
	Over    map[string]bool   `json:"v,omitempty"` // variables typed here over a value the keychain keeps
	Reason  string            `json:"r,omitempty"`
	At      int64             `json:"t,omitempty"`
	Expires int64             `json:"x,omitempty"`
	Guarded bool              `json:"g,omitempty"`
	Moved   *Move             `json:"d,omitempty"` // the folder move made with this frame, for `coswitch back`
}

// Move is coswitch taking the terminal from one folder to another.
type Move struct {
	From string `json:"f"`
	To   string `json:"t"`
}

func (f Frame) Empty() bool { return f.Context == "" && len(f.Set) == 0 && len(f.Lanes) == 0 }

// Prompt is the frame as COSWITCH_PROMPT shows it: acme-dev, acme-dev* or acme-prod!.
func (f Frame) Prompt() string {
	p := f.Context
	if p == "" && len(f.Set) > 0 {
		p = "-"
	}
	if len(f.Set) > 0 || len(f.Lanes) > 0 {
		p += "*"
	}
	if f.Guarded {
		p += "!"
	}
	return p
}

type State struct {
	Frame
	Back    []Frame            `json:"b,omitempty"` // earlier frames, for `coswitch back`
	Base    map[string]*string `json:"o,omitempty"` // each variable's value before coswitch changed it
	Applied map[string]string  `json:"a,omitempty"` // what coswitch set, for drift; secrets hashed
	Path    []string           `json:"p,omitempty"` // directories coswitch put first on PATH
	Hidden  []bool             `json:"h,omitempty"` // which of Path must not be shown; nil: none
	Folder  *Move              `json:"f,omitempty"` // from before the first move to the last one, for `coswitch off`
	By      map[string]string  `json:"y"`           // the setting behind each variable in Applied; nil: not kept
	Given   map[string]Given   `json:"n"`           // each setting as it was at the last switch; nil: not kept
}

// Given is a setting as a terminal was switched with it: what says whether its context has said
// something else since. A secret one is kept as a short hash.
type Given struct {
	Value  string `json:"v,omitempty"`
	Hashed bool   `json:"h,omitempty"`
}

// AsGiven is value as State.Given keeps it.
func AsGiven(value string, secret bool) Given {
	if secret {
		return Given{expect(&value, true), true}
	}
	return Given{Value: value}
}

// Is says whether value is the one that was given.
func (g Given) Is(value string) bool { return g == AsGiven(value, g.Hashed) }

// Gave says whether coswitch gave the variable name the value v, or unset it when v is nil.
func (s *State) Gave(name string, v *string) bool {
	want, ok := s.Applied[name]
	return ok && expect(v, hashed(want)) == want
}

// Dir is a directory to put first on PATH.
type Dir struct {
	Path   string
	Secret bool
}

const maxBack = 20

// Load reads the state from the environment. A state that cannot be read is an empty one.
func Load(getenv func(string) string) *State {
	s := &State{}
	if raw := getenv(VarState); raw != "" {
		if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
			_ = json.Unmarshal(b, s)
		}
	}
	return s
}

// Copy returns a state that can be changed without changing s, for previews.
func (s *State) Copy() *State {
	c := *s
	c.Back = append([]Frame(nil), s.Back...)
	c.Path, c.Hidden = slices.Clone(s.Path), slices.Clone(s.Hidden)
	c.Base, c.Applied, c.By, c.Given = maps.Clone(s.Base), maps.Clone(s.Applied), maps.Clone(s.By), maps.Clone(s.Given)
	return &c
}

// Push makes f the current frame and keeps the old one for back.
func (s *State) Push(f Frame) {
	s.Back = append(s.Back, s.Frame)
	if len(s.Back) > maxBack {
		s.Back = s.Back[len(s.Back)-maxBack:]
	}
	s.Frame = f
}

// Pop goes back to the previous frame.
func (s *State) Pop() bool {
	if len(s.Back) == 0 {
		return false
	}
	s.Frame = s.Back[len(s.Back)-1]
	s.Back = s.Back[:len(s.Back)-1]
	return true
}

// HoldsSecret says whether coswitch set the variable name from a secret.
func (s *State) HoldsSecret(name string) bool { return hashed(s.Applied[name]) }

// Sets says whether coswitch gave the variable name a value, rather than unsetting it or leaving it alone.
func (s *State) Sets(name string) bool {
	v, ok := s.Applied[name]
	return ok && v != expect(nil, false)
}

// BaseLookup returns a variable as it was before coswitch changed it.
func (s *State) BaseLookup(lookup func(string) (string, bool)) func(string) (string, bool) {
	return func(k string) (string, bool) {
		if k == "PATH" {
			v, ok := lookup(k)
			return RemovePath(v, s.Path), ok
		}
		if old, managed := s.Base[k]; managed {
			if old == nil {
				return "", false
			}
			return *old, true
		}
		return lookup(k)
	}
}

// Var is one variable the terminal should have; Value nil means unset.
type Var struct {
	Name   string
	Value  *string
	Secret bool
	From   string
}

// Change is one variable going from Old to New (nil: unset).
type Change struct {
	Name     string
	Old, New *string
	Secret   bool
	From     string   // the setting behind it; "" when coswitch puts back what was there before
	Added    []string // for PATH: directories put first
	Removed  []string // for PATH: directories taken out
	Hidden   []string // for PATH: directories in it, before or after, that must not be shown
	Internal bool     // one of coswitch's own variables
}

// Apply moves the terminal to vars and path and returns what changes. Variables coswitch no longer
// sets go back to the value they had before coswitch.
func (s *State) Apply(vars []Var, path []Dir, lookup func(string) (string, bool)) []Change {
	if s.Base == nil {
		s.Base = map[string]*string{}
	}
	cur := func(k string) *string {
		if v, ok := lookup(k); ok {
			return &v
		}
		return nil
	}
	want := map[string]Var{}
	for _, v := range vars {
		want[v.Name] = v
	}
	var out []Change
	for _, k := range slices.Sorted(maps.Keys(s.Applied)) {
		if _, still := want[k]; !still {
			out = append(out, Change{Name: k, Old: cur(k), New: s.Base[k], Secret: hashed(s.Applied[k])})
			delete(s.Base, k)
		}
	}
	applied := map[string]string{}
	for _, v := range vars {
		old := cur(v.Name)
		if _, ok := s.Base[v.Name]; !ok {
			s.Base[v.Name] = old
		}
		out = append(out, Change{Name: v.Name, Old: old, New: v.Value, Secret: v.Secret || hashed(s.Applied[v.Name]), From: v.From})
		applied[v.Name] = expect(v.Value, v.Secret)
	}
	s.Applied, s.By = applied, Behind(vars)
	if len(s.Path) > 0 || len(path) > 0 {
		var dirs, hidden []string
		var hide []bool
		for i, d := range s.Path {
			if i < len(s.Hidden) && s.Hidden[i] {
				hidden = append(hidden, d)
			}
		}
		for _, d := range path {
			dirs, hide = append(dirs, d.Path), append(hide, d.Secret)
			if d.Secret {
				hidden = append(hidden, d.Path)
			}
		}
		if !slices.Contains(hide, true) {
			hide = nil
		}
		old := cur("PATH")
		next := PrependPath(RemovePath(deref(old), s.Path), dirs)
		c := Change{Name: "PATH", Old: old, New: &next, Hidden: hidden}
		for _, d := range dirs {
			if !slices.Contains(s.Path, d) {
				c.Added = append(c.Added, d)
			}
		}
		for _, d := range s.Path {
			if !slices.Contains(dirs, d) {
				c.Removed = append(c.Removed, d)
			}
		}
		out = append(out, c)
		s.Path, s.Hidden = dirs, hide
	}
	if len(s.Base) == 0 {
		s.Base = nil
	}
	internal := map[string]string{VarContext: s.Context, VarPrompt: s.Frame.Prompt()}
	if s.Expires > 0 {
		internal[VarExpires] = fmt.Sprint(s.Expires)
	}
	if !(s.Frame.Empty() && len(s.Back) == 0 && s.Base == nil && len(s.Path) == 0) {
		internal[VarState] = s.encode()
	}
	for _, k := range []string{VarContext, VarPrompt, VarExpires, VarState} {
		var v *string
		if x := internal[k]; x != "" {
			v = &x
		}
		out = append(out, Change{Name: k, Old: cur(k), New: v, Internal: true})
	}
	var changed []Change
	for _, c := range out {
		if !same(c.Old, c.New) {
			changed = append(changed, c)
		}
	}
	return changed
}

// Behind is the setting behind each variable that has one of its own to show for it: one a setting
// gives a value, and a variable a context empties by its name. A variable unset only so that it does not
// outrank another setting is not of that setting, and is told by name.
func Behind(vars []Var) map[string]string {
	by := map[string]string{} // empty, not nil: there was none to keep
	for _, v := range vars {
		if v.From != "" && (v.Value != nil || v.From == "env."+v.Name) {
			by[v.Name] = v.From
		}
	}
	return by
}

// Drift lists the variables whose value changed since coswitch set them.
func (s *State) Drift(lookup func(string) (string, bool)) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(s.Applied)) {
		want := s.Applied[k]
		v, ok := lookup(k)
		got := expect(nil, false)
		if ok {
			got = expect(&v, hashed(want))
		}
		if got != want {
			out = append(out, k)
		}
	}
	if p, _ := lookup("PATH"); len(s.Path) > 0 && !strings.HasPrefix(p+":", strings.Join(s.Path, ":")+":") {
		out = append(out, "PATH")
	}
	return out
}

func (s *State) encode() string {
	b, _ := json.Marshal(s)
	return base64.RawURLEncoding.EncodeToString(b)
}

// expect is what drift compares: the value, or a short hash for a secret.
func expect(v *string, secret bool) string {
	if v == nil {
		return "\x00unset"
	}
	if secret {
		sum := sha256.Sum256([]byte(*v))
		return "sha256:" + hex.EncodeToString(sum[:8])
	}
	return *v
}

// hashed says whether a value expect returned is a secret's hash.
func hashed(expected string) bool { return strings.HasPrefix(expected, "sha256:") }

// RemovePath takes one occurrence of each directory out of a PATH value.
func RemovePath(path string, dirs []string) string {
	parts := strings.Split(path, ":")
	for _, d := range dirs {
		for i, p := range parts {
			if p == d {
				parts = append(parts[:i], parts[i+1:]...)
				break
			}
		}
	}
	return strings.Join(parts, ":")
}

func PrependPath(path string, dirs []string) string {
	if len(dirs) == 0 {
		return path
	}
	if path == "" {
		return strings.Join(dirs, ":")
	}
	return strings.Join(dirs, ":") + ":" + path
}

func same(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
