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
