package plugins

import (
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// A message is the last place a password can be stopped: it is searched for the values coswitch has read,
// and then for any address in it.

var (
	textWord   = regexp.MustCompile("\x1b\\[[0-9;:]*m|[^\\s\"<>\x1b]+")
	proseWord  = regexp.MustCompile(`\S+`)
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.+)$`)
)

// seen are the values coswitch has read under a name that hide something, each with how it may be printed.
// A process runs one command, so they are kept for all of it.
var seen = struct {
	sync.Mutex
	shown   map[string]string
	replace *strings.Replacer // made of shown when first needed, nil after a new value
}{shown: map[string]string{}}

// Seen records a value that coswitch has read under name. HideInText then knows it wherever it turns up:
// that some values hold a password, only their name tells.
func Seen(name, value string) {
	shown := HidePasswords(name, value)
	if shown == value {
		return
	}
	seen.Lock()
	defer seen.Unlock()
	add := func(value, shown string) {
		if seen.shown[value] != shown {
			seen.shown[value], seen.replace = shown, nil
		}
	}
	add(value, shown)
	// --json writes a few characters of a value another way, & for one.
	add(inJSON(value), inJSON(shown))
}

func inJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return s
	}
	return string(b[1 : len(b)-1])
}

func hideSeen(text string) string {
	seen.Lock()
	defer seen.Unlock()
	if seen.replace == nil {
		var pairs []string
		// The longest first: one value may be written inside another.
		for _, value := range slices.SortedFunc(maps.Keys(seen.shown), func(a, b string) int { return cmp.Compare(len(b), len(a)) }) {
			pairs = append(pairs, value, seen.shown[value])
		}
		seen.replace = strings.NewReplacer(pairs...)
	}
	return seen.replace.Replace(text)
}

// HideInText is a message as it may be printed. It is the last look at whatever coswitch writes: the values
// that were seen under a name, and then any address, for a value that did not go through HidePasswords on
// its way. A message is not one value, so an address in it ends at a space or a double quote.
func HideInText(text string) string { return hideWords(text, textWord) }

// HideInProse is a person's own words as they may be printed, their reason for a switch: a quote in them
// is as likely part of a password as around an address.
func HideInProse(text string) string { return hideWords(text, proseWord) }

func hideWords(text string, words *regexp.Regexp) string {
	text = hideSeen(text)
	if !strings.Contains(text, "@") && !strings.Contains(text, "://") && !strings.Contains(text, "BUNDLE_") {
		return text
	}
	return words.ReplaceAllStringFunc(text, func(word string) string {
		if word[0] == '\x1b' { // a colour, which belongs to no address
			return word
		}
		name, value := "", word
		if m := assignment.FindStringSubmatch(word); m != nil {
			name, value = m[1], m[2]
		}
		return word[:len(word)-len(value)] + masked(value, secretParts(name, value, false, true))
	})
}
