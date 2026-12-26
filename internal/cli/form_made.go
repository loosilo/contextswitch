package cli

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/ui"
)

// A line typed into the form that is made with others, like postgres://app:${DB_PASSWORD}@host/app, ends
// as it does in the contexts file and in import: kept as the line where it holds no secret of its own, and
// else stored with its values filled in. The keychain fills nothing in itself.

// formLines is what the form's lines are made from.
type formLines struct {
	a       *app
	context string
	typed   map[string]string // the secrets typed now, which the keychain does not have yet
	store   secret.Store
}

// own names a variable of the context the way the file has to: a bare ${NAME} reads the terminal's.
func (f *formLines) own(settings config.Settings, value string) string {
	return ui.MadeRef.ReplaceAllStringFunc(value, func(ref string) string {
		name := ui.MadeRef.FindStringSubmatch(ref)[1]
		if _, plain := settings["env."+name]; plain && settings["secrets."+name] == "" {
			return "${env." + name + "}"
		}
		return ref
	})
}

// expand is what a program would get for one value in the context that settings describe.
func (f *formLines) expand(settings config.Settings, name, value string) (string, error) {
	const line = "env.COSWITCH_LINE"
	with := maps.Clone(settings)
	delete(with, "env."+name)
	delete(with, "secrets."+name)
	with[line] = value
	out, err := config.ExpandSecrets(with, f.context, f.a.reg.Resolve, f.a.state.BaseLookup(f.a.lookup), func(key, item string) (string, error) {
		used := strings.TrimPrefix(key, "secrets.")
		if v, ok := f.typed[used]; ok {
			if ui.Refers(used, v) {
				return "", secret.ErrNotFound // made itself, and not filled
			}
			return v, nil
		}
		if f.store == nil {
			store, err := secret.Open()
			if err != nil {
				return "", err
			}
			f.store = store
		}
		return f.store.Get(item)
	}, line)
	return out[line], err
}

// lacking are the names a line uses that lead nowhere: missing ones are set nowhere, and absent ones are
// kept in the keychain by the context but are not there.
func (f *formLines) lacking(settings config.Settings, name, value string) (missing, absent []string) {
	for _, ref := range ui.MadeRef.FindAllStringSubmatch(value, -1) {
		used := strings.TrimPrefix(strings.TrimPrefix(ref[1], "env."), "secrets.")
		full, err := f.expand(settings, name, ref[0])
		var broken *config.ReferenceError
		switch {
		case errors.Is(err, secret.ErrNotFound):
			absent = append(absent, used)
		// An empty password, as a template has it, is one still to be set.
		case errors.As(err, &broken), err == nil && full == "" && plugins.LooksSecret(used):
			missing = append(missing, used)
		}
	}
	return missing, absent
}

// sayFormNeeds says the one thing to do for what was saved and would not yet reach a program whole, and
// reports whether there is any such thing.
func (f *formLines) sayFormNeeds(saved config.Settings, lines map[string]string, unfilled []string) bool {
	a := f.a
	var using, needs []string
	gone := map[string][]string{}
	for _, name := range sortedKeys(lines) {
		missing, absent := f.lacking(saved, name, lines[name])
		if len(missing) > 0 {
			using = append(using, name)
			needs = append(needs, missing...)
		}
		for _, used := range absent {
			gone[used] = append(gone[used], name)
		}
	}
	if len(using)+len(gone)+len(unfilled) == 0 {
		return false
	}
	slices.Sort(needs)
	needs = slices.Compact(needs)
	if len(using) > 0 {
		verb := " uses "
		if len(using) > 1 {
			verb = " use "
		}
		fmt.Fprintln(a.stderr, a.fit(fmt.Sprintf("%s%s${%s}, which %s does not set. Set it first:",
			strings.Join(using, ", "), verb, strings.Join(needs, "}, ${"), f.context)))
		// Not wrapped: a command is there to be copied.
		for _, need := range needs {
			fmt.Fprintf(a.stderr, "  coswitch secret set %s -c %s\n", need, shellWord(f.context))
		}
	}
	a.sayAbsent(&envImport{context: f.context, absent: gone})
	for _, name := range unfilled {
		fmt.Fprintln(a.stderr, a.fit(name+" is kept as written, with its ${...} not filled in. To give it its whole value:"))
		fmt.Fprintf(a.stderr, "  coswitch secret set %s -c %s\n", name, shellWord(f.context))
	}
	fmt.Fprintln(a.stderr, a.fit("Then switch to it with `coswitch use "+shellWord(f.context)+"`."))
	return true
}
