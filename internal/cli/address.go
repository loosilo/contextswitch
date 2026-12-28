package cli

import (
	"maps"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// A value with a secret in it is all dots, except an address: with only its secrets as dots it says
// which database, or which server, a terminal is on. The address is made from the setting as written,
// with a mark where each secret goes, so no secret is read to make it and none can be in it.

const secretMark = "\x00"

var addressStart = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

type address struct {
	shown string         // as it may be printed
	fits  *regexp.Regexp // the values the setting can be filled in to
	usual bool           // every secret of the setting stands where any address keeps one
}

// addressOf is setting key of s as an address with its secrets hidden. It says no for a setting whose
// own name is a secret's, for a value that is not plainly one address, and for one with a secret that
// is only a part of a word, since the text beside it may be the rest of the secret.
func (a *app) addressOf(s config.Settings, key, context string) (address, bool) {
	secretName := func(name string) bool {
		return a.reg.LooksSecret(name) || a.reg.TookSecretsPlace(name, s[name]) || a.reg.Leaks(name, s[name])
	}
	if secretName(key) {
		return address{}, false
	}
	marked := maps.Clone(s)
	for name := range s {
		if strings.HasPrefix(name, "secrets.") || secretName(name) {
			marked[name] = secretMark
		}
	}
	base := a.state.BaseLookup(a.lookup)
	variable := func(name string) (string, bool) {
		if v, set := base(name); set && !plugins.LooksSecret(name) {
			return v, true
		}
		return secretMark, true
	}
	keychain := func(_, _ string) (string, error) { return secretMark, nil }
	filled, err := config.ExpandSecrets(marked, context, a.reg.Resolve, variable, keychain, key)
	if err != nil {
		return address{}, false
	}
	value := filled[key]
	if !readsOneWay(value) || strings.Contains(value, "|") {
		return address{}, false
	}
	shown := plugins.HidePasswords(key, value)
	if plugins.ValueLooksSecret(shown) { // typed into the setting, where nothing hides it
		return address{}, false
	}
	usual := !strings.Contains(shown, secretMark)
	// What HidePasswords left of the marks has to be a whole part of the address.
	edge := func(r rune, size int) bool { return size == 0 || strings.ContainsRune("/:@?=&#;", r) }
	for i := range len(shown) {
		if shown[i] == secretMark[0] && (!edge(utf8.DecodeLastRuneInString(shown[:i])) || !edge(utf8.DecodeRuneInString(shown[i+1:]))) {
			return address{}, false
		}
	}
	parts := strings.Split(value, secretMark)
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return address{
		shown: strings.ReplaceAll(shown, secretMark, mask),
		fits:  regexp.MustCompile(`(?s)^` + strings.Join(parts, `.*`) + `$`),
		usual: usual,
	}, true
}

// valueAddress is addressOf for a variable's value, where only the value is at hand: one the terminal
// has, or is about to be given. A value coswitch gave is matched only against what gave it.
func (a *app) valueAddress(name, value string) (string, bool) {
	if a.cfg == nil || plugins.LooksSecret(name) {
		return "", false
	}
	had := a.before
	if had == nil {
		had = a.state
	}
	of := func(f terminal.Frame) (address, bool) {
		return a.addressOf(a.rawSettings(f), "env."+name, f.Context)
	}
	to := a.state.Frame
	if a.next != nil {
		to = *a.next
	}
	old, wasOld := of(had.Frame)
	now, isNow := of(to)
	current, set := a.lookup(name)
	switch {
	case set && current == value && had.Gave(name, &value):
		return old.shown, wasOld && old.fits.MatchString(value)
	case set && current == value && !readsOneWay(value): // typed by hand: it may go somewhere else
		return "", false
	case isNow && now.fits.MatchString(value):
		return now.shown, true
	}
	// Theirs, from before the first switch: nothing says which part of it is secret. It is shown as any
	// address typed into a terminal is, but only where the setting keeps its own secrets where any address
	// does, nothing in it can be read two ways and nothing left to read looks like a key.
	theirs, ok := had.BaseLookup(a.lookup)(name)
	usual := (wasOld || isNow) && (!wasOld || old.usual) && (!isNow || now.usual)
	if !ok || theirs != value || !usual || !readsOneWay(value) {
		return "", false
	}
	shown := plugins.HidePasswords(name, value)
	if plugins.ValueLooksSecret(shown) {
		return "", false
	}
	return shown, true
}

// readsOneWay says whether value is an address whose password, if it has one, cannot be taken for
// anything else: a password typed as it is may hold the signs that end it.
func readsOneWay(value string) bool {
	start := addressStart.FindString(value)
	if start == "" || strings.ContainsFunc(value, unicode.IsSpace) {
		return false
	}
	signIn, _, found := strings.Cut(value[len(start):], "@")
	return !found || strings.Count(value, "@") == 1 && !strings.ContainsAny(signIn, "/?#")
}
