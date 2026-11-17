package cli

import (
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

// One rule decides what coswitch never shows: in change lines, setting lists, headers, previews,
// JSON, the panel and history. A variable is sensitive when its value came from the keychain or its
// name looks like a secret's (AWS_SECRET_ACCESS_KEY, API_TOKEN, DB_PASSWORD). A setting is sensitive
// when its key does (env.API_TOKEN, vault.token); the values under secrets: are only item names.

const mask = "••••••"

// sensitiveVar says whether a variable is sensitive. secret is whether it is already known to be:
// a keychain value, or one the terminal's state keeps only a hash of.
func sensitiveVar(name string, secret bool) bool {
	return secret || plugins.LooksSecret(name)
}

func sensitiveSetting(key string) bool {
	plugin, name, _ := strings.Cut(key, ".")
	return plugin != "secrets" && plugins.LooksSecret(name)
}

// hidden says whether a setting of the plan is sensitive: by its own key, or because its value
// uses a sensitive setting, a keychain secret or a sensitive variable through ${...}.
func (p *plan) hidden(key string) bool {
	if p.hide == nil {
		p.hide = map[string]bool{}
	}
	if h, ok := p.hide[key]; ok {
		return h
	}
	p.hide[key] = false // a cycle cannot make itself sensitive
	h := sensitiveSetting(key) || strings.HasPrefix(key, "secrets.")
	for _, ref := range config.Refs(p.raw[key]) {
		name := strings.TrimSpace(ref[2 : len(ref)-1])
		if plugins.IsVariable(name) {
			h = h || plugins.LooksSecret(name)
		} else if full, err := p.resolve(name); err == nil {
			h = h || p.hidden(full)
		}
	}
	p.hide[key] = h
	return h
}

// shown is a setting's value as the plan may show it.
func (p *plan) shown(key, value string) string {
	if value != "" && p.hidden(key) && !strings.HasPrefix(key, "secrets.") {
		return mask
	}
	return value
}

// shownSetting is a setting's value as coswitch may show it, without a plan.
func shownSetting(key, value string) string {
	if value != "" && sensitiveSetting(key) {
		return mask
	}
	return value
}
