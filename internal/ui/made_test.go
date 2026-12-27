package ui

import (
	"strings"
	"testing"
)

// A line made with a password is drawn as typed and kept without a question. One with a password written
// out, or what may be one, stays hidden and is asked about, a ${...} beside it or not.
func TestAFormLineIsShownOnlyWhenItHoldsNoSecretOfItsOwn(t *testing.T) {
	for _, tt := range []struct {
		value string
		line  bool
	}{
		{"postgres://u:${DB_PASSWORD}@h/x", true},
		{"postgres://${DB_USER}:${secrets.DB_PASSWORD}@${env.DB_HOST}/x", true},
		{"${DB_PASSWORD}", true},
		{"postgres://u:hunter2@${DB_HOST}/x", false},
		{"postgres://u:pre${DB_PASSWORD}@h/x", false},
		{"postgres://u:${DB_PASSWORD}@h/x?password=hunter2", false},
		{"postgres://u:${DB_PASSWORD}@h/x?key=kX8fQ2mZ7pLr9TvB3nWd", false},
		{"postgres://u:${DB_PASSWORD}hunter2", false}, // the @ is not typed yet, or never comes
		{"postgres://u:hunter2${DB_PASSWORD}", false},
		{"Server=h;Password=${DB_PASSWORD}", false},
		{"postgres://u:pa$word@${DB_HOST}/x", false},
		{"postgres://u:$${DB_PASSWORD}@h/x", false}, // $${ is the letters ${, not a reference
	} {
		m := newEditor(EditDraft{Name: "stg"}, nil)
		editKeys(m, "enter", "NEW_URL="+tt.value)
		drawn := strings.Contains(m.View().Content, tt.value)
		editKeys(m, "enter")
		staged := m.draft.Changes["env.NEW_URL"] == tt.value
		switch {
		case tt.line && (!drawn || !staged || m.mode != ""):
			t.Errorf("%s: drawn %v, staged as the line %v, mode %q", tt.value, drawn, staged, m.mode)
		case !tt.line && (drawn || staged || m.mode != "secret"):
			t.Errorf("%s: drawn %v, staged as plain text %v, mode %q", tt.value, drawn, staged, m.mode)
		}
	}
}
