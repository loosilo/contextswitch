package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// A key the context sets beside its profile sends aws elsewhere as much as one exported by hand.
func TestAVariableTheContextSetsItselfOutranksTheProfile(t *testing.T) {
	w := newHereWorld(t)
	w.a.cfg.Set("checkout-staging", "env.AWS_BEARER_TOKEN_BEDROCK", "made-up-token")
	if err := w.a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	w.a.cfg = nil
	if err := w.a.load(); err != nil {
		t.Fatal(err)
	}
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	l := lane(t, w.a.hereTerminal().Lanes, "AWS")
	if l.Check || !slices.Equal(l.Outranked, []string{"AWS_BEARER_TOKEN_BEDROCK"}) || l.Fix != "" || !slices.Equal(l.Unset, l.Outranked) {
		t.Errorf("as switched: AWS = %+v", l)
	}

	w.env["AWS_PROFILE"] = "payments-prod/ReadOnly"
	l = lane(t, w.a.hereTerminal().Lanes, "AWS")
	// reset sets the context's token again, so it still has to be unset after it
	if l.Fix != "coswitch reset" || !slices.Equal(l.Unset, []string{"AWS_BEARER_TOKEN_BEDROCK"}) {
		t.Errorf("profile changed too: AWS = %+v", l)
	}
	out := w.a.stderr.(interface{ String() string })
	if err := w.a.showTerminal(false, false); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "To fix: coswitch reset\n  To fix: unset AWS_BEARER_TOKEN_BEDROCK\n") ||
		!strings.Contains(got, "  checkout-staging sets AWS_BEARER_TOKEN_BEDROCK; to stop that:\n    coswitch edit checkout-staging\n") ||
		strings.Contains(got, "made-up-token") {
		t.Errorf("show:\n%s", got)
	}
}

func TestShowJSONNamesWhatOutranksTheProfile(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	out := w.a.stdout.(interface {
		String() string
		Reset()
	})
	if err := w.a.showTerminal(true, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "outranked") {
		t.Errorf("nothing exported:\n%s", out.String())
	}
	out.Reset()
	w.env["AWS_SESSION_TOKEN"] = "made-up-token"
	if err := w.a.showTerminal(true, false); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, `"outranked": [
    "AWS_SESSION_TOKEN"
  ]`) || strings.Contains(got, "made-up-token") {
		t.Errorf("exported:\n%s", got)
	}
}
