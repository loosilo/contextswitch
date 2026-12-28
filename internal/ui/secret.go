package ui

import "strings"

// HoldsSecret is the form's judgement of a variable, for what reads them from elsewhere: one rule for both.
func HoldsSecret(name, value string) bool { return holdsSecret(name, value) }

// OpenSignIn is where what is typed in an address may still turn out a sign-in, or -1. A token typed by
// hand looks like the start of a host until its @ comes, so none of it is drawn before the address is past
// the point where an @ could follow.
func OpenSignIn(value string) int {
	for from := 0; ; {
		i := strings.Index(value[from:], "://")
		if i < 0 {
			return -1
		}
		from += i + len("://")
		host, ended := value[from:], false
		if end := strings.IndexAny(host, "/?#"); end >= 0 {
			host, ended = host[:end], true
		}
		colon := strings.LastIndexByte(host, ':')
		// A colon that no port follows starts a password with a slash in it.
		password := colon >= 0 && !strings.HasSuffix(host, "]") && !isPort(host[colon+1:])
		if from < len(value) && (!ended || password || strings.Contains(host, "@")) {
			return from
		}
	}
}

func isPort(s string) bool {
	return strings.HasPrefix(s, "${") || s != "" && strings.Trim(s, "0123456789") == ""
}
