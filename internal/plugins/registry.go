package plugins

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Registry is the plugins in use, in the order they apply: the built-ins, the user's, then env and
// secrets, so that a variable written by hand wins over one a plugin sets.
type Registry struct {
	List   []Plugin
	byName map[string]Plugin
}

func NewRegistry(user []Plugin) *Registry {
	r := &Registry{byName: map[string]Plugin{}}
	builtins := []Plugin{AWS{}, Kubernetes{}, Versions{}, Venv{}, Git{}, Docker{}}
	for _, group := range [][]Plugin{builtins, user, {Env{}, Secrets{}}} {
		for _, p := range group {
			if _, dup := r.byName[p.Name()]; dup {
				continue // a user plugin cannot replace a built-in
			}
			r.List = append(r.List, p)
			r.byName[p.Name()] = p
		}
	}
	return r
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
