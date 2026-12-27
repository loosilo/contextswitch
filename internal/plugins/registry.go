package plugins

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// Registry is the plugins in use, in the order they apply: the built-ins, the user's, then env and
// secrets, so that a variable written by hand wins over one a plugin sets.
type Registry struct {
	List     []Plugin
	Problems []Problem // the user's plugins that are not in use as they are written
	byName   map[string]Plugin
	mine     map[string]bool
	replaced map[[2]string]bool // a setting and a plain value of it that took a secret's place
}

// Problem is what is wrong with a file of the user's.
type Problem struct {
	Path   string
	Err    error
	Rename bool // it is the file's name that is wrong, not what is in it
}

func (p Problem) Error() string { return p.Path + ": " + p.Err.Error() }

// NewRegistry puts the user's plugins with the built-in ones. A plugin of theirs comes before
// a built-in with the same name, except for the sections reserved in 0.1.0.
func NewRegistry(user []Plugin) *Registry {
	r := &Registry{byName: map[string]Plugin{}, mine: map[string]bool{}}
	var mine []Plugin
	for _, p := range user {
		if b, broken := p.(*Broken); broken {
			r.Problems = append(r.Problems, Problem{Path: b.path, Err: b.err})
		}
		if err := CheckName(p.Name()); err != nil {
			r.Problems = append(r.Problems, Problem{Source(p), fmt.Errorf("%w; rename the file", err), true})
			continue
		}
		r.mine[p.Name()] = true
		mine = append(mine, p)
	}
	builtins := slices.Concat([]Plugin{Git{}, Versions{}, Venv{}, Docker{}}, builtinTools(), []Plugin{AWS{}, Kubernetes{}})
	builtins = slices.DeleteFunc(builtins, func(p Plugin) bool { return r.mine[p.Name()] })
	last := []Plugin{Env{}, Secrets{}}
	for _, p := range slices.Concat(builtins, mine, last) {
		r.List = append(r.List, p)
		r.byName[p.Name()] = p
		part := r.Part(p)
		terminal.NameLane(p.Name(), part.Name)
		if _, theirs := p.(*External); theirs {
			continue // its keys are asked for only when they are needed: that runs it
		}
		for _, k := range p.Keys() {
			if part.Each {
				full, lane := p.Name()+"."+k.Name, k.Name
				if r.shadowedLane(lane) {
					lane = full
				}
				terminal.NameLane(full, lane)
			}
			if k.Empty && k.Name != AnyName {
				terminal.NameEmpty(p.Name() + "." + k.Name)
			}
		}
	}
	return r
}

// Part is what a plugin's settings are called when they are shown and switched as one.
func (r *Registry) Part(p Plugin) Part {
	part := Part{Name: p.Name(), Label: p.Name()}
	if named, ok := p.(Parter); ok {
		part = named.Part()
	} else if keys := p.Keys(); len(keys) > 0 && keys[0].Name != AnyName {
		part.Main = keys[0].Name
	}
	if r.mine[p.Name()] {
		part.Name = r.NamedLane(p.Name())
		if part.Name != p.Name() {
			part.Label = p.Name() + " plugin"
		}
	} else {
		if r.shadowedLane(part.Name) {
			part.Name = p.Name()
		}
		part.Also = slices.DeleteFunc(slices.Clone(part.Also), r.shadowedLane)
	}
	return part
}

// Main is the key of a plugin that one value stands for, "" when none leads.
func (r *Registry) Main(p Plugin) string {
	if theirs, ok := p.(*External); ok {
		if keys := theirs.Keys(); len(keys) > 0 {
			return keys[0].Name
		}
		if theirs.unasked != nil {
			return toolName // Unasked tells the context that uses it
		}
	}
	return r.Part(p).Main
}

// Short is the setting a name stands for when a context gives it one value: `docker: colima` is
// docker.context, `node: "22"` is versions.node, and `API_URL: ...` is a variable. "" for none.
func (r *Registry) Short(name string) string {
	if r.mine[name] {
		if full := scalarAlias(name); full != "" {
			return full
		}
	}
	if plugin := r.Plugin(name); plugin != "" {
		name = plugin
	}
	if p := r.byName[name]; p != nil {
		if main := r.Main(p); main != "" {
			return name + "." + main
		}
		return ""
	}
	full, err := r.Resolve(name)
	if err != nil {
		return ""
	}
	return full
}

// Plugin is the plugin a name in a context stands for: its own name, the name of its lane, or another word
// for it. variables is env, k8s is kubernetes. "" for none.
func (r *Registry) Plugin(name string) string {
	if r.byName[name] != nil {
		return name
	}
	for _, p := range r.List {
		if part := r.Part(p); part.Name == name || slices.Contains(part.Also, name) {
			return p.Name()
		}
	}
	return ""
}

// LooksSecret says whether a setting's value is a secret by its name, or by the variables it sets. The
// values under secrets are names of keychain items.
func (r *Registry) LooksSecret(full string) bool {
	plugin, name, _ := strings.Cut(full, ".")
	if plugin == "secrets" {
		return false
	}
	switch p := r.byName[plugin].(type) {
	case *Tool:
		if slices.ContainsFunc(p.keys, func(k toolKey) bool { return k.Name == name && k.Secret }) {
			return true
		}
	case *Broken:
		return true // nobody can say
	}
	return LooksSecret(name)
}

// Replaced notes a plain value that took a keychain secret's place.
func (r *Registry) Replaced(full, value string) {
	if r.replaced == nil {
		r.replaced = map[[2]string]bool{}
	}
	r.replaced[[2]string{full, value}] = true
}

// TookSecretsPlace says whether Replaced was told of this value of this setting.
func (r *Registry) TookSecretsPlace(full, value string) bool {
	return r.replaced[[2]string{full, value}]
}

// Leaks says whether a script of the user's puts a setting's value in a variable named like a secret, as
// YAML says of a tool. Only running it tells: until it has run with that value nobody knows, and the value
// is not shown.
func (r *Registry) Leaks(full, value string) bool {
	plugin, name, _ := strings.Cut(full, ".")
	e, theirs := r.byName[plugin].(*External)
	return theirs && value != "" && e.leaks(name, value)
}

// Unasked is why the keys of a script that settings in s are for are not known, nil when none is missing.
func (r *Registry) Unasked(s map[string]string) error {
	for _, full := range slices.Sorted(maps.Keys(s)) {
		plugin, _, _ := strings.Cut(full, ".")
		if e, theirs := r.byName[plugin].(*External); theirs && e.unasked != nil {
			return e.unasked
		}
	}
	return nil
}

// Stopped is why plugins that were asked for their keys had to be stopped, whether a context uses them or not.
func (r *Registry) Stopped() (why []error) {
	for _, p := range r.List {
		var s stopped
		if e, theirs := p.(*External); theirs && errors.As(e.unasked, &s) {
			why = append(why, s)
		}
	}
	return why
}

// Learn runs the scripts whose settings are in s, so that Leaks can tell.
func (r *Registry) Learn(in *Input, s map[string]string) {
	for _, p := range r.List {
		e, theirs := p.(*External)
		if !theirs {
			continue
		}
		ask := false
		for full, value := range s {
			if name, ok := strings.CutPrefix(full, e.name+"."); ok && value != "" && !e.told(name, value) {
				if ask = !strings.Contains(value, "${"); !ask {
					break // it is not the value yet
				}
			}
		}
		if ask {
			of := *in
			of.Settings = s
			_ = e.Apply(&of, &Effect{})
		}
	}
}

// Same says whether a setting is as it is in was. One set to nothing differs from one left out, where
// nothing is a value: a variable, or no cluster at all.
func (r *Registry) Same(full, value string, was map[string]string) bool {
	old, had := was[full]
	if value != old || had || value != "" {
		return value == old
	}
	plugin, name, _ := strings.Cut(full, ".")
	p := r.byName[plugin]
	return p == nil || !slices.ContainsFunc(p.Keys(), func(k Key) bool { return k.Empty && (k.Name == name || k.Name == AnyName) })
}

// Said is a setting's name as messages have it: "terraform" for terraform.name, the one setting of a
// tool that has one, and else its full name.
func (r *Registry) Said(full string) string {
	plugin, name, _ := strings.Cut(full, ".")
	if name == toolName && alone(r.byName[plugin]) && r.NamedLane(plugin) == plugin {
		return plugin
	}
	if (plugin == "env" || plugin == "versions") && config.Short(name) == full { // API_URL and node, as a context has them
		return name
	}
	return full
}

// Gives are the variables setting full gives a terminal, as its plugin declares them. None for a script's
// plugin, which only running it tells, nor for kubectl: KUBECONFIG is a list a context adds its file to.
func (r *Registry) Gives(full string) []string {
	plugin, name, _ := strings.Cut(full, ".")
	switch r.byName[plugin].(type) {
	case nil, Kubernetes, *External, *Broken:
		return nil
	case Env, Secrets:
		return []string{name}
	}
	changes, _, _ := strings.Cut(r.Key(full).Changes, ";")
	var out []string
	for _, v := range strings.Split(changes, ", ") {
		if IsVariable(v) && v != "PATH" {
			out = append(out, v)
		}
	}
	return out
}

// alone says whether a plugin is a tool with one setting. Nobody wrote the name that setting has.
func alone(p Plugin) bool {
	t, ok := p.(*Tool)
	return ok && len(t.keys) == 1 && t.keys[0].Name == toolName
}

// Label is what the screen calls a setting: a variable by its name, a part's leading key by the part's,
// and any other key by both.
func (r *Registry) Label(full string) string {
	plugin, name, _ := strings.Cut(full, ".")
	p := r.byName[plugin]
	if p == nil {
		return full
	}
	part := r.Part(p)
	if part.Name == terminal.Variables {
		return name
	}
	for _, k := range p.Keys() {
		if k.Name == name && k.Label != "" {
			return k.Label
		}
	}
	if name == r.Main(p) {
		return part.Label
	}
	return part.Label + " " + name
}

func (r *Registry) Get(name string) Plugin { return r.byName[name] }

// Key is what a plugin says of a setting.
func (r *Registry) Key(full string) Key {
	plugin, name, _ := strings.Cut(full, ".")
	if p := r.byName[plugin]; p != nil {
		for _, k := range p.Keys() {
			if k.Name == name {
				return k
			}
		}
	}
	return Key{Name: name}
}

var varName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// IsVariable says whether a name is an environment variable's (UPPER_CASE).
func IsVariable(name string) bool { return varName.MatchString(name) }

// Resolve turns what a person typed into a setting's full name: "namespace" is
// "kubernetes.namespace", "API_URL" is "env.API_URL". A short name must belong to one plugin only.
func (r *Registry) Resolve(name string) (string, error) {
	if plugin, key, ok := strings.Cut(name, "."); ok {
		p := r.byName[plugin]
		if p == nil {
			hint := suggest(plugin, r.names())
			if hint == "" {
				hint = " (the plugins are " + strings.Join(r.names(), ", ") + ")"
			}
			return "", fmt.Errorf("%s is not a setting: there is no plugin %q%s", name, plugin, hint)
		}
		if hasKey(p, key) {
			return name, nil
		}
		var keys []string
		for _, k := range p.Keys() {
			keys = append(keys, k.Name)
		}
		return "", fmt.Errorf("%s is not a setting: %s has %s%s", name, plugin, strings.Join(keys, ", "), suggest(key, keys))
	}
	if IsVariable(name) {
		return "env." + name, nil
	}
	if p := r.byName[name]; p != nil && !(r.mine[name] && scalarAlias(name) != "" && originalShort(name)) {
		if main := r.Main(p); main != "" {
			return name + "." + main, nil
		}
	}
	// A new built-in key cannot take a short reference that a user's plugin already answers to.
	var found []string
	if originalShort(name) {
		found = r.withKey(name, func(p Plugin) bool { return reservedSection(p.Name()) })
	}
	for _, of := range []func(Plugin) bool{func(p Plugin) bool { return r.mine[p.Name()] }, func(p Plugin) bool { return !r.mine[p.Name()] }} {
		if len(found) == 0 {
			found = r.withKey(name, of)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("%s is not a setting%s", name, suggest(name, r.AllKeys()))
	}
	return "", fmt.Errorf("%s is ambiguous: say %s", name, strings.Join(found, " or "))
}

// withKey are the settings called name among the plugins of a kind.
func (r *Registry) withKey(name string, of func(Plugin) bool) []string {
	var found []string
	for _, p := range r.List {
		if of(p) && !alone(p) && slices.ContainsFunc(p.Keys(), func(k Key) bool { return k.Name == name }) {
			found = append(found, p.Name()+"."+name)
		}
	}
	return found
}

// Each calls fn with every setting's full name, plugin by plugin and key by key. A key that takes
// any variable name stands for each of the plugin's settings in have, sorted.
func (r *Registry) Each(have map[string]string, fn func(p Plugin, k Key, full string)) {
	for _, p := range r.List {
		for _, k := range p.Keys() {
			if k.Name != AnyName {
				fn(p, k, p.Name()+"."+k.Name)
				continue
			}
			for _, full := range slices.Sorted(maps.Keys(have)) {
				if strings.HasPrefix(full, p.Name()+".") {
					fn(p, k, full)
				}
			}
		}
	}
}

// EachSet is Each over the settings in have, without asking a plugin of the person's what its keys
// are: that would run it.
func (r *Registry) EachSet(have map[string]string, fn func(p Plugin, k Key, full string)) {
	for _, p := range r.List {
		switch p.(type) {
		case *External, *Broken:
		default:
			(&Registry{List: []Plugin{p}}).Each(have, fn)
			continue
		}
		for _, full := range slices.Sorted(maps.Keys(have)) {
			if name, ok := strings.CutPrefix(full, p.Name()+"."); ok {
				fn(p, Key{Name: name}, full)
			}
		}
	}
}

func hasKey(p Plugin, key string) bool {
	if _, broken := p.(*Broken); broken {
		return true // the context that uses it is told what is wrong
	}
	keys := p.Keys()
	if theirs, ok := p.(*External); ok && theirs.unasked != nil {
		return true // so is this one
	}
	for _, k := range keys {
		if k.Name == key || (k.Name == AnyName && IsVariable(key)) {
			return true
		}
	}
	return false
}

func (r *Registry) names() []string {
	var out []string
	for _, p := range r.List {
		out = append(out, p.Name())
	}
	return out
}

// AllKeys lists every setting's full name and short name, for suggestions and completion.
func (r *Registry) AllKeys() []string {
	var out []string
	for _, p := range r.List {
		for _, k := range p.Keys() {
			switch {
			case k.Name == AnyName:
			case alone(p):
				out = append(out, r.Said(p.Name()+"."+k.Name))
			default:
				out = append(out, p.Name()+"."+k.Name, k.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// suggest returns ". Did you mean x?" for the closest of the candidates, if one is close.
func suggest(typed string, candidates []string) string {
	if s := Closest(typed, candidates); s != "" {
		return fmt.Sprintf(". Did you mean %s?", s)
	}
	return ""
}

// Closest returns the candidate nearest to typed, or "" if none is near.
func Closest(typed string, candidates []string) string {
	best, bestD := "", len(typed)/2+1
	for _, c := range candidates {
		if d := editDistance([]byte(typed), []byte(c)); d != 0 && d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

// EditDistance counts single-character insertions, deletions and substitutions.
func EditDistance(a, b string) int {
	return editDistance([]rune(a), []rune(b))
}

func editDistance[T comparable](left, right []T) int {
	prev := make([]int, len(right)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(left); i++ {
		cur := []int{i}
		for j := 1; j <= len(right); j++ {
			cost := 1
			if left[i-1] == right[j-1] {
				cost = 0
			}
			cur = append(cur, min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost))
		}
		prev = cur
	}
	return prev[len(right)]
}
