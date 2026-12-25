package config

import (
	"fmt"
	"regexp"
	"strings"
)

// Expand fills in ${...} in every value:
//
//	${kubernetes.namespace}  another setting (its short name works when it is unique: ${namespace})
//	${context}               the context's name
//	${HOME}                  a variable, from the terminal as it was before coswitch
//	$${                      a literal ${
//
// resolve turns a short name into a full one. A setting that is not set is empty.
func Expand(s Settings, context string, resolve func(string) (string, error), env func(string) (string, bool)) (Settings, error) {
	out := Settings{}
	value := expander(s, out, context, resolve, env, false)
	for k := range s {
		if _, err := value(k); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Resolves says whether every ${...} of one value leads to something: Expand reads a setting or a
// variable that is not there as empty, and here that is an error, as a cycle is.
func Resolves(s Settings, key, context string, resolve func(string) (string, error), env func(string) (string, bool)) bool {
	_, err := expander(s, Settings{}, context, resolve, env, true)(key)
	return err == nil
}

// expander returns the value of a setting of s with ${...} filled in, keeping each in out. strict
// refuses a setting or a variable that is not there.
func expander(s, out Settings, context string, resolve func(string) (string, error), env func(string) (string, bool), strict bool) func(string) (string, error) {
	visiting := map[string]bool{}
	var value func(key string) (string, error)
	value = func(key string) (string, error) {
		if v, ok := out[key]; ok {
			return v, nil
		}
		raw, ok := s[key]
		if !ok {
			if strict {
				return "", fmt.Errorf("%s is not set", key)
			}
			return "", nil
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
			rest = after
			switch {
			case name == "context":
				b.WriteString(context)
			case isVariable(name):
				v, set := env(name)
				if strict && !set {
					return "", fmt.Errorf("%s uses ${%s}, which is not set", key, name)
				}
				b.WriteString(v)
			default:
				full, err := resolve(name)
				if err != nil {
					return "", fmt.Errorf("%s uses ${%s}: %v", key, name, err)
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
