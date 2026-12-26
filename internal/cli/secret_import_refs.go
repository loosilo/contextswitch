package cli

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/ui"
)

// A line like DATABASE_URL=postgres://app:${DB_PASSWORD}@host/app is made with other values. Kept as text
// in the keychain, the program would get the ${...}: the keychain is not filled in. So it is written in
// coswitch's own form where the line itself holds no secret, and else stored with its values filled in.

// braceRef is a ${NAME} that coswitch can fill: a variable's name and nothing else.
var braceRef = regexp.MustCompile(`\$\{([A-Z_][A-Z0-9_]*)\}`)

type madeLine struct {
	form   string   // the line as the config writes it
	secret bool     // it uses something the keychain holds, or will hold
	needs  []string // names that neither the file nor the context sets
	uses   []string // lines of the file it uses that are made with others themselves
}

// refersOnly says whether every $ of a line of the file begins a ${NAME}.
func (im *envImport) refersOnly(name string) bool {
	value := im.file[name]
	return !im.quoted[name] && braceRef.MatchString(value) && !strings.Contains(braceRef.ReplaceAllString(value, ""), "$")
}

// made is what a line of the file that is made with others comes to; nil when coswitch cannot fill it.
func (im *envImport) made(saved config.Settings, name string, seen map[string]bool) *madeLine {
	if !im.refersOnly(name) || seen[name] {
		return nil
	}
	if seen == nil {
		seen = map[string]bool{}
	}
	seen[name] = true
	defer delete(seen, name)
	m := &madeLine{}
	ok := true
	m.form = braceRef.ReplaceAllStringFunc(im.file[name], func(ref string) string {
		used := braceRef.FindStringSubmatch(ref)[1]
		value, inFile := im.file[used]
		_, hidden := saved["secrets."+used]
		written, plain := saved["env."+used]
		switch {
		case used == name:
			ok = false // PATH=${PATH}:... is the terminal's own
		case hidden:
			m.secret = true
		// An empty password, as a template has it, is one still to be set.
		case plugins.LooksSecret(used) && (plain && written == "" || !plain && inFile && value == ""):
			m.secret = true
			m.needs = append(m.needs, used)
		case plain:
			return "${env." + used + "}"
		case inFile && im.refersOnly(used):
			sub := im.made(saved, used, seen)
			if sub == nil {
				ok = false
				break
			}
			m.uses = append(append(m.uses, used), sub.uses...)
			m.needs = append(m.needs, sub.needs...)
			m.secret = m.secret || sub.secret
			switch {
			case im.written(saved, used, sub):
				return "${env." + used + "}"
			case len(sub.needs) > 0:
				ok = false
			default:
				m.secret = true
			}
		case inFile && strings.Contains(value, "$") && !im.quoted[used]:
			ok = false
		case inFile && ui.HoldsSecret(used, value):
			m.secret = true
		case inFile:
			return "${env." + used + "}"
		case used == "HOME" || used == "USER" || used == "LOGNAME": // every terminal has them
		default:
			m.secret = m.secret || plugins.LooksSecret(used)
			m.needs = append(m.needs, used)
		}
		return ref
	})
	if !ok {
		return nil
	}
	slices.Sort(m.needs)
	m.needs = slices.Compact(m.needs)
	return m
}

// written says whether a made line can be written in the config: a name kept in the keychain stays there,
// and the line's own text must be no secret.
func (im *envImport) written(saved config.Settings, name string, m *madeLine) bool {
	if im.kept(saved, name) {
		return false
	}
	if noSecretBeside(im.file[name]) {
		return true
	}
	if m.secret || len(m.needs) > 0 {
		return false
	}
	filled, ok := im.completed(saved, name)
	return ok && !ui.HoldsSecret(name, filled)
}

func (im *envImport) kept(saved config.Settings, name string) bool {
	_, here := saved["secrets."+name]
	return here || im.parent["secrets."+name] != ""
}

// noSecretBeside says whether a line's own text, what stands beside its references, is plainly no secret:
// only what joins them, or an address whose password is one of them.
func noSecretBeside(value string) bool {
	literal := func(s string) string { return braceRef.ReplaceAllString(s, "") }
	if strings.Trim(literal(value), ":@/.,-_?&= ") == "" {
		return true
	}
	scheme, rest, ok := strings.Cut(value, "://")
	if !ok || !addressScheme.MatchString(scheme) {
		return false
	}
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	login, host := "", authority
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		login, host = authority[:i], authority[i+1:]
	}
	user, password, _ := strings.Cut(login, ":")
	path, query, _ := strings.Cut(tail, "?")
	if literal(password) != "" || ui.HoldsSecret("DB_USER", literal(user)) ||
		ui.HoldsSecret("HOST", "https://"+literal(host)) || ui.HoldsSecret("PAGE", literal(path)) {
		return false
	}
	for _, pair := range strings.FieldsFunc(query, func(r rune) bool { return r == '&' || r == '#' }) {
		key, value, _ := strings.Cut(pair, "=")
		if ui.HoldsSecret(strings.ToUpper(key), literal(value)) {
			return false
		}
	}
	return true
}

var addressScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// completed is a line of the file with what it uses filled in, from the context first and then the file.
// It is not ok when something it uses is set nowhere.
func (im *envImport) completed(saved config.Settings, name string) (string, bool) {
	return im.completeLine(saved, name, map[string]bool{})
}

func (im *envImport) completeLine(saved config.Settings, name string, seen map[string]bool) (string, bool) {
	if !im.refersOnly(name) || seen[name] {
		return "", false
	}
	seen[name] = true
	defer delete(seen, name)
	ok := true
	filled := braceRef.ReplaceAllStringFunc(im.file[name], func(ref string) string {
		used := braceRef.FindStringSubmatch(ref)[1]
		value, inFile := im.file[used]
		if _, hidden := saved["secrets."+used]; hidden {
			item, err := im.fill(saved, "secrets."+used)
			if err == nil {
				for _, v := range im.values {
					if v.item == item {
						return v.value
					}
				}
				held, found, err := im.get(used, item)
				if found && err == nil {
					return held
				}
				im.failed = errors.Join(im.failed, err)
			}
			if inFile && value != "" && !im.refersOnly(used) {
				return value
			}
			ok = false
			return ref
		}
		written, plain := saved["env."+used]
		empty := plugins.LooksSecret(used) && (plain && written == "" || !plain && inFile && value == "")
		switch {
		case empty:
		case plain:
			return im.expanded(saved, "env."+used, written)
		case inFile && im.refersOnly(used):
			sub, fine := im.completeLine(saved, used, seen)
			ok = ok && fine
			return sub
		case inFile && ui.HoldsSecret(used, value):
			return value
		case inFile:
			if rest, home := strings.CutPrefix(value, "~/"); home {
				return im.a.home + "/" + rest
			}
			return value
		case used == "HOME":
			return im.a.home
		case used == "USER" || used == "LOGNAME":
			if own, set := im.a.state.BaseLookup(im.a.lookup)(used); set {
				return own
			}
		}
		ok = false
		return ref
	})
	if rest, home := strings.CutPrefix(filled, "~/"); home {
		filled = im.a.home + "/" + rest
	}
	return filled, ok
}

// fillsItself are the lines of the file that import writes or stores filled: those made with something the
// keychain holds, an address that would be hidden, and the lines these use.
func (im *envImport) fillsItself(saved config.Settings) map[string]*madeLine {
	out := map[string]*madeLine{}
	for name, value := range im.file {
		m := im.made(saved, name, nil)
		if m == nil || !m.secret && !(strings.Contains(value, "://") && (im.kept(saved, name) || ui.HoldsSecret(name, value))) {
			continue
		}
		for _, line := range append(m.uses, name) {
			out[line] = im.made(saved, line, nil)
		}
	}
	return out
}

// takeMade puts a made line in the context. It reports false for one to be kept as written.
func (im *envImport) takeMade(saved config.Settings, name string, m *madeLine) (bool, error) {
	if im.written(saved, name, m) {
		im.a.cfg.Set(im.context, "env."+name, m.form)
		im.added = append(im.added, name)
		if len(m.needs) > 0 {
			im.needy = append(im.needy, name)
		}
		return true, nil
	}
	value, ok := im.completed(saved, name)
	if !ok || im.failed != nil {
		return false, im.failed
	}
	if err := im.hide(name, value, im.parent); err != nil {
		return false, err
	}
	im.hidden = append(im.hidden, name)
	im.filled = append(im.filled, name)
	return true, nil
}

// findAbsent are the passwords that lines of the file use and the context names, but the keychain does
// not have and the file does not bring, as on a new machine. Each comes with the lines that use it.
func (im *envImport) findAbsent(saved config.Settings) (map[string][]string, error) {
	absent := map[string][]string{}
	for _, line := range sortedKeys(im.file) {
		if im.quoted[line] {
			continue
		}
		for _, ref := range braceRef.FindAllStringSubmatch(im.file[line], -1) {
			name := ref[1]
			if saved["secrets."+name] == "" || im.file[name] != "" || slices.Contains(absent[name], line) {
				continue
			}
			item, err := im.item(saved, "secrets."+name)
			if err != nil {
				return nil, err
			}
			_, found, err := im.get(name, item)
			if err != nil {
				return nil, err
			}
			if !found {
				absent[name] = append(absent[name], line)
			}
		}
	}
	return absent, nil
}
