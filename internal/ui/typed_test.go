package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The prompt of coswitch set knows which setting it asks for, and draws what is typed by that name.
func TestTheSetPromptDrawsNoPasswordAsItIsTyped(t *testing.T) {
	for _, c := range []struct{ name, typed, secret string }{
		{"env.BUNDLE_LOCALHOST", "ada:Gem2pass", "Ge"},
		{"env.SLACK_WEBHOOK_URL", "https://hooks.example/services/T0Zq9", "Zq"},
		{"env.DATABASE_URL", "postgres://app:Zq9pw@db.example/app", "Zq"},
		{"env.PIP_INDEX_URL", "https://ada:9Zq@pypi.example/simple", "Zq"},
		{"env.DATABASE_URL", "postgres://app:Zq9#pw/a?b,c d@db.example/app", "Zq"},
		{"env.SHARE_URL", "smb://WORKGROUP;ada:Zq9pw@files.example/plans", "Zq"},
		{"env.DATABASE_URL", "postgres://app:12;Zq9pw@db.example/app", "Zq"},
	} {
		m := &picker{name: c.name, custom: true}
		for i := range len(c.typed) + 1 {
			m.filter = c.typed[:i]
			m.refilter()
			if got := ansi.Strip(m.render()); strings.Contains(got, c.secret) {
				t.Errorf("%s, typed %q:\n%s", c.name, m.filter, got)
				break
			}
		}
	}
}

// With its NAME= in front the form hides such a value whole. Pasted alone, before a name, nothing said what
// it was.
func TestTheFormDrawsNoPasswordBeforeItsAt(t *testing.T) {
	for typed, drawn := range map[string]string{"DATABASE_URL=https://ada:zqwerty": "DATABASE_URL=••••", "https://ada:zqwerty": "https://ada:••••••"} {
		m := newEditor(EditDraft{Name: "local"}, nil)
		m.mode, m.input, m.width = "variable", typed, 100
		if got := ansi.Strip(m.View().Content); strings.Contains(got, "zqw") || !strings.Contains(got, drawn) {
			t.Errorf("typed %q:\n%s", typed, got)
		}
	}
}

// A token typed by hand before its @ looks like the start of a host: nothing after :// is drawn while an @
// may still come, so no character appears first and hides later.
func TestTheFormDrawsNothingOfATokenTypedBeforeItsAt(t *testing.T) {
	const address = "https://ghp_aB3x9QmZ7rT2vK8nLp4sW6yD1fG5hJ0cE3uX@host.example"
	for _, typed := range []string{address, "SITE=" + address} {
		m := newEditor(EditDraft{Name: "local"}, nil)
		m.mode, m.width = "variable", 100
		for i := range len(typed) + 1 {
			m.input = typed[:i]
			if got := ansi.Strip(m.View().Content); strings.Contains(got, "://g") {
				t.Errorf("typed %q:\n%s", m.input, got)
				break
			}
		}
	}
}

// An ordinary address is dots only while it could still turn out a sign-in.
func TestTheFormShowsAnOrdinaryAddressOnceItIsEntered(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, nil)
	m.mode, m.width, m.input = "variable", 100, "SITE=https://db.example"
	editKeys(m, "enter")
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "https://db.example") {
		t.Errorf("after Enter:\n%s", got)
	}
}

func TestOpenSignIn(t *testing.T) {
	for value, open := range map[string]string{
		"https://":                         "",
		"https://db":                       "db",
		"https://db.example":               "db.example",
		"https://db.example:8443":          "db.example:8443",
		"https://db.example/path":          "",
		"https://db.example:8443/a":        "",
		"https://db.example:${PORT}/a":     "",
		"https://[::1]:80/a":               "",
		"file:///home/ada":                 "",
		"https://ada:Tr0/ub":               "ada:Tr0/ub",
		"https://a.example/x,https://ghp_": "ghp_",
		"https://git@host.example/a":       "git@host.example/a",
		"APP_MODE":                         "",
	} {
		want := -1
		if open != "" {
			want = len(value) - len(open)
		}
		if got := OpenSignIn(value); got != want {
			t.Errorf("OpenSignIn(%q) = %d, want %d", value, got, want)
		}
	}
}
