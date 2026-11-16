package config

import (
	"fmt"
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
	visiting := map[string]bool{}
	var value func(key string) (string, error)
	value = func(key string) (string, error) {
		if v, ok := out[key]; ok {
			return v, nil
		}
		raw, ok := s[key]
		if !ok {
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
			i := strings.Index(rest, "${")
			if i < 0 {
				b.WriteString(rest)
				break
			}
			if i > 0 && rest[i-1] == '$' {
				b.WriteString(rest[:i-1] + "${")
				rest = rest[i+2:]
				continue
			}
			end := strings.IndexByte(rest[i:], '}')
			if end < 0 {
				return "", fmt.Errorf("%s: %q has ${ without a closing }", key, raw)
			}
			name := strings.TrimSpace(rest[i+2 : i+end])
			b.WriteString(rest[:i])
			rest = rest[i+end+1:]
			switch {
			case name == "context":
				b.WriteString(context)
			case isVariable(name):
				v, _ := env(name)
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
	for k := range s {
		if _, err := value(k); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Refs lists the settings and variables a value uses, as written: "${kubernetes.namespace}".
func Refs(raw string) []string {
	var out []string
	for {
		i := strings.Index(raw, "${")
		if i < 0 {
			return out
		}
		end := strings.IndexByte(raw[i:], '}')
		if end < 0 {
			return out
		}
		if i == 0 || raw[i-1] != '$' {
			out = append(out, raw[i:i+end+1])
		}
		raw = raw[i+end+1:]
	}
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
