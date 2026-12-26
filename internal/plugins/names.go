package plugins

import (
	"fmt"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
)

// These sections already belonged to coswitch in 0.1.0. Adding a built-in does not reserve its name here.
func reservedSection(name string) bool {
	switch name {
	case "aws", "kubernetes", "versions", "venv", "git", "docker", "env", "secrets":
		return true
	}
	return false
}

// CheckName checks the spelling and the names reserved when script plugins first shipped.
func CheckName(name string) error {
	if !plainName.MatchString(name) || strings.Contains(name, ".") {
		return fmt.Errorf("%q cannot be a plugin's name", name)
	}
	if config.ReservedContextKey(name) || reservedSection(name) {
		return fmt.Errorf("a context has a meaning for %s already", name)
	}
	return nil
}

// scalarAlias keeps the scalar spellings that 0.2.1 accepted while refusing a plugin with that
// name. A map under a version name was never a spelling for versions.
func scalarAlias(name string) string {
	switch name {
	case "node", "python", "go":
		return "versions." + name
	case "kubectl", "k8s", "kube":
		return "kubernetes.context"
	}
	return ""
}

// oldSection reports the map or null spellings that 0.2.1 accepted under names that were
// free in 0.1.0. Keep the keys here fixed at that release: expanding them can capture a
// map that a person has already written for a plugin.
func oldSection(name string, keys, cleared []string) string {
	var plugin string
	var allowed func(string) bool
	switch name {
	case "kubectl", "k8s", "kube":
		plugin = "kubernetes"
		allowed = func(k string) bool {
			switch k {
			case "context", "namespace", "kubectl_namespace", "kubectl":
				return true
			}
			return false
		}
	case "variables":
		plugin, allowed = "env", IsVariable
	default:
		return ""
	}
	if slices.ContainsFunc(keys, func(k string) bool { return !allowed(k) }) {
		return ""
	}
	if len(keys) == 0 && len(cleared) > 0 && !slices.ContainsFunc(cleared, allowed) {
		return "" // clearing only unknown keys used to do nothing to this built-in
	}
	return plugin
}

// Section is the plugin a map or a whole-section null belongs to. A nil keys slice denotes
// null. A mapping under a plugin's name normally belongs to that plugin.
func (r *Registry) Section(name string, keys, cleared []string) string {
	if r.mine[name] {
		if old := oldSection(name, keys, cleared); old != "" {
			return old
		}
		if keys == nil && scalarAlias(name) != "" {
			return "" // null clears the old scalar setting, e.g. versions.node
		}
	}
	return r.Plugin(name)
}

// UserSource is the file for a name supplied by the user, if any.
func (r *Registry) UserSource(name string) string {
	if r.mine[name] {
		return Source(r.Get(name))
	}
	return ""
}

// NamedLane keeps the built-in lane spellings that were already in use in 0.2.1.
// A later built-in lane cannot take the plain name from a user's plugin.
func (r *Registry) NamedLane(name string) string {
	if scalarAlias(name) != "" || name == "variables" {
		return "plugin:" + name
	}
	return name
}

func (r *Registry) shadowedLane(name string) bool {
	return r.mine[name] && r.NamedLane(name) == name
}

// originalShort reports the keys people could already refer to by name in 0.1.0.
// Those references still prefer the original sections' keys.
func originalShort(name string) bool {
	switch name {
	case "profile", "region", "context", "namespace", "kubectl_namespace", "kubectl",
		"node", "python", "go", "path", "name", "email", "signing_key":
		return true
	}
	return false
}
