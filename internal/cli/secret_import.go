package cli

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// envImport is one run of `secret import`: what each name of the file comes to in a context. It only adds.
// What the context already says stays, since a password that is overwritten is gone.
type envImport struct {
	a       *app
	context string
	file    map[string]string
	store   secret.Store    // opened on the first value that needs it
	used    map[string]bool // items that some context names
	values  []itemValue     // to store before the config names them

	added, hidden, moved, unchanged, different []string
	repairs                                    []string // how to take the file's value, for those in different
	draft                                      bool     // new context: allocate items without opening the keychain
	edit                                       bool     // one of them is a variable written in the config

	// Lines made with other values; see secret_import_refs.go.
	parent                        config.Settings      // what the context extends
	quoted                        map[string]bool      // lines in single quotes, which are text
	lines                         map[string]*madeLine // those import fills
	done, filled, needy, leftover []string             // needy are written and use what is not set yet
	absent                        map[string][]string  // passwords the keychain lacks, with the lines that use them
	failed                        error                // the keychain could not be read while filling
}

type itemValue struct{ name, item, value string }

func (a *app) importEnv(path, name string) error {
	if err := a.load(); err != nil {
		return err
	}
	switch {
	case name != "":
		if err := config.CheckName(name); err != nil {
			return err
		}
		if strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errors.New("a context name can't contain control characters")
		}
	case a.state.Context == "":
		return errors.New("this terminal has no context; name one with `coswitch secret import FILE -c NAME`")
	case a.cfg.Contexts[a.state.Context] == nil:
		// Only a name that was typed makes a context.
		return fmt.Errorf("this terminal's context %s is not in %s\nname one with `coswitch secret import FILE -c NAME`", a.state.Context, a.short(a.cfg.Path))
	default:
		name = a.state.Context
	}
	create := a.cfg.Contexts[name] == nil
	var saved config.Settings
	if !create {
		var err error
		if _, saved, err = a.cfg.Resolve(name); err != nil {
			return err
		}
	}
	values, quoted, err := readDotenvLines(path)
	var long *severalLines
	if errors.As(err, &long) {
		// secret set asks for a context that is there, so the other lines go first.
		return fmt.Errorf("%w\nimport does not read such a value, so nothing was imported\nimport a copy without it, then put its value, without quotes, in value.txt\nand run:\n  coswitch secret set %s -c %s < value.txt\nthen delete value.txt and the copy: they hold values in plain text",
			err, long.name, shellWord(name))
	}
	if err != nil {
		return err
	}
	if len(values) == 0 {
		return fmt.Errorf("%s has no NAME=value lines", a.short(path))
	}
	if near := nearNames(name, a.cfg.Order); create && len(near) > 0 {
		if err := a.askToCreate(path, name, near); err != nil {
			return err
		}
	}

	im := &envImport{a: a, context: name, file: values, quoted: quoted, used: secretItems(a.cfg.Contexts)}
	if ctx := a.cfg.Contexts[name]; ctx != nil && ctx.Extends != "" {
		if _, im.parent, err = a.cfg.Resolve(ctx.Extends); err != nil {
			return err
		}
	}
	im.lines = im.fillsItself(saved)
	written, err := a.cfg.Bytes()
	if err != nil {
		return err
	}
	// What the context keeps in the keychain first: another line may be made with it.
	rank := func(name string) int {
		if _, ok := saved["secrets."+name]; ok {
			return 0
		}
		return 1
	}
	if im.failed != nil {
		return im.failed
	}
	if im.absent, err = im.findAbsent(saved); err != nil {
		return err
	}
	names := sortedKeys(values)
	slices.SortStableFunc(names, func(x, y string) int { return rank(x) - rank(y) })
	for _, key := range names {
		if err := im.take(key, values[key], saved); err != nil {
			return err
		}
	}
	data, err := a.cfg.Bytes()
	if err != nil {
		return err
	}
	if err := im.write(written, data); err != nil {
		return err
	}
	stored := slices.DeleteFunc(slices.Concat(im.added, im.hidden), func(n string) bool {
		return quoted[n] || slices.Contains(im.done, n)
	})
	asWritten := append(unfilled(values, stored), im.leftover...)
	slices.Sort(asWritten)
	lines, forms := im.fillable(values, asWritten, saved)
	im.report(path, create, asWritten, lines, forms)
	return nil
}

var (
	reference      = regexp.MustCompile(`\$(?:\{([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*))`) // ${NAME, or $NAME
	wholeReference = regexp.MustCompile(`\$(?:\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))`)
)

// asText is a value of a .env file as the config writes it: there ${ begins coswitch's own, and $${ is
// the two characters.
func asText(value string) string { return strings.ReplaceAll(value, "${", "$${") }

// fillable are the lines, of those kept as written, that coswitch could fill itself from the context's
// variables and the home folder, and what to write for each name they use. A line is one only when it is plainly no secret,
// both as written and filled: to write it in the file must not put a password there.
func (im *envImport) fillable(values map[string]string, asWritten []string, saved config.Settings) (lines, forms []string) {
	variable := func(name string) bool {
		if slices.Contains(im.added, name) {
			return true
		}
		_, plain := saved["env."+name]
		_, hidden := saved["secrets."+name]
		return plain && !hidden && !slices.Contains(im.hidden, name) && !slices.Contains(im.moved, name)
	}
	for _, line := range asWritten {
		var uses []string
		other := false
		filled := wholeReference.ReplaceAllStringFunc(values[line], func(ref string) string {
			m := wholeReference.FindStringSubmatch(ref)
			name := m[1] + m[2]
			if _, inFile := values[name]; inFile && name != line && variable(name) {
				uses = append(uses, "${env."+name+"}")
				return values[name]
			}
			if name == "HOME" {
				uses = append(uses, "${HOME}")
				return "~"
			}
			other = true
			return ref
		})
		if other || len(uses) == 0 || !im.onlyUses(line, values[line]) || ui.HoldsSecret(line, filled) {
			continue
		}
		lines = append(lines, line)
		forms = append(forms, uses...)
	}
	slices.Sort(forms)
	return lines, slices.Compact(forms)
}

// onlyUses says whether a value of the file holds no secret of its own: with what it uses of the file's
// names and the home folder taken out, it is none. Any other $ may be part of a password.
func (im *envImport) onlyUses(name, value string) bool {
	rest := wholeReference.ReplaceAllStringFunc(value, func(ref string) string {
		m := wholeReference.FindStringSubmatch(ref)
		if _, inFile := im.file[m[1]+m[2]]; inFile || m[1]+m[2] == "HOME" {
			return ""
		}
		return ref
	})
	return !strings.Contains(rest, "$") && !ui.HoldsSecret(name, rest)
}

// unfilled are the names, of those taken from the file, whose value uses another variable: it is kept as
// written. A $word is one only when the file or every terminal has it, since a password may hold a $.
func unfilled(values map[string]string, stored []string) []string {
	slices.Sort(stored)
	return slices.DeleteFunc(stored, func(name string) bool {
		return !slices.ContainsFunc(reference.FindAllStringSubmatch(values[name], -1), func(m []string) bool {
			_, inFile := values[m[2]]
			return m[1] != "" || inFile || m[2] == "HOME"
		})
	})
}

// take decides what one name of the file comes to, given what the context resolves to now.
func (im *envImport) take(name, value string, saved config.Settings) error {
	var own config.Settings
	if ctx := im.a.cfg.Contexts[im.context]; ctx != nil {
		own = ctx.Settings
	}
	parent, made := im.parent, im.lines[name]
	envKey, secretKey := "env."+name, "secrets."+name
	// The form's rule: a name that is already kept in the keychain stays there, however its value reads.
	// A value written over a parent's secret is one all the same.
	kept := im.kept(saved, name)
	hidden := kept || ui.HoldsSecret(name, value)

	if _, ok := own[secretKey]; ok {
		if value == "" {
			im.unchanged = append(im.unchanged, name)
			return nil
		}
		item, err := im.item(saved, secretKey)
		if err != nil {
			return err
		}
		old, found, err := im.get(name, item)
		switch {
		case err != nil:
			return err
		case !found: // the config came from another machine, say: the keychain gets what it lacks
			if full, ok := im.completed(saved, name); made != nil && ok {
				value = full
				im.done = append(im.done, name)
				im.filled = append(im.filled, name)
			}
			im.values = append(im.values, itemValue{name, item, value})
			im.hidden = append(im.hidden, name)
		case im.holds(saved, name, old):
			im.unchanged = append(im.unchanged, name)
		default:
			im.differs(name, true)
		}
		return nil
	}

	if plain, ok := own[envKey]; ok {
		same := im.same(saved, envKey, value, plain)
		switch {
		// Typed into the config by hand: the keychain is where it belongs. A ${...} there is no
		// password, and a copy of what it stands for would not follow it.
		case value == plain && hidden && len(config.Refs(plain)) == 0:
			if err := im.hide(name, value, parent); err != nil {
				return err
			}
			im.moved = append(im.moved, name)
		case same || value == "":
			im.unchanged = append(im.unchanged, name)
			if made != nil && plain == made.form && len(made.needs) > 0 {
				im.needy = append(im.needy, name)
			}
			if made != nil && plain == asText(value) {
				im.leftover = append(im.leftover, name)
			}
		default:
			// Changed in the config only when what the file now holds may be written there.
			im.differs(name, kept || hidden && !im.onlyUses(name, value))
		}
		return nil
	}

	// The context says nothing of this name itself; what it extends may.
	if _, ok := saved[secretKey]; ok {
		if value == "" {
			im.unchanged = append(im.unchanged, name)
			return nil
		}
		item, err := im.item(saved, secretKey)
		if err != nil {
			return err
		}
		old, found, err := im.get(name, item)
		if err != nil {
			return err
		}
		if found && im.holds(saved, name, old) {
			im.unchanged = append(im.unchanged, name)
			return nil
		}
	} else if plain, ok := saved[envKey]; ok {
		if value == "" || im.same(saved, envKey, value, plain) {
			im.unchanged = append(im.unchanged, name)
			return nil
		}
	}
	if made != nil {
		if done, err := im.takeMade(saved, name, made); done || err != nil {
			im.done = append(im.done, name)
			return err
		}
	}
	if hidden {
		if err := im.hide(name, value, parent); err != nil {
			return err
		}
		im.hidden = append(im.hidden, name)
		return nil
	}
	im.a.cfg.Set(im.context, envKey, asText(value))
	im.added = append(im.added, name)
	return nil
}

// holds says whether a keychain item already has what a line of the file says, as written or filled in.
// Text left unfilled by an earlier import is noted, to be told of.
func (im *envImport) holds(saved config.Settings, name, held string) bool {
	if held == im.file[name] {
		if im.lines[name] != nil {
			im.leftover = append(im.leftover, name)
		}
		return true
	}
	full, ok := im.completed(saved, name)
	return ok && held == full || held == im.whole(saved, im.file[name])
}

// same says whether a variable the config writes is what the file's line says: as written, in the form
// coswitch fills itself, or filled in whole.
func (im *envImport) same(saved config.Settings, key, value, written string) bool {
	if value == written || asText(value) == written {
		return true
	}
	if m := im.lines[strings.TrimPrefix(key, "env.")]; m != nil && m.form == written {
		return true
	}
	// ${env.X} is the file's ${X} or $X, and ${HOME}, or a ~ that begins it, its $HOME.
	own := wholeReference.ReplaceAllStringFunc(value, func(ref string) string {
		m := wholeReference.FindStringSubmatch(ref)
		switch name := m[1] + m[2]; {
		case name == "HOME":
			return "${HOME}"
		case im.file[name] != "":
			return "${env." + name + "}"
		}
		return ref
	})
	if own != value && fromHome(own) == fromHome(written) {
		return true
	}
	filled := im.expanded(saved, key, written)
	return value == filled || im.whole(saved, value) == filled
}

// fromHome writes a ~ that begins a variable as coswitch's ${HOME}.
func fromHome(value string) string {
	if rest, ok := strings.CutPrefix(value, "~/"); ok {
		return "${HOME}/" + rest
	}
	return value
}

// whole is the file's value with what it uses filled in from the context and the home folder: what someone
// gives a line when told to give it its whole value.
func (im *envImport) whole(saved config.Settings, value string) string {
	filled := wholeReference.ReplaceAllStringFunc(value, func(ref string) string {
		m := wholeReference.FindStringSubmatch(ref)
		name := m[1] + m[2]
		if name == "HOME" {
			return im.a.home
		}
		if written, ok := saved["env."+name]; ok && im.file[name] != "" {
			return im.expanded(saved, "env."+name, written)
		}
		return ref
	})
	if strings.HasPrefix(filled, "~/") {
		return im.a.home + filled[1:]
	}
	return filled
}

// hide has the context name a keychain item for a value, and no longer write it itself.
func (im *envImport) hide(name, value string, parent config.Settings) error {
	item, err := im.hiddenItem(name, value)
	if err != nil {
		return err
	}
	cfg := im.a.cfg
	cfg.Set(im.context, "secrets."+name, item)
	if ctx := cfg.Contexts[im.context]; ctx != nil {
		if _, ok := ctx.Settings["env."+name]; ok {
			cfg.Unset(im.context, "env."+name)
		}
	}
	if _, ok := parent["env."+name]; ok {
		cfg.Clear(im.context, "env."+name)
	}
	return nil
}

func (im *envImport) hiddenItem(name, value string) (string, error) {
	if im.draft {
		return im.stageNewSecret(name, value), nil
	}
	store, err := im.open()
	if err != nil {
		return "", err
	}
	item, present, err := importItem(store, im.context+"/"+name, value, im.used)
	if err != nil {
		return "", err
	}
	im.used[item] = true
	if !present {
		im.values = append(im.values, itemValue{name, item, value})
	}
	return item, nil
}

func (im *envImport) differs(name string, hidden bool) {
	im.different = append(im.different, name)
	if ctx := im.a.cfg.Contexts[im.context]; hidden || ctx.Settings["secrets."+name] != "" {
		im.repairs = append(im.repairs, fmt.Sprintf("coswitch secret set %s -c %s", name, shellWord(im.context)))
		return
	}
	im.edit = true
}

// expanded is a saved value with ${...} filled in, or as written where that cannot be done.
func (im *envImport) expanded(saved config.Settings, key, written string) string {
	if value, err := im.fill(saved, key); err == nil {
		return value
	}
	return written
}

// item is the keychain item that a secrets setting names. One that cannot be filled in is an error:
// a value stored under the text as written would be read by nothing.
func (im *envImport) item(saved config.Settings, key string) (string, error) {
	item, err := im.fill(saved, key)
	if err != nil {
		return "", inContext(im.context, im.a.expandError(terminal.Frame{Context: im.context}, saved, err))
	}
	return item, nil
}

// fill fills in the ${...} of one saved setting, and of what it refers to, as a switch would. What
// another setting cannot fill in is not this one's matter.
func (im *envImport) fill(saved config.Settings, key string) (string, error) {
	read := func(secretKey, item string) (string, error) {
		for _, v := range im.values { // on its way into the keychain from this file
			if v.item == item {
				return v.value, nil
			}
		}
		value, found, err := im.get(strings.TrimPrefix(secretKey, "secrets."), item)
		if err == nil && !found {
			err = secret.ErrNotFound
		}
		return value, err
	}
	s, err := im.a.expandSettings(saved, im.context, im.a.state.BaseLookup(im.a.lookup), read, key)
	return s[key], err
}

func (im *envImport) open() (secret.Store, error) {
	if im.store != nil {
		return im.store, nil
	}
	open := im.a.openSecrets
	if open == nil {
		open = secret.Open
	}
	store, err := open()
	if err != nil {
		return nil, im.a.secretError(err)
	}
	im.store = store
	return store, nil
}

func (im *envImport) get(name, item string) (value string, found bool, err error) {
	store, err := im.open()
	if err != nil {
		return "", false, err
	}
	value, err = store.Get(item)
	switch {
	case errors.Is(err, secret.ErrNotFound):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("could not read %s from the %s; check that it is available and unlocked, then retry", name, store.Where())
	}
	return value, true, nil
}

// write stores the secrets and then the config, which must never name an item that is not there.
func (im *envImport) write(before, data []byte) error {
	a := im.a
	var stored []string
	already := func() {
		if len(stored) != 0 {
			fmt.Fprintln(a.stderr, a.fit(fmt.Sprintf("Stored in the %s before this: %s", im.store.Where(), strings.Join(stored, ", "))))
		}
	}
	for _, v := range im.values {
		if err := im.store.Set(v.item, v.value); err != nil {
			already()
			// What the store says can hold the value it was given.
			return fmt.Errorf("could not store %s in the %s; check that it is available and unlocked, then retry\n%s was not saved", v.name, im.store.Where(), a.short(a.cfg.Path))
		}
		stored = append(stored, v.name)
	}
	if string(before) == string(data) {
		return nil
	}
	if err := safefile.Write(a.cfg.Path, data, 0o600); err != nil {
		already()
		return fmt.Errorf("could not save %s: %w", a.short(a.cfg.Path), err)
	}
	return nil
}

// report says which name went where. It prints names only: no value of the file is known to be harmless.
func (im *envImport) report(path string, create bool, asWritten, fillable, forms []string) {
	a := im.a
	config, file := a.short(a.cfg.Path), a.short(path)
	say := func(s string) { fmt.Fprintln(a.stderr, a.fit(s)) }
	list := func(title string, names []string) {
		if len(names) == 0 {
			return
		}
		slices.Sort(names)
		say(title + ":")
		joined := strings.Join(names, ", ")
		if a.width > 2 {
			joined = ansi.Wrap(joined, a.width-2, "")
		}
		fmt.Fprintln(a.stderr, "  "+strings.ReplaceAll(joined, "\n", "\n  "))
	}
	changed := len(im.added)+len(im.hidden)+len(im.moved) > 0
	switch {
	case create:
		say(fmt.Sprintf("Created context %s in %s.", im.context, config))
	case !changed:
		say(fmt.Sprintf("Nothing to add to context %s from %s.", im.context, file))
	default:
		say(fmt.Sprintf("Added to context %s from %s.", im.context, file))
	}
	list("Written in "+config, im.added)
	if im.store != nil {
		list("Hidden in the "+im.store.Where(), im.hidden)
		list(fmt.Sprintf("Moved out of %s into the %s", config, im.store.Where()), im.moved)
		list("Stored with ${...} filled in, so a later change to what they use does not reach them", im.filled)
	}
	list("Unchanged", im.unchanged)
	if len(im.different) > 0 {
		list(fmt.Sprintf("Unchanged, though %s differs", file), im.different)
		say("To change what " + im.context + " has:")
		repairs := im.repairs
		if im.edit {
			repairs = append(repairs, "coswitch edit "+shellWord(im.context))
		}
		// Not wrapped: a command is there to be copied.
		for _, repair := range repairs {
			fmt.Fprintln(a.stderr, "  "+repair)
		}
	}
	broken := false // something is left to do before a switch gives what the file says
	if len(asWritten) > 0 {
		list("Kept as written, with the $... not filled in", asWritten)
		give := "To give one its whole value:"
		if len(fillable) > 0 {
			say(fmt.Sprintf("coswitch fills %s itself: write %s that way in `coswitch edit %s`, outside secrets.",
				strings.Join(forms, ", "), strings.Join(fillable, ", "), shellWord(im.context)))
			give = "Or give one its whole value:"
		}
		// The keychain's command is for what is kept there; what is written in the file is changed there.
		var hidden []string
		each := true // every one is a line of ${...}, so each has its command
		for _, name := range asWritten {
			if slices.Contains(im.hidden, name) || slices.Contains(im.leftover, name) {
				hidden = append(hidden, name)
				each = each && im.refersOnly(name)
			}
		}
		commands := []string{"coswitch edit " + shellWord(im.context)}
		switch {
		case len(hidden) > 1 && !each:
			commands = []string{"coswitch secret set NAME -c " + shellWord(im.context)}
		case len(hidden) > 0:
			commands = nil
			for _, name := range hidden {
				commands = append(commands, "coswitch secret set "+name+" -c "+shellWord(im.context))
			}
		}
		if len(hidden) > 0 || len(fillable) == 0 {
			say(give)
			for _, command := range commands {
				fmt.Fprintln(a.stderr, "  "+command)
			}
		}
		broken = len(hidden) > 0
	}
	if len(im.needy) > 0 {
		broken = true
		a.sayNeeded(im, file)
	}
	if len(im.absent) > 0 {
		broken = true
		a.sayAbsent(im)
	}
	then := func(s string) string {
		if broken {
			return "Then " + strings.ToLower(s[:1]) + s[1:]
		}
		return s
	}
	switch {
	case create:
		say(then("Switch to it with `coswitch use " + shellWord(im.context) + "`."))
	case changed && im.context == a.state.Context:
		say(then("This terminal gets them on the next `coswitch use " + shellWord(im.context) + "`."))
	}
	say(im.holdsStill(file) + "; delete it once nothing else reads it.")
}

// holdsStill says what the file that was imported still holds: a line that only refers to a password does
// not have it.
func (im *envImport) holdsStill(file string) string {
	refers, written := false, false
	for name, value := range im.file {
		only := im.refersOnly(name) && ui.NoSecretBeside(value)
		refers = refers || !im.quoted[name] && braceRef.MatchString(value)
		written = written || value != "" && !only
	}
	switch {
	case !written:
		return file + " holds no password"
	case refers:
		return "What is written out in " + file + " is still plain text"
	}
	return file + " still holds every value in plain text"
}

// sayNeeded names what a written line uses and nothing sets, and the command that sets each.
func (a *app) sayNeeded(im *envImport, file string) {
	var needs []string
	lines := slices.Sorted(slices.Values(im.needy))
	for _, name := range lines {
		needs = append(needs, im.lines[name].needs...)
	}
	slices.Sort(needs)
	needs = slices.Compact(needs)
	verb := " uses "
	if len(lines) > 1 {
		verb = " use "
	}
	fmt.Fprintln(a.stderr, a.fit(fmt.Sprintf("%s%s${%s}, which neither %s nor %s sets. Set it first:",
		strings.Join(lines, ", "), verb, strings.Join(needs, "}, ${"), file, im.context)))
	// Not wrapped: a command is there to be copied.
	for _, need := range needs {
		fmt.Fprintf(a.stderr, "  coswitch secret set %s -c %s\n", need, shellWord(im.context))
	}
}

// sayAbsent names each password the keychain lacks, and the command that stores it where it is kept.
func (a *app) sayAbsent(im *envImport) {
	for _, name := range sortedKeys(im.absent) {
		lines := im.absent[name]
		verb := " uses "
		if len(lines) > 1 {
			verb = " use "
		}
		owner := cmp.Or(a.secretOwner(terminal.Frame{Context: im.context}, "secrets."+name), im.context)
		fmt.Fprintln(a.stderr, a.fit(fmt.Sprintf("%s%s${%s}, which %s keeps in the keychain, but it is not there. Set it first:",
			strings.Join(lines, ", "), verb, name, owner)))
		// Not wrapped: a command is there to be copied.
		fmt.Fprintf(a.stderr, "  coswitch secret set %s -c %s\n", name, shellWord(owner))
	}
}

// nearNames are the contexts a new name may be a slip for: it begins one, so `use` would have taken it
// for that one, or it is one key away, two in a long name. Short names a key or two apart are often
// meant, like web-eu and web-us.
func nearNames(name string, names []string) []string {
	typed := strings.ToLower(name)
	slips := 1
	if len([]rune(typed)) >= 12 {
		slips = 2
	}
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool {
		have := strings.ToLower(n)
		return !strings.HasPrefix(have, typed) && plugins.EditDistance(typed, have) > slips && !swapped(typed, have)
	})
}

// swapped says whether two names differ only by two neighbours typed the wrong way round.
func swapped(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) != len(y) {
		return false
	}
	i := 0
	for i < len(x) && x[i] == y[i] {
		i++
	}
	return i+1 < len(x) && x[i] == y[i+1] && x[i+1] == y[i] && slices.Equal(x[i+2:], y[i+2:])
}

func (a *app) askToCreate(path, name string, near []string) error {
	what := "There is already a context named " + strconv.Quote(near[0]) + "."
	if len(near) > 1 {
		what = "There are already contexts named " + strings.Join(near, ", ") + "."
	}
	fmt.Fprintln(a.stderr, a.fit(what))
	if ask(fmt.Sprintf("Create %q anyway? [y/N] ", name), false) {
		return nil
	}
	fmt.Fprintln(a.stderr, "Cancelled; nothing was made or changed.")
	into, target := "one of them, give its full name", "NAME"
	if len(near) == 1 {
		into, target = near[0], shellWord(near[0])
	}
	fmt.Fprintln(a.stderr, a.fit(fmt.Sprintf("To import into %s:", into)))
	fmt.Fprintf(a.stderr, "  coswitch secret import %s -c %s\n", a.shellPath(path), target)
	return exitError(2)
}

// An item can already belong to another context. A matching unreferenced item can be reused
// after a previous import stored it but could not save the config.
func importItem(store secret.Store, preferred, value string, used map[string]bool) (string, bool, error) {
	for n, item := 2, preferred; ; n, item = n+1, preferred+"/"+strconv.Itoa(n) {
		if used[item] {
			continue
		}
		old, err := store.Get(item)
		switch {
		case errors.Is(err, secret.ErrNotFound):
			return item, false, nil
		case err != nil:
			return "", false, fmt.Errorf("could not check %s in the %s; check that it is available and unlocked, then retry", item, store.Where())
		case old == value:
			return item, true, nil
		}
	}
}

// dotenvValue is what follows the = of a line: without its quotes, and without a comment, which is a #
// after a space outside them.
func dotenvValue(written string) string {
	v := strings.TrimSpace(written)
	if v != "" && (v[0] == '"' || v[0] == '\'') {
		// The quote that closes is the first with nothing but a comment after it.
		for i := 1; i < len(v); i++ {
			after := v[i+1:]
			rest := strings.TrimLeft(after, " \t")
			if v[i] == v[0] && (rest == "" || rest != after && rest[0] == '#') {
				return v[1:i]
			}
		}
		return v
	}
	for i := 1; i < len(written); i++ {
		if written[i] == '#' && (written[i-1] == ' ' || written[i-1] == '\t') {
			return strings.TrimSpace(written[:i])
		}
	}
	return v
}

// readDotenv reads NAME=value lines, with optional export, quotes and comments.
func readDotenv(path string) (map[string]string, error) {
	values, _, err := readDotenvLines(path)
	return values, err
}

// readDotenvLines also says which values are in single quotes, where a $ is only itself.
func readDotenvLines(path string) (values map[string]string, quoted map[string]bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, strings.TrimSpace(sc.Text()))
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	out, quoted := map[string]string{}, map[string]bool{}
	for i, line := range lines {
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := assignment(line)
		if !ok {
			return nil, nil, fmt.Errorf("%s:%d: not NAME=value", path, i+1)
		}
		if goesOn(v, lines[i+1:]) {
			return nil, nil, &severalLines{path, i + 1, k}
		}
		out[k] = dotenvValue(v)
		w := strings.TrimSpace(v)
		quoted[k] = strings.HasPrefix(w, "'") && out[k] != w
	}
	return out, quoted, nil
}

// assignment is the name and the written value of a NAME=value line.
func assignment(line string) (name, value string, ok bool) {
	name, value, ok = strings.Cut(strings.TrimPrefix(line, "export "), "=")
	name = strings.TrimSpace(name)
	return name, value, ok && plugins.IsVariable(name)
}

// goesOn says whether a value is closed on a later line: a quote opened and not closed, or a PEM block
// begun. With nothing to close it, it is a value that happens to start that way.
func goesOn(written string, after []string) bool {
	v := strings.TrimSpace(written)
	switch {
	case strings.HasPrefix(v, "-----BEGIN") && !strings.Contains(v, "-----END"):
		return slices.ContainsFunc(after, func(line string) bool { return strings.HasPrefix(line, "-----END") })
	case v == "" || v[0] != '"' && v[0] != '\'' || dotenvValue(written) != v:
		return false
	}
	for _, line := range after {
		end := dotenvValue(line)
		if !strings.HasSuffix(end, v[:1]) {
			continue
		}
		quotes := strings.Count(end, v[:1])
		switch _, _, named := assignment(line); {
		case strings.HasPrefix(line, "#"):
			if quotes == 1 {
				return true
			}
		// A line with its quotes in pairs, like B="y", is one of its own. With one left over it closes the
		// quote above, though it reads like NAME=value.
		case !named || quotes%2 == 1:
			return true
		}
	}
	return false
}

type severalLines struct {
	path string
	line int
	name string
}

func (e *severalLines) Error() string {
	return fmt.Sprintf("%s:%d: %s goes over several lines", e.path, e.line, e.name)
}
