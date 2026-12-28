package cli

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// One decision, sensitive, says which settings coswitch never shows. Everything that prints a setting
// asks it about that setting: shown for a value as written, plan.shown for one with its ${...} filled
// in, plan.vars and plan.dirs for the variables and PATH folders a plan sets, and plugins.Input.Shown
// for what a plugin says. A plugin's error is searched for values too (scrub), since another program may
// have written it.
//
// A value that is not sensitive may still be an address with a password in it. Whatever prints a value
// that did not come from shown passes it through plugins.HidePasswords, and whatever prints one beside
// the value that replaced it through beside.

const mask = plugins.Mask

// sameButHidden is said of a value replaced by one that reads the same once its passwords are hidden.
const sameButHidden = "the same but for " + mask

// beside is one of two values that differ, as said next to the other one, which reads as now.
func beside(was, now string) string {
	if was == now && was != mask && strings.Contains(was, mask) {
		return sameButHidden
	}
	return was
}

// partly is whole when shown is a part of it: what a lane keeps to tell it from one that reads the same.
func partly(shown, whole string) string {
	if shown == whole || shown == mask {
		return ""
	}
	return whole
}

// sensitive says whether setting key of s is sensitive: its own name looks like a secret's
// (env.API_TOKEN, vault.token), as one of the variables it sets does, or its value refers, directly or through other settings, to a
// setting or variable whose name does, or to a keychain secret. So is a plain value that
// Replaced was told of. The values under secrets: are only the names of items.
func sensitive(s config.Settings, key string, reg *plugins.Registry) bool {
	hidden := func(name string) bool { return reg.LooksSecret(name) || reg.TookSecretsPlace(name, s[name]) }
	return hidden(key) || refersTo(s, key, reg, func(name string) bool {
		return strings.HasPrefix(name, "secrets.") || hidden(name) || reg.Leaks(name, s[name])
	})
}

func keychainDerived(s config.Settings, key string, reg *plugins.Registry) bool {
	return refersTo(s, key, reg, func(name string) bool { return strings.HasPrefix(name, "secrets.") })
}

func refersTo(s config.Settings, key string, reg *plugins.Registry, match func(string) bool) bool {
	seen := map[string]bool{}
	var leads func(string) bool
	leads = func(key string) bool {
		if seen[key] {
			return false
		}
		seen[key] = true
		for _, name := range config.Names(s[key]) {
			if stored := config.SecretReference(s, name); stored != "" && match(stored) {
				return true
			}
			if plugins.IsVariable(name) {
				if match("env." + name) {
					return true
				}
				continue
			}
			full, err := reg.Resolve(name)
			if err == nil && (match(full) || leads(full)) {
				return true
			}
		}
		return false
	}
	return leads(key)
}

// sensitiveVar says whether a variable is sensitive. secret is whether it is already known to be:
// a keychain value, one a sensitive setting gave, or one the terminal's state keeps only a hash of.
func sensitiveVar(name string, secret bool) bool {
	return secret || plugins.LooksSecret(name)
}

func (a *app) sensitive(s config.Settings, key string) bool {
	return sensitive(s, key, a.reg) || a.reg.Leaks(key, s[key])
}

func (p *plan) sensitive(key string) bool {
	value := p.settings[key]
	return sensitive(p.raw, key, p.reg) || p.reg.Leaks(key, value) && (p.asIs == nil || p.asIs(value))
}

// learn finds out what of some settings a script of the person's makes a secret, before they are said.
func (a *app) learn(s config.Settings) {
	a.reg.Learn(&plugins.Input{World: a.world}, s)
	see(s)
}

func seeContexts(cfg *config.Config) {
	for _, name := range cfg.Order {
		if _, settings, err := cfg.Resolve(name); err == nil {
			see(settings)
		}
	}
}

// see keeps the names of values read from a context, for plugins.HideInText.
func see(s config.Settings) {
	for key, value := range s {
		plugins.Seen(key, value)
	}
}

// shown is setting key of the plan, with its ${...} filled in, as coswitch may show it.
func (p *plan) shown(key string) string {
	value := p.settings[key]
	if value == "" || !p.sensitive(key) {
		return plugins.HidePasswords(key, value)
	}
	if p.address != nil && !p.reg.Leaks(key, value) {
		if form, ok := p.address(p.raw, key, p.frame.Context); ok {
			return form.shown
		}
	}
	return mask
}

// said is the value of variable name, as coswitch may show it.
func (a *app) said(name, value string, secret bool) string {
	if sensitiveVar(name, secret) {
		if shown, ok := a.valueAddress(name, value); ok {
			return shown
		}
		return mask
	}
	return plugins.HidePasswords(name, a.shortValue(value))
}

// shown is setting key of s as written, as coswitch may show it.
func (a *app) shown(s config.Settings, key string) string {
	return plugins.HidePasswords(key, a.logged(s, key))
}

// logged is setting key of s as history's file records it: a password in an address stays, as the file
// is not what a person is shown. A sensitive setting may keep its ${...} references, which hold no value:
// it is masked when it has any text of its own, or does not expand, since a password can look like a
// reference.
func (a *app) logged(s config.Settings, key string) string {
	raw := s[key]
	if raw == "" || !a.sensitive(s, key) {
		return raw
	}
	hidden := func() string {
		// ${context} stays as written here, like the value it is part of.
		if form, ok := a.addressOf(s, key, "${context}"); ok {
			return form.shown
		}
		return mask
	}
	if keychainDerived(s, key, a.reg) {
		return hidden()
	}
	own := raw
	for _, ref := range config.Refs(raw) {
		own = strings.Replace(own, ref, "", 1)
	}
	if own != "" || !config.Resolves(s, key, "", a.reg.Resolve, a.state.BaseLookup(a.lookup)) {
		return hidden()
	}
	return raw
}

// shownDir is a directory of PATH as coswitch may show it.
func shownDir(d terminal.Dir) string {
	if d.Secret {
		return mask
	}
	return d.Path
}

// shownPath masks the hidden directories in a value of PATH.
func shownPath(value *string, hidden []string) *string {
	if value == nil || len(hidden) == 0 {
		return value
	}
	parts := strings.Split(*value, ":")
	for i, d := range parts {
		parts[i] = shownDir(terminal.Dir{Path: d, Secret: slices.Contains(hidden, d)})
	}
	shown := strings.Join(parts, ":")
	return &shown
}

// secretArg says whether a typed argument is NAME=value with a sensitive value, in this terminal or in
// any context: an error does not say which one the argument was for. An address with a password in it is
// one, so that no command to be copied is made of what would be left of it.
func (a *app) secretArg(arg string) bool {
	name, value, ok := strings.Cut(arg, "=")
	if !ok || plugins.LooksSecret(name) || len(plugins.Passwords(strings.TrimSpace(name), value)) > 0 {
		return ok
	}
	key, err := a.reg.Resolve(strings.TrimSpace(name))
	if err != nil {
		key = name
	}
	typed := map[string]string{key: value}
	if len(config.Refs(value)) == 0 || a.sensitive(typed, key) {
		return a.sensitive(typed, key)
	}
	if a.load() != nil {
		return false
	}
	here := a.state.Frame
	here.Set = maps.Clone(here.Set)
	if here.Set == nil {
		here.Set = map[string]string{}
	}
	here.Set[key] = value
	return a.sensitive(a.rawSettings(here), key) || slices.ContainsFunc(a.cfg.Order, func(name string) bool {
		return a.sensitive(a.rawSettings(terminal.Frame{Context: name, Set: typed}), key)
	})
}

// redact takes the value of every secret argument out of a message: an error may repeat what was
// typed.
func (a *app) redact(message string, args []string) string {
	for _, arg := range args {
		name, value, _ := strings.Cut(arg, "=")
		// A value typed on its own, where a name belongs, can have an = in it.
		if !settingName.MatchString(name) && a.secretArg("value="+arg) {
			start, _, _ := strings.Cut(name, ".") // what reads as the plugin of a setting's name
			message = hideValues(message, []string{arg, name, start})
		}
		if value == "" || !a.secretArg(arg) {
			continue
		}
		start, _, _ := strings.Cut(value, ".")
		for _, typed := range []string{arg, name + "=" + start} {
			quoted := strconv.Quote(typed) // as %q writes it: the name is escaped too
			for _, form := range []string{typed, quoted[1 : len(quoted)-1]} {
				if name, value, _ := strings.Cut(form, "="); value != "" {
					message = strings.ReplaceAll(message, form, name+"="+mask)
				}
			}
		}
	}
	return message
}

var settingName = regexp.MustCompile(`^\s*[A-Za-z0-9_.-]*\s*$`)

// scrub takes sensitive values out of a plugin's error. A plugin quotes the setting it refuses, and
// a plugin of the person's may print anything it was given, its environment included, or the password
// of an address alone. A value of fewer than four characters stays: it protects nothing, and masking it
// would break the commands the error says to run. This is for free text only: what show masks, it masks
// at any length.
func (a *app) scrub(p *plan, err error) error {
	var values, bare []string // bare: the passwords of addresses, without the address
	passwords := func(name, v string) {
		for _, password := range plugins.Passwords(name, v) {
			bare = append(bare, password)
			if decoded, err := url.PathUnescape(password); err == nil && decoded != password {
				bare = append(bare, decoded)
			}
		}
	}
	for key, v := range p.settings {
		if p.sensitive(key) {
			values = append(values, v)
		}
		passwords(key, v)
	}
	for _, v := range p.effect.Vars {
		if v.Value != nil {
			passwords(v.Name, *v.Value)
		}
	}
	for _, v := range p.effect.Vars {
		if v.Value != nil && sensitiveVar(v.Name, v.Secret) {
			values = append(values, *v.Value)
		}
	}
	// A ${...} reads the terminal as it was before coswitch, which the environment may no longer show.
	for _, raw := range p.raw {
		for _, name := range config.Names(raw) {
			if plugins.LooksSecret(name) {
				v, _ := p.input.Base(name)
				values = append(values, v)
			}
		}
	}
	for _, entry := range os.Environ() {
		name, v, _ := strings.Cut(entry, "=")
		if sensitiveVar(name, a.state.HoldsSecret(name)) {
			values = append(values, v)
		}
		passwords(name, v)
	}
	message := hideValues(err.Error(), values)
	// A password alone may be an ordinary word, so it is looked for only in what another program said, and
	// there only as a word of its own. Whole values go first: one of them may be an address holding it.
	var foreign *plugins.ForeignError
	if errors.As(err, &foreign) {
		// Put together again from its parts: the program's words may stand in coswitch's own too.
		whole, inner := err.Error(), foreign.Error()
		if at := strings.LastIndex(whole, inner); at >= 0 {
			message = hideValues(whole[:at]+foreign.Before, values) + hideBare(hideValues(foreign.Said, values), bare) +
				hideValues(foreign.After+whole[at+len(inner):], values)
		}
	}
	if message == err.Error() {
		return err
	}
	return errors.New(message)
}

// hideValues masks each value of four characters or more wherever it is in a text.
func hideValues(text string, values []string) string {
	// Longest first, so a value inside another one leaves none of the longer one behind.
	slices.SortFunc(values, func(x, y string) int { return len(y) - len(x) })
	for _, v := range values {
		v = strings.TrimSpace(v)
		if utf8.RuneCountInString(v) < 4 {
			continue
		}
		quoted, word := strconv.Quote(v), terminal.Quote(v) // as %q writes it, and as a shell takes it
		text = strings.ReplaceAll(text, v, mask)
		text = strings.ReplaceAll(text, quoted[1:len(quoted)-1], mask)
		text = strings.ReplaceAll(text, word, mask)
	}
	return text
}

// hideBare masks each password of four characters or more where it stands as a word of its own.
func hideBare(text string, passwords []string) string {
	slices.SortFunc(passwords, func(x, y string) int { return len(y) - len(x) })
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for _, password := range passwords {
		if utf8.RuneCountInString(password) < 4 {
			continue
		}
		for at := 0; ; {
			i := strings.Index(text[at:], password)
			if i < 0 {
				break
			}
			from, to := at+i, at+i+len(password)
			before, _ := utf8.DecodeLastRuneInString(text[:from])
			after, _ := utf8.DecodeRuneInString(text[to:])
			if inWord(before) || inWord(after) {
				at = from + 1
				continue
			}
			text, at = text[:from]+mask+text[to:], from+len(mask)
		}
	}
	return text
}

// unstored is a password that is not stored yet, and the command that stores it, which doctor prints
// apart, as it prints its other commands.
type unstored struct {
	err     error
	command string
}

func (u unstored) Error() string { return u.err.Error() + "\nstore it with `" + u.command + "`" }
func (u unstored) Unwrap() error { return u.err }

// expandError keeps a secret out of the error of its ${...}: a password with ${ in it would
// otherwise have that part quoted back as the name of a setting or a variable.
func (a *app) expandError(f terminal.Frame, raw config.Settings, err error) error {
	var ref *config.ReferenceError
	if !errors.As(err, &ref) {
		return err
	}
	hide := a.sensitive(raw, ref.Key) || len(plugins.Passwords(ref.Key, raw[ref.Key])) > 0
	if !hide || !ref.Unknown && !a.mayBeText(raw, ref) {
		// For a lane taken from another context, the password belongs to that one.
		if name, context := ref.Unset(), a.blame(f, raw, "", ref); context != "" && plugins.LooksSecret(name) {
			return unstored{err, "coswitch secret set " + name + " -c " + shellWord(context)}
		}
		return err
	}
	said := "names no setting"
	if !ref.Unknown {
		said = "is not set (not repeated: it may be part of the secret)"
	}
	repair := "type it with $${ for a literal ${"
	if owner := a.owner(f, ref.Key); owner != "" {
		repair = "write a literal ${ as $${ with `coswitch edit " + shellWord(owner) + "`"
	}
	return fmt.Errorf("%s has a ${...} that %s\n%s", ref.Key, said, repair)
}

// mayBeText says whether a ${NAME} could be part of a secret typed into the config: the setting's own
// name is a secret's, it has text beside its references, and NAME is neither a dotted setting nor a
// keychain secret of this context.
func (a *app) mayBeText(raw config.Settings, ref *config.ReferenceError) bool {
	if !a.reg.LooksSecret(ref.Key) && !a.reg.Leaks(ref.Key, raw[ref.Key]) && len(plugins.Passwords(ref.Key, raw[ref.Key])) == 0 {
		return false
	}
	text := raw[ref.Key]
	for _, r := range config.Refs(text) {
		text = strings.Replace(text, r, "", 1)
	}
	return text != "" && !slices.ContainsFunc(config.Names(ref.Ref), func(name string) bool {
		_, declared := raw[config.SecretReference(raw, name)]
		return declared || strings.Contains(name, ".")
	})
}
