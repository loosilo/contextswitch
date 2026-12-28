package config

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Expand fills in ${...} in every value:
//
//	${kubernetes.namespace}  another setting (its short name works when it is unique: ${namespace})
//	${context}               the context's name
//	${HOME}                  a variable, from the context's secrets or the terminal before coswitch
//	$${                      a literal ${
//
// resolve turns a short name into a full one. An unset setting or variable is an error.
func Expand(s Settings, context string, resolve func(string) (string, error), env func(string) (string, bool)) (Settings, error) {
	return ExpandSecrets(s, context, resolve, env, nil)
}

// ExpandSecrets reads a keychain reference through read. The secrets section itself still holds
// item names. With no reader, a keychain reference cannot be expanded.
// With keys, it fills in only those, and what they refer to.
func ExpandSecrets(s Settings, context string, resolve func(string) (string, error), env func(string) (string, bool), read func(key, item string) (string, error), keys ...string) (Settings, error) {
	out := Settings{}
	value := expander(s, out, context, resolve, env, read)
	if len(keys) == 0 {
		keys = slices.Sorted(maps.Keys(s))
	}
	for _, k := range keys {
		if _, err := value(k); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Resolves says whether every ${...} of one value leads to something, without opening the keychain.
func Resolves(s Settings, key, context string, resolve func(string) (string, error), env func(string) (string, bool)) bool {
	_, err := expander(s, Settings{}, context, resolve, env, func(_, _ string) (string, error) { return "", nil })(key)
	return err == nil
}

// ReferenceError is a ${...} of setting Key that leads nowhere. Its text quotes Ref, which in a
// secret may be part of the value rather than a reference.
type ReferenceError struct {
	Key, Ref string
	Unknown  bool   // the name is no setting coswitch has, and no variable's
	Why      string // what is wrong with it
}

func (e *ReferenceError) Error() string {
	if e.Unknown {
		return fmt.Sprintf("%s uses %s: %s", e.Key, e.Ref, e.Why)
	}
	return fmt.Sprintf("%s uses %s, %s", e.Key, e.Ref, e.Why)
}

const notSet = "which is not set"

// Unset is the variable or secret that Ref names, when all that is wrong is that nothing sets it.
func (e *ReferenceError) Unset() string {
	name := strings.TrimPrefix(strings.TrimPrefix(refName(e.Ref), "env."), "secrets.")
	if e.Why != notSet || !isVariable(name) {
		return ""
	}
	return name
}

// SecretReference is the keychain setting that a reference names, or "" for another kind of reference.
// ${env.NAME} is one when the secret NAME took the variable's place.
func SecretReference(s Settings, name string) string {
	if n, ok := strings.CutPrefix(name, "secrets."); ok && isVariable(n) {
		return name
	}
	if n, ok := strings.CutPrefix(name, "env."); ok && isVariable(n) {
		if _, plain := s[name]; !plain {
			name = n
		}
	}
	if isVariable(name) {
		key := "secrets." + name
		if _, ok := s[key]; ok {
			return key
		}
	}
	return ""
}

// PlainOver has the plain variable name take the place of the secret of that name in s. What referred
// to the secret then reads the variable, so that ${env.NAME}, ${NAME} and NAME agree.
func PlainOver(s Settings, name string) {
	delete(s, "secrets."+name)
	Replaced("env."+name, s["env."+name])
	if !isVariable(name) {
		return
	}
	ref := regexp.MustCompile(`\$?\$\{\s*(secrets\.)?` + name + `\s*\}`)
	for key, value := range s {
		if key == "env."+name {
			continue // there ${NAME} is the terminal's own, as in PATH: ${PATH}:...
		}
		s[key] = ref.ReplaceAllStringFunc(value, func(found string) string {
			if strings.HasPrefix(found, "$$") {
				return found // text, not a reference
			}
			return "${env." + name + "}"
		})
	}
}

// expander returns the value of a setting of s with ${...} filled in, keeping each in out.
func expander(s, out Settings, context string, resolve func(string) (string, error), env func(string) (string, bool), read func(key, item string) (string, error)) func(string) (string, error) {
	visiting := map[string]bool{}
	var value func(key string) (string, error)
	value = func(key string) (string, error) {
		if v, ok := out[key]; ok {
			return v, nil
		}
		raw, ok := s[key]
		if !ok {
			return "", fmt.Errorf("%s is not set", key)
		}
		if visiting[key] {
			return "", fmt.Errorf("%s refers to itself through ${...}", key)
		}
		visiting[key] = true
		defer delete(visiting, key)
		var b strings.Builder
		rest := raw
		for {
			text, ref, after := nextRef(rest)
			b.WriteString(text)
			if ref == "" {
				break
			}
			if !strings.HasSuffix(ref, "}") {
				return "", fmt.Errorf("%s has ${ without a closing }", key)
			}
			name := refName(ref)
			stored := SecretReference(s, name)
			rest = after
			broken := func(why string) error { return &ReferenceError{Key: key, Ref: ref, Why: why} }
			switch {
			case name == "context":
				b.WriteString(context)
			case stored != "":
				if _, ok := s[stored]; !ok {
					return "", broken(notSet)
				}
				item, err := value(stored)
				if err != nil {
					return "", err
				}
				if read == nil {
					return "", broken("which needs the keychain")
				}
				v, err := read(stored, item)
				if err != nil {
					return "", fmt.Errorf("%s uses %s: %w", key, ref, err)
				}
				b.WriteString(v)
			case isVariable(name):
				v, set := env(name)
				if !set {
					if _, here := s["env."+name]; here && key != "env."+name {
						return "", broken(fmt.Sprintf("%s; ${env.%s} is the %s set here", notSet, name, name))
					}
					return "", broken(notSet)
				}
				b.WriteString(v)
			default:
				full, err := resolve(name)
				if err != nil {
					return "", &ReferenceError{Key: key, Ref: ref, Unknown: true, Why: err.Error()}
				}
				if _, ok := s[full]; !ok {
					return "", broken(notSet)
				}
				v, err := value(full)
				if err != nil {
					return "", err
				}
				b.WriteString(v)
			}
		}
		out[key] = b.String()
		return out[key], nil
	}
	return value
}

// nextRef splits a value at its first ${...}: the text before it, with $${ read as ${, the reference as
// written, and what follows. ref is "" when there is none, and runs to the end when its } is missing.
func nextRef(raw string) (text, ref, rest string) {
	var b strings.Builder
	for {
		i := strings.Index(raw, "${")
		if i < 0 {
			return b.String() + raw, "", ""
		}
		if i > 0 && raw[i-1] == '$' {
			b.WriteString(raw[:i-1] + "${")
			raw = raw[i+2:]
			continue
		}
		b.WriteString(raw[:i])
		if end := strings.IndexByte(raw[i:], '}'); end >= 0 {
			return b.String(), raw[i : i+end+1], raw[i+end+1:]
		}
		return b.String(), raw[i:], ""
	}
}

var contextRef = regexp.MustCompile(`\$?\$\{\s*context\s*\}`)

// Named is a value with ${context} filled in, for one that leaves its context.
func Named(raw, context string) string {
	return contextRef.ReplaceAllStringFunc(raw, func(ref string) string {
		if strings.HasPrefix(ref, "$$") {
			return ref // a literal ${context}
		}
		return strings.ReplaceAll(context, "${", "$${")
	})
}

func refName(ref string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(ref, "${"), "}"))
}

// Refs lists the settings and variables a value uses, as written: "${kubernetes.namespace}".
func Refs(raw string) []string {
	var out []string
	for {
		_, ref, rest := nextRef(raw)
		if ref == "" {
			return out
		}
		out = append(out, ref)
		raw = rest
	}
}

// Names lists the names in a value's references. A reference that is not closed gives the names it may
// have meant: in "${a ${b}", a and b.
func Names(raw string) []string {
	var out []string
	for _, ref := range Refs(raw) {
		for _, part := range strings.Split(refName(ref), "${") {
			out = append(out, strings.TrimSpace(part))
		}
	}
	return out
}

func isVariable(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}
