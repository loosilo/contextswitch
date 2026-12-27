package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestClipAgainstKeepsWhereTwoValuesPart(t *testing.T) {
	long := strings.Repeat("shared-", 8)
	for _, c := range []struct {
		name, a, b   string
		n            int
		wantA, wantB string
	}{
		{"a word in the middle", long + ".live." + long, long + ".staging." + long, 40, ".live.", ".staging."},
		{"one word inside the other", long + ".prod." + long, long + ".preprod." + long, 30, ".prod.", ".preprod."},
		{"one value inside the other", "/srv/" + long, "/srv/" + long + "/live", 30, "shared-", "/live"},
		{"the very start", "live-" + long, "test-" + long, 30, "live-", "test-"},
		{"the very end", long + "/live", long + "/test", 30, "/live", "/test"},
		{"behind a hidden password", "app:••••••@" + long + "live" + long, "app:••••••@" + long + "test" + long, 24, "live", "test"},
		{"an address keeps its scheme", "postgres://app@db.bakery.example.org/orders_bakery", "postgres://app@db.butcher.example.org/orders_butcher", 48, "postgres://…", "postgres://…"},
		{"wide characters", strings.Repeat("店", 20) + "/本番/" + strings.Repeat("店", 20), strings.Repeat("店", 20) + "/試験/" + strings.Repeat("店", 20), 30, "/本番/", "/試験/"},
		{"a word too long to fit", long + strings.Repeat("x", 40) + "A" + long, long + strings.Repeat("x", 40) + "B" + long, 30, "xA", "xB"},
		{"a difference too long to fit", "db/first" + long + "/shop", "db/other" + long + "x/shop", 30, "db/first", "db/other"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, side := range []struct{ s, other, want string }{{c.a, c.b, c.wantA}, {c.b, c.a, c.wantB}} {
				got := ClipAgainst(side.s, side.other, c.n)
				if !strings.Contains(got, side.want) {
					t.Errorf("ClipAgainst(%q, %q, %d) = %q, without %q", side.s, side.other, c.n, got, side.want)
				}
				if w := ansi.StringWidth(got); w > c.n {
					t.Errorf("%q is %d cells wide, more than %d", got, w, c.n)
				}
			}
		})
	}
}

// Every width down to none: the line is never longer than the room for it.
func TestClipAgainstNeverWiderThanItsRoom(t *testing.T) {
	values := []string{"", "a", "ab", "/srv/live/app", "/srv/staging/app", "店店店/本番", "x店店店/試験店", "e\u0301e\u0301e/a", "ee\u0300e/a", "db://u@店店店店店店/live", "db://u@店店店店店店/test", "👩‍👩‍👧/👨‍👨‍👦/x", strings.Repeat("a", 30), strings.Repeat("a", 31)}
	for _, s := range values {
		for _, other := range values {
			for n := range 40 {
				if got := ClipAgainst(s, other, n); ansi.StringWidth(got) > n {
					t.Errorf("ClipAgainst(%q, %q, %d) = %q, %d cells", s, other, n, got, ansi.StringWidth(got))
				}
			}
		}
	}
}
