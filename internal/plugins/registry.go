package plugins

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// Registry is the plugins in use, in the order they apply: the built-ins, the user's, then env and
// secrets, so that a variable written by hand wins over one a plugin sets.
type Registry struct {
	List   []Plugin
	byName map[string]Plugin
}

func NewRegistry(user []Plugin) *Registry {
	r := &Registry{byName: map[string]Plugin{}}
	builtins := []Plugin{Git{}, Versions{}, Venv{}, Docker{}}
	builtins = append(builtins, builtinTools()...)
	builtins = append(builtins, AWS{}, Kubernetes{})
	taken := map[string]bool{terminal.Variables: true, "folder": true} // words that already mean something
	for i, group := range [][]Plugin{builtins, user, {Env{}, Secrets{}}} {
		for _, p := range group {
			part := r.Part(p)
			if i == 1 && (taken[p.Name()] || !plainName.MatchString(p.Name()) || strings.Contains(p.Name(), ".")) {
				continue // a user plugin cannot replace a built-in
			}
			taken[p.Name()], taken[part.Name] = true, true
			r.List = append(r.List, p)
			r.byName[p.Name()] = p
			terminal.NameLane(p.Name(), part.Name)
		}
	}
	return r
}

// Part is what a plugin's settings are called when they are shown and switched as one.
func (r *Registry) Part(p Plugin) Part {
	if named, ok := p.(Parter); ok {
		return named.Part()
	}
	part := Part{Name: p.Name(), Label: p.Name()}
	if keys := p.Keys(); len(keys) > 0 && keys[0].Name != AnyName {
		part.Main = keys[0].Name
	}
	return part
}

// Main is the key of a plugin that one value stands for, "" when none leads.
func (r *Registry) Main(p Plugin) string {
	if theirs, ok := p.(*External); ok {
		if keys := theirs.Keys(); len(keys) > 0 {
			return keys[0].Name
		}
	}
	return r.Part(p).Main
}

// Short is the setting a name stands for when a context gives it one value: `docker: colima` is
// docker.context, `node: "22"` is versions.node, and `API_URL: ...` is a variable. "" for none.
func (r *Registry) Short(name string) string {
	for _, p := range r.List {
		if slices.Contains(r.Part(p).Also, name) {
			name = p.Name()
		}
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
	if t, ok := r.byName[plugin].(*Tool); ok && name == toolName && len(t.keys) == 1 {
		return plugin
	}
	return full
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
	if p := r.byName[name]; p != nil { // a part, for its leading setting
		if main := r.Main(p); main != "" {
			return name + "." + main, nil
		}
	}
	var found []string
	for _, p := range r.List {
		for _, k := range p.Keys() {
			if k.Name == name {
				found = append(found, p.Name()+"."+name)
			}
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
		if _, theirs := p.(*External); !theirs {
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
	for _, k := range p.Keys() {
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
			if k.Name != AnyName {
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
		if d := editDistance([]byte(typed), []byte(c)); d < bestD {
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
