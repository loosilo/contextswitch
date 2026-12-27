package plugins

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// An address says which database or server a terminal is on, so it is shown, without the secrets in it:
// the password, a token that signs in on its own, and a signature or token in its query. HidePasswords
// decides it for every command, the screen and the form. Only what is printed is changed, never what a
// program gets, what is saved or what is compared.

// HidePasswords is value as it may be printed. name is the variable or setting the value is of, with or
// without its env., and "" for any other text: a few names say what no address does.
func HidePasswords(name, value string) string {
	return masked(value, secretParts(name, value, false, false))
}

// Passwords are the parts of value that HidePasswords hides, as they are written, for finding them in a
// message that repeats one without its address.
func Passwords(name, value string) []string {
	var out []string
	for _, s := range secretParts(name, value, false, false) {
		out = append(out, value[s[0]:s[1]])
	}
	return out
}

// HideTyped is HidePasswords for a value that is still being typed. The @ that tells an address's password
// from its port is not there yet, so what follows a user's colon is hidden as soon as it cannot be one, and
// a token typed first is hidden by its looks.
func HideTyped(name, value string) string {
	shown := HidePasswords(name, value)
	i := strings.LastIndex(shown, "://")
	if i < 0 {
		return shown
	}
	typed := shown[i+len("://"):]
	user, rest, colon := strings.Cut(typed, ":")
	if strings.HasPrefix(typed, "[") || strings.ContainsAny(user, "/?#@;, |") { // an IPv6 host, or past the host
		return shown
	}
	// A port ends where what may follow a host begins. A password typed as it is may hold those characters
	// too, so what cannot be a port hides all that comes after the colon.
	port := rest
	if end := strings.IndexAny(rest, "/?#;, |"); end > 0 {
		port = rest[:end]
	}
	switch {
	case colon && !strings.Contains(rest, "@") && !mayBePort(port):
		return shown[:len(shown)-len(rest)] + Mask
	case !colon && !strings.Contains(user, ".") && keyShaped(user):
		return shown[:i+len("://")] + Mask
	}
	return shown
}

// mayBePort says whether what is typed after a host's colon can be its port, or a reference to one.
func mayBePort(s string) bool {
	return len(s) <= 5 && strings.Trim(s, "0123456789") == "" || strings.HasPrefix(s, "${")
}

func masked(value string, spans [][2]int) string {
	var b strings.Builder
	at := 0
	for _, s := range spans {
		b.WriteString(value[at:s[0]])
		b.WriteString(Mask)
		at = s[1]
	}
	b.WriteString(value[at:])
	return b.String()
}

// ShownAddress is what may be read of a variable that is named like a secret and named an address too,
// like PIP_TOKEN_URL: an address that signs in is shown with the whole sign-in hidden, since there the
// user's place may be the token's. false: it stays hidden whole, as it does when anything after the host
// could be a key, or a second @ follows the sign-in, which can be the rest of a password typed unencoded.
func ShownAddress(name, value string) (string, bool) {
	bare := bareName(name)
	if !namesAddress(bare) || namesHook(bare) || !strings.Contains(value, "://") || strings.ContainsAny(value, " \t\r\n,|") {
		return "", false
	}
	start := schemeAt.FindStringIndex(value)
	if start == nil || start[0] != 0 {
		return "", false
	}
	body := value[start[1]:]
	end := userinfoEnd(strings.ToLower(value[:start[1]-len("://")]), body)
	if end <= 0 || end != strings.LastIndexByte(body, '@') {
		return "", false
	}
	// The query's signatures and tokens are hidden as anywhere; what was found in the sign-in gives way to it.
	spans := slices.DeleteFunc(secretParts(name, value, false, false), func(s [2]int) bool { return s[0] < start[1]+end })
	shown := masked(value, slices.Insert(spans, 0, [2]int{start[1], start[1] + end}))
	if holdsKeyRun(percentDecoded(shown)) || mayHoldKey(shown[strings.IndexByte(shown, '@')+1:]) || strings.Count(shown, "://") != 1 {
		return "", false
	}
	return shown, true
}

// mayHoldKey says whether anything after the host of an address could be a key: a known token, a long run,
// or a long piece that is not words, as a UUID is. Under a name that says secret, doubt keeps it hidden.
func mayHoldKey(hostAndAfter string) bool {
	i := strings.IndexAny(hostAndAfter, "/?#")
	if i < 0 {
		return false
	}
	pieces := strings.FieldsFunc(percentDecoded(hostAndAfter[i:]), func(r rune) bool { return strings.ContainsRune("/?#&=;", r) })
	return slices.ContainsFunc(pieces, func(piece string) bool {
		piece = strings.ReplaceAll(piece, Mask, "")
		return slices.ContainsFunc(alnumRun.FindAllString(piece, -1), func(run string) bool { return len(run) >= 16 }) ||
			len(piece) >= 12 && !personName.MatchString(piece) || len(piece) >= 16 && knownToken.MatchString(piece)
	})
}

var (
	schemeAt = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://`)
	// What stands between the :// and the path of an address that signs nobody in: hosts and ports.
	hostsOnly = regexp.MustCompile(`^(?:(?:\[[^\]]*\]|[^:@\[\]\s,|;]+)(?::\d+)?)?(?:[\s,|;].*)?$`)
	// A host with no dot, with or without its port, and one that is written in full.
	oneWord  = regexp.MustCompile(`^[A-Za-z0-9_-]+(?::\d+)?$`)
	fullHost = regexp.MustCompile(`^(?:localhost|(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}|\d+(?:\.\d+){3}|[A-Za-z0-9.-]+:\d+)(?:[:/?#]|$)`)
	// The sign-ins that have no address around them.
	hostPort = regexp.MustCompile(`^([^\s:/@=]+):(\S*)@(?:\[[0-9A-Fa-f:.]*\]|[A-Za-z0-9._-]+):\d+(?:/\S*)?$`)
	proxy    = regexp.MustCompile(`^([^\s:/@=]+):(\S*)@(?:\[[0-9A-Fa-f:.]*\]|[A-Za-z0-9._-]+)(?::\d+)?/?$`)
	goDSN    = regexp.MustCompile(`^([^\s:/@=]+):(.*)@(?:(?:tcp6?|unix)\([^)]*\))?/`)
	// ${NAME} and no more: a reference holds no password.
	onlyRefs = regexp.MustCompile(`^(?:\$\{[A-Za-z_][A-Za-z0-9_.-]*\})+$`)
	// Where a parameter may begin in what follows an address's host, and its name. \u0026 is how --json
	// writes &.
	boundary  = regexp.MustCompile(`[?#&]|\\u0026|;[A-Za-z0-9_.%\[\]-]+=`)
	paramName = regexp.MustCompile(`^([A-Za-z0-9_.%\[\]-]+)=`)
	// A user's name as people choose one: words, and at most a short number at the end.
	personName = regexp.MustCompile(`^_*[A-Z]?[a-z]+(?:[A-Z][a-z]+|[._+-]+[A-Z]?[a-z]+)*[0-9]{0,4}_*$`)
	knownToken = regexp.MustCompile(`^(?:gh[a-z]_|github_pat_|glpat-|xox[a-z]-|npm_|hf_|pypi-|whsec_|(?:sk|pk|rk)[-_](?:live|test|proj|ant)|AKIA|ASIA|eyJ)`)
	alnumRun   = regexp.MustCompile(`[A-Za-z0-9]+`)
)

// secretParts are the places in value that are not to be read, in order. anyLone takes whatever stands
// alone before an @ for a token. inText says value is a word of a message, where what was hidden already,
// whole or cut to fit a line, stays as it is, and punctuation may follow an address.
func secretParts(name, value string, anyLone, inText bool) [][2]int {
	bare := bareName(name)
	var spans [][2]int
	hide := func(from, to int) {
		if from >= to || inText && strings.Trim(value[from:to], "•…") == "" || onlyRefs.MatchString(value[from:to]) {
			return
		}
		spans = append(spans, [2]int{from, to})
	}
	// toEnd hides what runs to the end of its part of an address, and leaves what only separates it from
	// what follows.
	toEnd := func(from, to int) {
		after := " \t\r\n,|"
		if inText {
			after += "'`\")]}.:;"
		}
		hide(from, from+len(strings.TrimRight(value[from:to], after)))
	}
	starts := addressStarts(value)
	if len(starts) == 0 {
		schemeless(bare, value, hide, toEnd)
	}
	for i, s := range starts {
		end := len(value)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		scheme, body := strings.ToLower(value[s[0]:s[1]-len("://")]), value[s[1]:end]
		host := s[1]
		if at := userinfoEnd(scheme, body); at >= 0 {
			host += at + 1
			signIn(scheme, body[:at], anyLone, func(from, to int) { hide(s[1]+from, s[1]+to) })
		}
		parameters(value[host:end], inText, func(name string, from, to int) {
			from, to = host+from, host+to
			switch {
			case signs(name) || signsInWhenDecoded(value[from:to]):
				toEnd(from, to)
			case strings.Contains(value[from:to], "://"): // an address within an address: ?next=https://…
				for _, inner := range secretParts("", value[from:to], anyLone, inText) {
					hide(from+inner[0], from+inner[1])
				}
			}
		})
		// A chat webhook's path is its password, and only the variable's name can tell it from a page.
		if namesHook(bare) {
			if slash := strings.IndexByte(value[host:end], '/'); slash >= 0 {
				toEnd(host+slash+1, end)
			}
		}
	}
	slices.SortFunc(spans, func(x, y [2]int) int { return x[0] - y[0] })
	// A token in the path of a webhook is within the path already hidden.
	out := spans[:0]
	for _, s := range spans {
		if len(out) > 0 && s[0] < out[len(out)-1][1] {
			out[len(out)-1][1] = max(out[len(out)-1][1], s[1])
			continue
		}
		out = append(out, s)
	}
	return out
}

// signsInWhenDecoded says whether value is an address written encoded, as one is within another, that
// holds a password.
func signsInWhenDecoded(value string) bool {
	decoded := percentDecoded(value)
	return decoded != value && strings.Contains(decoded, "://") && len(secretParts("", decoded, false, false)) > 0
}

// addressStarts are where each address of value begins, and where its scheme ends. A list has several.
func addressStarts(value string) [][2]int {
	var out [][2]int
	for _, m := range schemeAt.FindAllStringIndex(value, -1) {
		// Past the first, one begins only after what separates a list: else it is part of a password, or a
		// value in the query of the one before.
		if len(out) > 0 && strings.IndexByte(" \t\r\n,|", value[m[0]-1]) < 0 {
			before := value[out[len(out)-1][0]:m[0]]
			before = before[strings.LastIndexAny(before, " \t\r\n,|")+1:]
			if strings.IndexByte(";=\"'([<{&?", value[m[0]-1]) < 0 || strings.ContainsAny(before, "?#") {
				continue
			}
		}
		out = append(out, [2]int{m[0], m[1]})
	}
	return out
}

// userinfoEnd is where the @ is that ends the sign-in of an address, body being all after its ://, and -1
// when it signs nobody in. An address that reads as one is taken at its word: what stands before the first
// / ? or # is who and where, and an @ further on signs nobody in.
func userinfoEnd(scheme, body string) int {
	last := strings.LastIndexByte(body, '@')
	if last < 0 {
		return -1
	}
	authority := body
	if i := strings.IndexAny(body, "/?#"); i >= 0 {
		authority = body[:i]
	}
	at := strings.LastIndexByte(authority, '@')
	// A database's password typed with an @ or a / in it can leave one of its words where the host should
	// be. No path of a database holds an address, so with no query before it, a host after a later @ is
	// where the password ended.
	if host := authority[at+1:]; at < last && namesDatabase(scheme) && strings.Contains(authority, ":") &&
		oneWord.MatchString(host) && !strings.HasPrefix(host, "localhost") &&
		!strings.Contains(body[len(authority):last], "=") && fullHost.MatchString(body[last+1:]) {
		return last
	}
	if at >= 0 || hostsOnly.MatchString(authority) {
		return at
	}
	// No host and port: the password holds a / ? or # that should have been encoded.
	return last
}

func namesDatabase(scheme string) bool {
	return slices.ContainsFunc([]string{"postgres", "mysql", "mariadb", "redis", "mongodb", "amqp"}, func(db string) bool {
		return strings.HasPrefix(scheme, db)
	})
}

// signIn hides what signs in of the part before an address's @.
func signIn(scheme, userinfo string, anyLone bool, hide func(from, to int)) {
	user, password, both := strings.Cut(userinfo, ":")
	if password != "" {
		hide(len(userinfo)-len(password), len(userinfo))
		// https://TOKEN:x-oauth-basic@ signs in with what stands where the name does.
		if keyShaped(user) || password == "x-oauth-basic" {
			hide(0, len(user))
		}
		return
	}
	if anyLone && !both || loneToken(scheme, user) {
		hide(0, len(user))
	}
}

// loneToken says whether what stands alone before an @ is a token and not a user's name. A web address
// signs in with a token that way, so there only a plain name is taken for one; a database, an SSH server
// and the like are given a user's name.
func loneToken(scheme, user string) bool {
	if keyShaped(user) {
		return true
	}
	if !strings.Contains(scheme, "http") {
		return false
	}
	decoded := percentDecoded(user)
	return decoded != "" && !strings.Contains(decoded, "@") && (len(decoded) > 24 || !personName.MatchString(decoded))
}

// keyShaped says whether s is plainly made by a machine, however it is encoded.
func keyShaped(s string) bool {
	s = percentDecoded(s)
	return knownToken.MatchString(s) || holdsKeyRun(s)
}

// holdsKeyRun says whether s holds sixteen or more letters and digits together.
func holdsKeyRun(s string) bool {
	return slices.ContainsFunc(alnumRun.FindAllString(s, -1), func(run string) bool {
		return len(run) >= 16 && strings.ContainsAny(run, "0123456789") && strings.Trim(run, "0123456789") != ""
	})
}

// parameters calls each with the parameters of rest, all that follows an address's host: the name of one,
// "" for what has none, and where its value is. A query runs from the first ? to a #, its parameters apart
// at each &. What follows the # is read the same way, for a sign-in comes back there too
// (#access_token=). A ; before name= starts a parameter too, as jdbc addresses have it. A password may
// hold these characters, so one that signs ends only where its own kind does: after a ; at the next ;, and
// in a query not at a ;.
func parameters(rest string, inText bool, each func(name string, from, to int)) {
	start := 0
	part := func(end int) {
		if m := paramName.FindStringSubmatchIndex(rest[start:end]); m != nil {
			each(rest[start+m[2]:start+m[3]], start+m[1], end)
		} else {
			each("", start, end)
		}
	}
	signing := func() bool {
		m := paramName.FindStringSubmatch(rest[start:])
		return m != nil && signs(m[1])
	}
	query, fragment, semicolon := false, false, false // semicolon: a ; began this part, outside a query
	for _, m := range boundary.FindAllStringIndex(rest, -1) {
		next := m[1]
		if semicolon && rest[m[0]] != ';' && signing() {
			continue
		}
		switch rest[m[0]] {
		case '?':
			if query && !fragment { // part of the value before it
				continue
			}
			query = true
		case '#':
			if fragment {
				continue
			}
			fragment = true
		case '&':
			if !query && !fragment {
				continue
			}
		case '\\':
			if !inText || !query && !fragment {
				continue
			}
		case ';':
			if (query || fragment) && signing() {
				continue
			}
			next = m[0] + 1
		}
		part(m[0])
		start, semicolon = next, rest[m[0]] == ';' && !query && !fragment
	}
	part(len(rest))
}

// signs says whether a query parameter of this name carries a signature, a token or a password.
func signs(name string) bool {
	n := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "", "[", "", "]", "").Replace(percentDecoded(name)))
	for _, end := range []string{"token", "signature", "secret", "password", "passwd", "apikey"} {
		if strings.HasSuffix(n, end) {
			return true
		}
	}
	return slices.Contains([]string{"sig", "key", "auth", "pwd", "pass", "sas", "jwt", "accesskey", "secretkey", "authkey", "authorization", "subscriptionkey"}, n)
}

// schemeless hides the password of a sign-in that is written with no address around it.
func schemeless(name, value string, hide, toEnd func(from, to int)) {
	upper := strings.ToUpper(name)
	if key, ok := strings.CutPrefix(upper, "BUNDLE_"); ok && !bundleSetting(key) && value != "" && !strings.ContainsAny(value[:1], "/~.-") {
		user, password, both := strings.Cut(value, ":")
		switch {
		case both:
			toEnd(len(value)-len(password), len(value))
			if keyShaped(user) {
				hide(0, len(user))
			}
		// A token alone is a user with no password. Only a name with a dot written in it, __, is plainly a
		// host; under another, what is no key stays.
		case keyShaped(value) || strings.Contains(key, "__") && len(value) >= 8 && loneToken("https", value):
			toEnd(0, len(value))
		}
		return
	}
	forms := []*regexp.Regexp{goDSN, hostPort}
	if strings.HasSuffix(upper, "PROXY") {
		forms = append(forms, proxy)
	}
	for _, form := range forms {
		if m := form.FindStringSubmatchIndex(value); m != nil {
			hide(m[4], m[5])
			if m[4] == m[5] && keyShaped(value[m[2]:m[3]]) {
				hide(m[2], m[3])
			}
			return
		}
	}
}

// bundleSetting says whether what follows BUNDLE_ is one of Bundler's own settings whose value may hold a
// colon, and so no host. A host is written with __ for each dot, and may have none.
func bundleSetting(key string) bool {
	return slices.Contains([]string{"APP_CONFIG", "GEMFILE", "ONLY", "PATH", "WITH", "WITHOUT"}, key) ||
		slices.ContainsFunc([]string{"BUILD__", "LOCAL__", "MIRROR__", "GEM__", "ORIG_"}, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
}

func bareName(name string) string {
	name = strings.TrimPrefix(name, "env.")
	return strings.TrimPrefix(name, "secrets.")
}

// namesHook says whether a variable's name says its address is a webhook.
func namesHook(name string) bool {
	return slices.ContainsFunc(strings.Split(strings.ToUpper(name), "_"), func(word string) bool {
		return strings.HasSuffix(word, "HOOK") || strings.HasSuffix(word, "HOOKS")
	})
}

// namesAddress says whether a variable's name says it holds an address.
func namesAddress(name string) bool {
	return slices.ContainsFunc(strings.Split(strings.ToUpper(name), "_"), func(word string) bool {
		return strings.HasSuffix(word, "URL") || strings.HasSuffix(word, "URI") ||
			slices.Contains([]string{"DSN", "INDEX", "REGISTRY", "PROXY", "REPO", "REPOSITORY", "REMOTE", "ENDPOINT"}, word)
	})
}

func percentDecoded(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}
