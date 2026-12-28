package hold

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestMessage(t *testing.T) {
	m := Message{
		Names: []string{"yoga"}, On: "bikes",
		Title: "The commit would be from:",
		Rows:  []Row{{Name: "yoga", Value: "noor@yoga.example"}},
		Now:   "noor@bikes.example",
	}
	want := `
  Not run yet. This folder belongs to yoga, but this terminal is on bikes.

  The commit would be from:
    1    noor@yoga.example    switch to yoga, then run it
    r    noor@bikes.example   run it without switching
    esc  don't run it
`
	if got := m.Text(80, false); got != want {
		t.Errorf("got:\n%s", got)
	}
}

func TestMessageForProductionTheFirstTime(t *testing.T) {
	m := Message{
		Names: []string{"shop-test", "shop-live"}, On: "bikes", OnProduction: true,
		Title: "DATABASE_URL would be:",
		Rows:  []Row{{Name: "shop-test", Value: "postgres://localhost/shop"}, {Name: "shop-live", Value: "postgres://db.shop.example/shop", Production: true}},
		Now:   "not set",
		Also:  []string{"API_URL", "kubectl", "aws"},
		First: true,
	}
	want := `
  Not run yet. This folder belongs to shop-test and shop-live, but this terminal
  is on bikes, which is production.

  DATABASE_URL would be:
    1    postgres://localhost/shop
         switch to shop-test, then run it
    2    postgres://db.shop.example/shop
         switch to shop-live, then run it  production, asks why first
    r    not set
         run it without switching  production
    esc  don't run it

  Switching also changes API_URL, kubectl and aws.

  coswitch asks this when a terminal and its folder disagree. To stop it asking:
  coswitch hold off
`
	if got := m.Text(80, false); got != want {
		t.Errorf("got:\n%s", got)
	}
}

func TestMessageHeads(t *testing.T) {
	past := func(n, of int) *Past { return &Past{Address: "noor@yoga.example", Count: n, Of: of} }
	for _, c := range []struct {
		m    Message
		want string
	}{
		{Message{Names: []string{"a"}}, "Not run yet. This folder belongs to a, but this terminal has not been switched."},
		{Message{Names: []string{"a", "b", "c", "d", "e"}}, "Not run yet. This folder belongs to a, b, c and 2 more, but this terminal has not been switched."},
		{Message{Names: []string{"yoga"}, Past: past(6, 7)}, "Not run yet. 6 of the last 7 commits here are from noor@yoga.example, the address of yoga."},
		{Message{Names: []string{"yoga"}, Past: past(7, 7)}, "Not run yet. The last 7 commits here are from noor@yoga.example, the address of yoga."},
		{Message{Names: []string{"yoga"}, Past: past(1, 1)}, "Not run yet. The last commit here is from noor@yoga.example, the address of yoga."},
		{Message{Names: []string{"yoga"}, Past: past(1, 2)}, "Not run yet. 1 of the last 2 commits here is from noor@yoga.example, the address of yoga."},
	} {
		if got := c.m.head(plain); got != c.want {
			t.Errorf("%q\nwant %q", got, c.want)
		}
	}
}

// No width makes a line wider than the terminal, a value keeps its end, and only bold and red are used.
func TestMessageFits(t *testing.T) {
	long := "postgres://app:••••••@a-very-long-database-host-name.eu-central-1.rds.amazonaws.example:5432/shop-production"
	m := Message{
		Names: []string{"shop-test", "shop-live"}, On: "bikes",
		Title: "DATABASE_URL would be:",
		Rows:  []Row{{Name: "shop-test", Value: "not set"}, {Name: "shop-live", Value: long, Production: true}},
		Now:   "not set", Also: []string{"API_URL"}, First: true,
	}
	for width := 40; width <= 130; width++ {
		got := m.Text(width, true)
		for _, line := range strings.Split(got, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("width %d: %d wide: %q", width, ansi.StringWidth(line), line)
			}
		}
		if !strings.Contains(ansi.Strip(got), "shop-production") {
			t.Fatalf("width %d: the value lost its end:\n%s", width, got)
		}
		left := got
		for _, code := range []string{"\x1b[1m", "\x1b[1;31m", "\x1b[0m"} {
			left = strings.ReplaceAll(left, code, "")
		}
		if strings.Contains(left, "\x1b") {
			t.Fatalf("width %d: more than bold and red: %q", width, got)
		}
		if strings.Contains(m.Text(width, false), "\x1b") {
			t.Fatalf("width %d: color without color", width)
		}
	}
}

// The command that stops the asking is one to be copied: it is never cut in two.
func TestMessageKeepsTheCommandWhole(t *testing.T) {
	m := Message{Names: []string{"a"}, Title: "X would be:", Now: "x", First: true}
	for width := 30; width <= 100; width++ {
		if got := m.Text(width, false); !strings.Contains(got, "coswitch hold off") {
			t.Fatalf("width %d:\n%s", width, got)
		}
	}
}

// With commits alone, the question ends by saying how to stop and how to have more held. In 80 columns the
// second command stands on a line of its own; narrower, it wraps between its words and neither is cut.
func TestMessageSaysHowToStopAndHowToHoldMore(t *testing.T) {
	m := Message{Names: []string{"a"}, Title: "X would be:", Now: "x", First: true, CommitsOnly: true}
	for width, line := range map[int]string{
		80:  "\n  To stop this for good: coswitch hold off. To hold deploys and scripts too:\n  coswitch hold on.\n",
		100: "\n  To stop this for good: coswitch hold off. To hold deploys and scripts too: coswitch hold on.\n",
	} {
		if got := m.Text(width, false); !strings.HasSuffix(got, line) {
			t.Errorf("width %d:\n%s", width, got)
		}
	}
	for width := 30; width < 80; width++ {
		got := m.Text(width, false)
		if !strings.Contains(got, "coswitch hold off") || !strings.Contains(got, "coswitch hold on") {
			t.Fatalf("width %d cut a command:\n%s", width, got)
		}
	}
}

// What a value holds cannot draw on the terminal.
func TestMessageDrawsNoEscapes(t *testing.T) {
	m := Message{Names: []string{"a\x1b[2J"}, Title: "X would be:", Rows: []Row{{Name: "a", Value: "one\ntwo\x1b]0;x\a"}}, Now: "\rnow"}
	got := m.Text(80, false)
	if strings.ContainsAny(got, "\x1b\r\a") || !strings.Contains(got, "one two") {
		t.Errorf("%q", got)
	}
}
