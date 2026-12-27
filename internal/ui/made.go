package ui

import (
	"regexp"
	"strings"
)

// MadeRef is a ${NAME} that coswitch can fill: a variable's name, or one of the file's own env.NAME and
// secrets.NAME. The first submatch is all of it between the braces.
var MadeRef = regexp.MustCompile(`\$\{((?:env\.|secrets\.)?[A-Z_][A-Z0-9_]*)\}`)

// Refers says whether a variable's value is made with others: every $ of it begins a ${NAME}, and none
// of them is the variable itself, as in PATH=${PATH}:... which is the terminal's own.
func Refers(name, value string) bool {
	refs := MadeRef.FindAllStringSubmatch(value, -1)
	for _, ref := range refs {
		if ref[1] == name {
			return false
		}
	}
	return len(refs) > 0 && !strings.Contains(MadeRef.ReplaceAllString(value, ""), "$")
}

// NoSecretBeside says whether a line's own text, what stands beside its references, is plainly no secret:
// only what joins them, or an address whose password is one of them.
func NoSecretBeside(value string) bool {
	literal := func(s string) string { return MadeRef.ReplaceAllString(s, "") }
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
	if literal(password) != "" || HoldsSecret("DB_USER", literal(user)) ||
		HoldsSecret("HOST", "https://"+literal(host)) || HoldsSecret("PAGE", literal(path)) {
		return false
	}
	for _, pair := range strings.FieldsFunc(query, func(r rune) bool { return r == '&' || r == '#' }) {
		key, value, _ := strings.Cut(pair, "=")
		if HoldsSecret(strings.ToUpper(key), literal(value)) {
			return false
		}
	}
	return true
}

var addressScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
