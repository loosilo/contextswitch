package plugins

import "testing"

func TestHidePasswords(t *testing.T) {
	const m = Mask
	for _, c := range []struct{ name, value, want string }{
		// The password of an address; the rest is read.
		{"DATABASE_URL", "postgres://app:db-Tr0ub4dor@db.client-a.example/app", "postgres://app:" + m + "@db.client-a.example/app"},
		{"env.HTTPS_PROXY", "http://ada:prx-Tr0ub4dor@proxy.example:3128", "http://ada:" + m + "@proxy.example:3128"},
		{"REDIS", "redis://:red-Tr0ub4dor@cache.example:6379", "redis://:" + m + "@cache.example:6379"},
		{"X", "amqp://app:s3cret@[::1]:5672/vhost", "amqp://app:" + m + "@[::1]:5672/vhost"},
		{"X", "jdbc:postgresql://app:s3cret@db.example/app", "jdbc:postgresql://app:" + m + "@db.example/app"},
		// Odd and percent-encoded characters, encoded as they should be or not.
		{"X", "postgres://app:p%40ss%3Aw%2F@db.example/app", "postgres://app:" + m + "@db.example/app"},
		{"X", "postgres://app:p@ss:w)rd@db.example/app", "postgres://app:" + m + "@db.example/app"},
		{"X", "postgres://app:pa/ss?w#rd@db.example/app", "postgres://app:" + m + "@db.example/app"},
		{"X", "postgres://app:Tr0@ub4/d?or@db.example/app", "postgres://app:" + m + "@db.example/app"},
		{"X", "postgres://app:12/34@db.example:5432/app", "postgres://app:" + m + "@db.example:5432/app"},
		{"X", "https://ada:s3cret@gitserver/o/r.git@v1.2.3", "https://ada:" + m + "@gitserver/o/r.git@v1.2.3"},
		{"X", "postgres://app:a://b@db.example/app", "postgres://app:" + m + "@db.example/app"},
		{"X", "https://ada%40client.example:s3cret@host.example/", "https://ada%40client.example:" + m + "@host.example/"},
		// A token on its own signs in; the host is still read.
		{"X", "https://glpat-x7Kd93kfQ2mZ@git.example/a.git", "https://" + m + "@git.example/a.git"},
		{"X", "https://8f2b6c1d9e4a7b30@npm.example/", "https://" + m + "@npm.example/"},
		{"X", "https://TOKEN@host/path", "https://" + m + "@host/path"},
		{"X", "git+https://ghp_abc@github.example/a/b", "git+https://" + m + "@github.example/a/b"},
		{"X", "https://oauth2.token.value_that-is-very-long@git.example/", "https://" + m + "@git.example/"},
		{"X", "https://ghp_x7Kd93kfQ2mZ:x-oauth-basic@github.example/", "https://" + m + ":" + m + "@github.example/"},
		// A list of addresses.
		{"GOPROXY", "https://ada:go-Tr0ub4dor@a.example,https://b.example,direct", "https://ada:" + m + "@a.example,https://b.example,direct"},
		{"X", "https://a.example|https://ada:s3cret@b.example", "https://a.example|https://ada:" + m + "@b.example"},
		{"X", "redis://:one@a.example:1 redis://:two@b.example:2", "redis://:" + m + "@a.example:1 redis://:" + m + "@b.example:2"},
		// What Bundler and a few others take with no scheme.
		{"BUNDLE_GEMS__CLIENT___A__EXAMPLE", "ada:gem-Tr0ub4dor", "ada:" + m},
		{"env.BUNDLE_GEMS__CONTRIBSYS__COM", "9f3ab2c1:77de01ff", "9f3ab2c1:" + m},
		{"BUNDLE_GEMS__CLIENT__EXAMPLE", "ghp_x7Kd93kfQ2mZ", m},
		{"MYSQL_DSN", "app:s3cret@tcp(db.example:3306)/app", "app:" + m + "@tcp(db.example:3306)/app"},
		{"X", "ada:s3cret@proxy.example:3128", "ada:" + m + "@proxy.example:3128"},
		{"http_proxy", "ada:s3cret@proxy.example", "ada:" + m + "@proxy.example"},
		// The parameters that sign a request, and no others.
		{"SIGNED", "https://files.example/a.csv?X-Amz-Signature=7Kd93kfQ2mZ81hs&x=1", "https://files.example/a.csv?X-Amz-Signature=" + m + "&x=1"},
		{"X", "https://f.example/a?sv=2024&sig=abc%3D&se=2027", "https://f.example/a?sv=2024&sig=" + m + "&se=2027"},
		{"X", "https://f.example/a?token=abc&access_token=def&page=2#top", "https://f.example/a?token=" + m + "&access_token=" + m + "&page=2#top"},
		{"X", "https://f.example/a?X-Amz-Security-Token=abc&api_key=def", "https://f.example/a?X-Amz-Security-Token=" + m + "&api_key=" + m},
		{"X", "postgres://db.example/app?password=s3cret&sslmode=require", "postgres://db.example/app?password=" + m + "&sslmode=require"},
		// A webhook, when its name says so.
		{"SLACK_WEBHOOK_URL", "https://hooks.example/services/T0AB/x7Kd", "https://hooks.example/" + m},
		{"HOOK", "https://hooks.example/services/T0AB/x7Kd", "https://hooks.example/" + m},
	} {
		if got := HidePasswords(c.name, c.value); got != c.want {
			t.Errorf("HidePasswords(%q, %q)\n got %q\nwant %q", c.name, c.value, got, c.want)
		}
		if got := HidePasswords(c.name, c.want); got != c.want {
			t.Errorf("a second pass over %q gives %q", c.want, got)
		}
	}
}

// What signs nobody in is read as it is written.
func TestHidePasswordsLeavesTheRestAlone(t *testing.T) {
	for _, c := range []struct{ name, value string }{
		{"NPM_CONFIG_REGISTRY", "https://npm.example/"},
		{"X", "https://host.example:8443/a@b/c"},
		{"X", "http://nexus:8081/repository/@scope/pkg"},
		{"X", "http://localhost:8080/users/ada@client.example"},
		{"X", "https://host.example/users/@ada"},
		{"X", "https://git@git.example/a.git"},
		{"X", "https://ada@git.example/a.git"},
		{"X", "https://x-access-token@git.example/a.git"},
		{"X", "ssh://git@git.example/a.git"},
		{"X", "postgres://reporting_reader@db.example/app"},
		{"X", "git@git.example:client/app.git"},
		{"X", "ada@example.com"},
		{"X", "https://f.example/a?page=2&sort=key&monkey=1&keyword=x"},
		{"X", "https://hooks.example/services/T0AB/x7Kd93kfQ2mZ81hs"},
		{"X", "postgres://app:${env.DB_PASSWORD}@db.example/app"},
		{"BUNDLE_PATH", "vendor:bundle"},
		{"BUNDLE_BUILD__SOME__GEM", "--with-x=a:b"},
		{"BUNDLE_LOCAL__SOME__GEM", "/home/ada/gem"},
		{"PATH", "/usr/bin:/bin"},
		{"IMAGE", "registry.example/app@sha256:0123456789abcdef"},
		{"X", ""},
	} {
		if got := HidePasswords(c.name, c.value); got != c.value {
			t.Errorf("HidePasswords(%q, %q) = %q, want it as it is", c.name, c.value, got)
		}
	}
}

func TestHideInText(t *testing.T) {
	const m = Mask
	for in, want := range map[string]string{
		`cannot reach "postgres://app:s3cret@db.example/app": refused`: `cannot reach "postgres://app:` + m + `@db.example/app": refused`,
		"A=1 BUNDLE_GEMS__A__COM=ada:s3cret B=2":                       "A=1 BUNDLE_GEMS__A__COM=ada:" + m + " B=2",
		"\x1b[2mhttps://ada:s3cret@a.example\x1b[0m":                   "\x1b[2mhttps://ada:" + m + "@a.example\x1b[0m",
		"run `coswitch use shop` to move ada@example.com":              "run `coswitch use shop` to move ada@example.com",
	} {
		if got := HideInText(in); got != want {
			t.Errorf("HideInText(%q) = %q, want %q", in, got, want)
		}
	}
}

// A screen cuts a long value short after its password was hidden: what is left of the mask stays as it is,
// or the line grows past the width it was cut to.
func TestHideInTextLeavesACutMaskAsItIs(t *testing.T) {
	for _, cut := range []string{
		"https://files.example/a.csv?X-Amz-Signature=•…",
		"https://files.example/a.csv?X-Amz-Signature=…",
		"https://f.example/a?token=" + Mask + "&sig=••…",
		"https://ada:••…",
		"BUNDLE_GEMS__A__COM=ada:•••…",
	} {
		if got := HideInText(cut); got != cut {
			t.Errorf("HideInText(%q) = %q", cut, got)
		}
	}
}

// A variable named like a secret is shown as an address only when nothing else in it could be a key.
func TestShownAddress(t *testing.T) {
	for _, c := range []struct {
		name, value, want string
	}{
		{"PIP_TOKENONLY_URL", "https://glpat-x7Kd93kfQ2mZ@pypi.example/simple", "https://" + Mask + "@pypi.example/simple"},
		{"SECRET_DATABASE_URL", "postgres://app:s3cret@db.example/app", "postgres://" + Mask + "@db.example/app"},
		{"API_TOKEN", "https://ada:s3cret@a.example/", ""},                      // not named an address
		{"TOKEN_URL", "https://auth.example/oauth/token", ""},                   // signs nobody in
		{"SECRET_HOOK_URL", "https://ada:s3cret@a.example/x", ""},               // a webhook
		{"SECRET_URL", "https://ada:s3cret@a.example/x7Kd93kfQ2mZ81hsAbc", ""},  // the path reads as a key
		{"SECRET_URL", "https://ada:s3cret@a.example/,https://b.example/x", ""}, // a list
		{"SECRET_URL", "s3cret", ""},                                                              // no address
		{"SECRET_URL", "https://a.example/?sig=abc", ""},                                          // signs nobody in
		{"SECRET_URL", "https://ada:s3cret@a.example/?next=https://b.example/", ""},               // two addresses
		{"SECRET_URL", "prefix https://ada:s3cret@a.example/", ""},                                // more than an address
		{"PRIVATE_KEY_URL", "https://deploy@git.example/a", "https://" + Mask + "@git.example/a"}, // whoever stands alone is hidden
		// A second @ can be the rest of a password typed unencoded.
		{"SECRET_URL", "https://ada:s3@bob/cret@a.example/x", ""},
		{"SECRET_DATABASE_URL", "postgres://app:s3@cr.et/word@db.example/app", ""},
		// The user's place can be the token's.
		{"PIP_TOKEN_URL", "https://x7Kd-93kf-Q2mZ:x-oauth-basic@pypi.example/simple", "https://" + Mask + "@pypi.example/simple"},
		// What follows the host may be the key: a known token, a UUID, a long or mixed run.
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/feed/glpat-x7Kd93", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/feed/glpat-abcdefghij", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/feed/glpat%2Dx7Kd93", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/feed/3f2b9c1e-8a47-4d6b-9f10-2c5e7a1b4d90", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/QwErTyUiOpAsDfGhJk/feed", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/x7Kd-93kf-Q2mZ", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/a?id=3f2b9c1e-8a47-4d6b-9f10-2c5e7a1b4d90", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/a#glpat-x7Kd93", ""},
		{"FEED_TOKEN_URL", "https://ada:s3cret@a.example/api/v4/projects/12345/packages/pypi-internal/simple?x=1",
			"https://" + Mask + "@a.example/api/v4/projects/12345/packages/pypi-internal/simple?x=1"},
		{"SECRET_URL", "https://ada:s3cret@a.example/x?sig=abc", "https://" + Mask + "@a.example/x?sig=" + Mask},
	} {
		got, ok := ShownAddress(c.name, c.value)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("ShownAddress(%q, %q) = %q, %v, want %q", c.name, c.value, got, ok, c.want)
		}
	}
}

// A query is read as its parameters: whatever stands before them, inside them or after them.
func TestHidePasswordsReadsAQueryByItsParameters(t *testing.T) {
	const m = Mask
	for _, c := range []struct{ value, want string }{
		{"https://f.example/a?download&token=s3cret", "https://f.example/a?download&token=" + m},
		{"https://f.example/a?download&x=1&sig=s3cret&raw", "https://f.example/a?download&x=1&sig=" + m + "&raw"},
		{"https://f.example/a?token=https://id.example/s3cret&x=1", "https://f.example/a?token=" + m + "&x=1"},
		{"https://f.example/a?next=https://ada:s3cret@b.example/?sig=s4cret&x=1", "https://f.example/a?next=https://ada:" + m + "@b.example/?sig=" + m + "&x=1"},
		{"https://f.example/a?token=s3cret#section-2", "https://f.example/a?token=" + m + "#section-2"},
		{"https://f.example/cb#access_token=s3cret&state=1", "https://f.example/cb#access_token=" + m + "&state=1"},
		{"https://f.example/#/reset?token=s3cret", "https://f.example/#/reset?token=" + m},
		{"https://f.example/a?token=abc;def", "https://f.example/a?token=" + m},
		{"https://f.example/a?x=1;token=s3cret", "https://f.example/a?x=1;token=" + m},
		{"jdbc:sqlserver://db.example;password=s3cret;database=app", "jdbc:sqlserver://db.example;password=" + m + ";database=app"},
		// A password keeps the characters that would start another parameter elsewhere.
		{"jdbc:sqlserver://db.example;password=Ab#c?d&e;database=app", "jdbc:sqlserver://db.example;password=" + m + ";database=app"},
		{"https://f.example/a?password=ab;cd=ef&x=1", "https://f.example/a?password=" + m + "&x=1"},
		{"https://f.example/a;jsessionid=x?token=s3cret", "https://f.example/a;jsessionid=x?token=" + m},
		// An address written encoded inside another is hidden whole when it signs in.
		{"https://f.example/a?next=https%3A%2F%2Fada%3As3cret%40b.example%2F&x=1", "https://f.example/a?next=" + m + "&x=1"},
		{"https://f.example/a?next=https%3A%2F%2Fb.example%2F&x=1", "https://f.example/a?next=https%3A%2F%2Fb.example%2F&x=1"},
	} {
		if got := HidePasswords("X", c.value); got != c.want {
			t.Errorf("HidePasswords(%q)\n got %q\nwant %q", c.value, got, c.want)
		}
	}
}

// A password is hidden whatever it is made of, and a token is known however it is encoded.
func TestHidePasswordsWhateverThePasswordIsMadeOf(t *testing.T) {
	const m = Mask
	for _, c := range []struct{ name, value, want string }{
		{"X", "https://ada:" + m + "hunter2@a.example/", "https://ada:" + m + "@a.example/"},
		{"X", "https://a.example/?token=" + m + "hunter2", "https://a.example/?token=" + m},
		{"BUNDLE_A__EXAMPLE", "ada:" + m + "hunter2", "ada:" + m},
		{"X", "ssh://ghp%5Fabc123@git.example/a", "ssh://" + m + "@git.example/a"},
		{"X", "postgres://glpat%2Dx7Kd93:x@db.example/a", "postgres://" + m + ":" + m + "@db.example/a"},
		{"BUNDLE_LOCALHOST", "ada:s3cret", "ada:" + m},
		{"BUNDLE_NEXUS", "ada:s3cret", "ada:" + m},
		{"BUNDLE_NEXUS", "ghp_abc123", m},
	} {
		if got := HidePasswords(c.name, c.value); got != c.want {
			t.Errorf("HidePasswords(%q, %q)\n got %q\nwant %q", c.name, c.value, got, c.want)
		}
	}
}

// An address that reads as one is taken at its word: an @ in its path or query signs nobody in.
func TestHidePasswordsRespectsWhereAnAuthorityEnds(t *testing.T) {
	const m = Mask
	for _, c := range []struct{ name, value, want string }{
		{"X", "http://intranet:8080/users/ada@example.net", "http://intranet:8080/users/ada@example.net"},
		{"X", "https://ada:s3cret@nexus:8081/users/ada@example.net", "https://ada:" + m + "@nexus:8081/users/ada@example.net"},
		{"X", "https://ada:s3cret@intranet/users/ada@example.net", "https://ada:" + m + "@intranet/users/ada@example.net"},
		{"X", "postgres://db:5432/app?user=ada@example.net", "postgres://db:5432/app?user=ada@example.net"},
		{"X", "redis://:s3cret@cache/0?to=ada@example.net", "redis://:" + m + "@cache/0?to=ada@example.net"},
		{"BUNDLE_WITHOUT", "development:test", "development:test"},
		{"BUNDLE_WITH", "a:b", "a:b"},
		{"BUNDLE_PATH", "vendor/bundle", "vendor/bundle"},
		{"BUNDLE_JOBS", "4", "4"},
	} {
		if got := HidePasswords(c.name, c.value); got != c.want {
			t.Errorf("HidePasswords(%q, %q)\n got %q\nwant %q", c.name, c.value, got, c.want)
		}
	}
}

// A message is filtered after its values were: what is hidden stays, with what stands around it.
func TestHideInTextKeepsWhatStandsAroundAnAddress(t *testing.T) {
	const m = Mask
	for in, want := range map[string]string{
		"(was https://f.example/?token=" + m + ")":                "(was https://f.example/?token=" + m + ")",
		"see https://f.example/?token=" + m + ".":                 "see https://f.example/?token=" + m + ".",
		`"value": "https://f.example/?token=` + m + `\u0026x=1",`: `"value": "https://f.example/?token=` + m + `\u0026x=1",`,
		`"value": "https://f.example/?token=abc\u0026x=1"`:        `"value": "https://f.example/?token=` + m + `\u0026x=1"`,
		"see 'https://f.example/?token=abc'.":                     "see 'https://f.example/?token=" + m + "'.",
		"not key=value: 'postgres://u:ab'cd@db.example/app'":      "not key=value: 'postgres://u:" + m + "@db.example/app'",
		"was BUNDLE_A__EXAMPLE=ada:" + m + ")":                    "was BUNDLE_A__EXAMPLE=ada:" + m + ")",
	} {
		if got := HideInText(in); got != want {
			t.Errorf("HideInText(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

// A GitHub token signs in with x-oauth-basic where the password goes: the token is the user.
func TestHidePasswordsHidesATokenSentWithXOAuthBasic(t *testing.T) {
	got := HidePasswords("REPO", "https://x7Kd-93kf-Q2mZ:x-oauth-basic@git.example/a.git")
	if want := "https://" + Mask + ":" + Mask + "@git.example/a.git"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// While a value is typed, nothing says yet that what follows the user's colon is a password: it is taken
// for one as soon as it cannot be a port.
func TestHideTyped(t *testing.T) {
	for _, c := range []struct{ name, typed, want string }{
		{"X", "https://ada:Tr0ub", "https://ada:" + Mask},
		{"X", "postgres://app:s", "postgres://app:" + Mask},
		{"X", "redis://:red", "redis://:" + Mask},
		{"X", "https://a.example,https://ada:Tr0ub", "https://a.example,https://ada:" + Mask},
		{"X", "https://glpat-x7Kd93kfQ2mZ", "https://" + Mask},
		{"X", "https://host:8443", "https://host:8443"},
		{"X", "https://host:8443/v2:beta", "https://host:8443/v2:beta"},
		{"X", "http://[::1]:80", "http://[::1]:80"},
		{"X", "https://host:${PORT}", "https://host:${PORT}"},
		{"X", "https://pypi.client-a.example", "https://pypi.client-a.example"},
		{"env.BUNDLE_LOCALHOST", "ada:Gem2pass", "ada:" + Mask},
		{"env.SLACK_WEBHOOK_URL", "https://hooks.example/services/T0", "https://hooks.example/" + Mask},
		// A password typed as it is may hold what would end a host: it stays hidden whatever follows.
		{"X", "postgres://app:Zq9#pw", "postgres://app:" + Mask},
		{"X", "https://ada:Tr0/ub", "https://ada:" + Mask},
		{"X", "https://ada:Tr0?ub", "https://ada:" + Mask},
		{"X", "https://ada:se,cret", "https://ada:" + Mask},
		{"X", "https://ada:se cret", "https://ada:" + Mask},
		{"X", "https://ada:se;cret", "https://ada:" + Mask},
		{"X", "redis://:#abc", "redis://:" + Mask},
		{"X", "redis://:/abc", "redis://:" + Mask},
		// No port is longer than five digits.
		{"X", "https://ada:123456", "https://ada:" + Mask},
		{"X", "https://host:12345", "https://host:12345"},
		{"X", "mongodb://h1.example:27017,h2.example:27017/db", "mongodb://h1.example:27017,h2.example:27017/db"},
		// A ; can stand in a sign-in as in SMB's, so it ends neither a host nor a port.
		{"X", "smb://WORKGROUP;ada:Zq9pw", "smb://WORKGROUP;ada:" + Mask},
		{"X", "postgres://app:12;Zq9pw", "postgres://app:" + Mask},
		{"X", "https://glpat-x7Kd93kfQ2mZ;", "https://" + Mask},
		{"X", "jdbc:sqlserver://db.example:1433;databaseName=x", "jdbc:sqlserver://db.example:" + Mask},
		{"X", "https://a.example:443,https://b.example", "https://a.example:443,https://b.example"},
		{"X", "https://a.example,b.example", "https://a.example,b.example"},
		{"X", "https://a.example/x:y", "https://a.example/x:y"},
		{"X", "https://a.example?at=10:30am", "https://a.example?at=10:30am"},
		{"X", "https://host:${PORT}/x", "https://host:${PORT}/x"},
	} {
		if got := HideTyped(c.name, c.typed); got != c.want {
			t.Errorf("HideTyped(%q, %q) = %q, want %q", c.name, c.typed, got, c.want)
		}
	}
}
