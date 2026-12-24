package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// One rule decides what coswitch never shows: in change lines, setting lists, headers, previews,
// JSON, errors, Here and history. A variable is sensitive when its value came from the keychain or
// its name looks like a secret's (AWS_SECRET_ACCESS_KEY, API_TOKEN, DB_PASSWORD). A setting is
// sensitive when its key does (env.API_TOKEN, vault.token); the values under secrets: are only item
// names.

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

// writtenSetting is the setting key of s as written, as coswitch may show it. A sensitive one may
// keep its ${...} references, which hold no value: it is masked when it has any text of its own, or
// does not expand, since a password can look like a reference.
func (a *app) writtenSetting(key, context string, s config.Settings) string {
	raw := s[key]
	if !sensitiveSetting(key) {
		return raw
	}
	own := raw
	for _, ref := range config.Refs(raw) {
		own = strings.Replace(own, ref, "", 1)
	}
	if own != "" || !config.Resolves(s, key, context, a.reg.Resolve, a.state.BaseLookup(a.lookup)) {
		return mask
	}
	return raw
}

// secretArg says whether a typed argument is NAME=value with a secret's name.
func secretArg(arg string) bool {
	name, _, ok := strings.Cut(arg, "=")
	return ok && plugins.LooksSecret(name)
}

// redact takes the value of every secret argument out of a message: an error may repeat what was
// typed.
func redact(message string, args []string) string {
	for _, arg := range args {
		if _, value, _ := strings.Cut(arg, "="); !secretArg(arg) || value == "" {
			continue
		}
		quoted := strconv.Quote(arg) // as %q writes it: the name is escaped too
		for _, form := range []string{arg, quoted[1 : len(quoted)-1]} {
			name, _, _ := strings.Cut(form, "=")
			message = strings.ReplaceAll(message, form, name+"="+mask)
		}
	}
	return message
}

// scrub takes sensitive values out of a plugin's error. A plugin quotes the setting it refuses, and
// a plugin of the person's may print anything it was given, its environment included. A value of
// fewer than four characters stays: it protects nothing, and masking it would break the commands the
// error says to run. This is for free text only: what show masks, it masks at any length.
func (a *app) scrub(p *plan, err error) error {
	var values []string
	for key, v := range p.settings {
		// The value under secrets: is the item's name.
		if !strings.HasPrefix(key, "secrets.") && p.hidden(key) {
			values = append(values, v)
		}
	}
	for _, v := range p.effect.Vars {
		if v.Value != nil && sensitiveVar(v.Name, v.Secret) {
			values = append(values, *v.Value)
		}
	}
	// A ${...} reads the terminal as it was before coswitch, which the environment may no longer show.
	for _, raw := range p.raw {
		for _, ref := range config.Refs(raw) {
			if name := strings.TrimSpace(ref[2 : len(ref)-1]); plugins.LooksSecret(name) {
				v, _ := p.input.Base(name)
				values = append(values, v)
			}
		}
	}
	for _, entry := range os.Environ() {
		if name, v, _ := strings.Cut(entry, "="); sensitiveVar(name, a.state.HoldsSecret(name)) {
			values = append(values, v)
		}
	}
	// Longest first, so a value inside another one leaves none of the longer one behind.
	slices.SortFunc(values, func(x, y string) int { return len(y) - len(x) })
	message := err.Error()
	for _, v := range values {
		v = strings.TrimSpace(v)
		if utf8.RuneCountInString(v) < 4 {
			continue
		}
		quoted := strconv.Quote(v) // as %q writes it
		message = strings.ReplaceAll(message, v, mask)
		message = strings.ReplaceAll(message, quoted[1:len(quoted)-1], mask)
	}
	if message == err.Error() {
		return err
	}
	return errors.New(message)
}

// expandError keeps a secret out of the error of its ${...}: a password with ${ in it would
// otherwise have that part quoted back as the name of a setting.
func (a *app) expandError(f terminal.Frame, err error) error {
	key, rest, _ := strings.Cut(err.Error(), " ")
	if !strings.HasPrefix(rest, "uses ${") || !sensitiveSetting(key) {
		return err
	}
	repair := "type it with $${ for a literal ${"
	if owner := a.owner(f, key); owner != "" {
		repair = "write a literal ${ as $${ with `coswitch edit " + shellWord(owner) + "`"
	}
	return fmt.Errorf("%s has a ${...} that names no setting\n%s", key, repair)
}
