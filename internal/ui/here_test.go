package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// hereFixture is a terminal on checkout-staging, with a production context among the recent ones.
type hereFixture struct{ putback bool }

func (f hereFixture) Terminal() HereTerminal {
	return HereTerminal{Name: "checkout-staging", Putback: f.putback, Lanes: []HereLane{
		{Label: "AWS", Value: "payments-staging", Role: "Developer", Check: true, Note: "7h41m left"},
		{Label: "kubectl", Value: "payments-staging", Check: true},
		{Label: "namespace", Value: "checkout", Check: true},
		{Label: "APP_ENV", Value: "staging", Check: true},
		{Label: "folder", Value: "~/code/checkout", Check: true},
	}}
}

var hereContexts = []HereContext{
	{Name: "checkout-prod", Number: 1, Production: true, Search: "payments-prod ReadOnly"},
	{Name: "ledger", Number: 2, Search: "ledger-dev Developer"},
	{Name: "local", Number: 3},
	{Name: "data-lake-dev"},
}

func (hereFixture) Contexts() (recent, all []HereContext, numbersUnavailable bool) {
	all = append([]HereContext{}, hereContexts...)
	all = append(all, HereContext{Name: "billing-prod", Production: true}, HereContext{Name: "zeta"})
	return hereContexts[:3], all, false
}

func (hereFixture) Keep(int) {}

func (hereFixture) Bring(name string) HereTerminal {
	switch name {
	case "checkout-prod", "billing-prod":
		return HereTerminal{Name: name, Production: true, Lanes: []HereLane{
			{Label: "AWS", Value: "payments-prod", Role: "ReadOnly", Was: "payments-staging  Developer"},
			{Label: "namespace", Value: "checkout"},
		}}
	case "ledger":
		return HereTerminal{Name: name, Lanes: []HereLane{
			{Label: "AWS", Value: "ledger-dev", Role: "Developer", Was: "payments-staging  Developer", Note: "signs in first"},
			{Label: "kubectl", Value: "ledger-dev", Was: "payments-staging"},
			{Label: "namespace", Value: "jobs", Was: "checkout"},
			{Label: "APP_ENV"},
		}}
	}
	return HereTerminal{Name: name, Lanes: []HereLane{{Label: "folder", Value: "~/code/" + name}}}
}

// The lanes of a terminal that has nothing to switch them to: no choices, no name taken.
func (hereFixture) Lanes() []HereLane                          { return nil }
func (hereFixture) Import() string                             { return "" }
func (hereFixture) LaneChoices(string) []HereContext           { return nil }
func (hereFixture) Typed(string, string) (HereContext, bool)   { return HereContext{}, false }
func (hereFixture) BringLane(string, HereContext) HereTerminal { return HereTerminal{} }
func (hereFixture) CheckName(string) string                    { return "" }

func key(m *here, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		default:
			msg = tea.KeyPressMsg{Text: k, Code: []rune(k)[0]}
		}
		m.Update(msg)
	}
}

func newTestHere(width int, data HereData) *here {
	m := newHere(data, "")
	m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
	return m
}

// screen is what the person reads: the lines without colour codes.
func screen(m *here) string { return ansi.Strip(m.View().Content) }

func TestANumberKeySwitchesToAnOrdinaryContext(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "2")
	if m.result != (HereResult{Action: "use", Context: "ledger"}) {
		t.Fatalf("result = %+v", m.result)
	}
}

// movedNumber is a screen whose key 2 belonged to another context.
type movedNumber struct {
	hereFixture
	kept *[]int
}

func (d movedNumber) Contexts() (recent, all []HereContext, numbersUnavailable bool) {
	recent, all, _ = d.hereFixture.Contexts()
	all[1].Was = "books"
	return recent, all, false
}

func (d movedNumber) Keep(number int) { *d.kept = append(*d.kept, number) }

func TestANumberThatWasAnotherContextsSaysSoBeforeItSwitches(t *testing.T) {
	var kept []int
	m := newTestHere(60, movedNumber{kept: &kept})
	key(m, "2")
	if got := screen(m); m.result.Action != "" || !strings.Contains(got, "2 was books. Press 2 again for ledger.") || len(kept) != 0 {
		t.Fatalf("switched, or did not say: %+v\n%s", m.result, got)
	}
	// Another key is not the second press.
	key(m, "?", "esc", "2")
	if m.result.Action != "" {
		t.Fatalf("switched after another key: %+v", m.result)
	}
	key(m, "2")
	if m.result.Action != HereActionUse || m.result.Context != "ledger" || !slices.Equal(kept, []int{2}) {
		t.Fatalf("result = %+v, kept = %v", m.result, kept)
	}
}

// crowded is a moved number on a screen with more to show than it has rows for: many variables and
// long names.
type crowded struct{ movedNumber }

const longName = "allotment-and-orchard-%02d" // 24 cells and more

func (d crowded) Terminal() HereTerminal {
	t := HereTerminal{Name: fmt.Sprintf(longName, 1)}
	for i := range 15 {
		t.Lanes = append(t.Lanes, HereLane{Label: fmt.Sprintf("VARIABLE_%02d", i), Value: "on", Check: true})
	}
	return t
}

func (d crowded) Contexts() (recent, all []HereContext, numbersUnavailable bool) {
	for i := 1; i <= HereNumberKeys; i++ {
		all = append(all, HereContext{Name: fmt.Sprintf(longName, i), Number: i})
	}
	all[1].Was = "books"
	return nil, all, false
}

func TestTheNoteOfAMovedNumberIsDrawnBeforeASecondPressSwitches(t *testing.T) {
	var kept []int
	for _, data := range []HereData{movedNumber{kept: &kept}, crowded{movedNumber{kept: &kept}}} {
		for _, size := range [][2]int{{80, 10}, {80, 12}, {80, 14}, {60, 24}, {80, 24}, {100, 24}, {40, 8}} {
			m := newTestHere(size[0], data)
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			key(m, "2")
			said := strings.Join(strings.Fields(screen(m)), " ")
			if !strings.Contains(said, "2 was books. Press 2 again for ") || m.result.Action != "" {
				t.Errorf("%T at %v: the note is not drawn:\n%s", data, size, screen(m))
			}
			if lines := m.lines(); len(lines) != size[1] || !strings.Contains(ansi.Strip(lines[len(lines)-1]), "find") {
				t.Errorf("%T at %v: %d lines, or the keys are gone:\n%s", data, size, len(lines), screen(m))
			}
			if key(m, "2"); m.result.Action != HereActionUse {
				t.Errorf("%T at %v: the second press did not switch", data, size)
			}
		}
		// Where even the note cannot be drawn, the number goes nowhere.
		kept = nil
		m := newTestHere(30, data)
		m.Update(tea.WindowSizeMsg{Width: 30, Height: 2})
		key(m, "2", "2", "2")
		if m.result.Action != "" || len(kept) != 0 {
			t.Errorf("%T: switched unsaid: %+v", data, m.result)
		}
	}
}

func TestRecentLetterStillAsksBeforeSwitchingToProduction(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "tab")
	if got := screen(m); !strings.Contains(got, "a checkout-prod !") {
		t.Fatalf("recent production context is not marked:\n%s", got)
	}
	key(m, "a")
	if got := screen(m); !strings.Contains(got, "Why are you switching?") || m.result.Action != "" {
		t.Fatalf("recent production context did not ask before switching:\n%s", got)
	}
	key(m, "esc")
	if got := screen(m); !strings.Contains(got, "a checkout-prod !") || m.result.Action != "" {
		t.Fatalf("cancel did not return to recent contexts:\n%s", got)
	}
}

func TestANumberKeyOnProductionOpensItsConfirmInsteadOfSwitching(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "1")
	if m.result.Action != "" {
		t.Fatalf("1 switched: %+v", m.result)
	}
	s := screen(m)
	for _, want := range []string{"checkout-prod", "production", "payments-prod", "was payments-staging", "Why are you switching?"} {
		if !strings.Contains(s, want) {
			t.Errorf("the confirm lacks %q:\n%s", want, s)
		}
	}
	key(m, "enter") // no reason
	if m.result.Action != "" {
		t.Fatalf("enter without a reason switched: %+v", m.result)
	}
	key(m, "d", "r", "i", "l", "l", " ", "1", "q", "enter")
	if m.result != (HereResult{Action: "use", Context: "checkout-prod", Reason: "drill 1q"}) {
		t.Fatalf("result = %+v", m.result)
	}
}

func TestEscapeLeavesTheConfirmAndSwitchesNothing(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "1", "x", "esc")
	if m.result.Action != "" || m.mode != hereMain {
		t.Fatalf("mode %v result %+v", m.mode, m.result)
	}
	key(m, "/", "b", "i", "l", "l", "down", "enter", "esc")
	if m.mode != hereFind || m.query != "bill" {
		t.Fatalf("esc from the reason went to mode %v, query %q; want the find it came from", m.mode, m.query)
	}
}

func TestAReasonGivenWithTheCommandIsOfferedNotAskedAgain(t *testing.T) {
	m := newHere(hereFixture{}, "incident 7")
	key(m, "1", "enter")
	if m.result != (HereResult{Action: "use", Context: "checkout-prod", Reason: "incident 7"}) {
		t.Fatalf("result = %+v", m.result)
	}
}

func TestFindOpensOnTheFirstContextThatIsNotProduction(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "/")
	if m.sel < 0 || m.options[m.found[m.sel]].Production {
		t.Fatalf("find opened with %d selected of %v", m.sel, m.found)
	}
	if got := m.options[m.found[m.sel]].Name; got != "ledger" {
		t.Errorf("selected %q, want ledger: the first context, checkout-prod, is production", got)
	}
}

func TestFilteringNeverLeavesProductionSelected(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "/", "p", "r", "o", "d")
	if len(m.found) != 2 || m.sel != -1 {
		t.Fatalf("prod matched %d, selected %d: both are production, so nothing is selected", len(m.found), m.sel)
	}
	key(m, "enter")
	if m.result.Action != "" || m.mode != hereFind {
		t.Fatalf("enter with nothing selected did %+v in mode %v", m.result, m.mode)
	}
	if s := screen(m); !strings.Contains(s, "↓ choose") {
		t.Errorf("the keys do not say how to choose:\n%s", s)
	}
	key(m, "backspace", "backspace", "backspace", "backspace", "l", "e")
	if m.sel < 0 || m.options[m.found[m.sel]].Production {
		t.Fatalf("le selected %d of %v", m.sel, m.found)
	}
}

func TestProductionIsOnlyChosenOnPurposeAndThenAsksWhy(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "/", "p", "r", "o", "d", "down", "enter")
	if m.result.Action != "" || m.mode != hereWhy || m.picked.Name != "checkout-prod" {
		t.Fatalf("mode %v target %q result %+v", m.mode, m.picked.Name, m.result)
	}
}

func TestLettersOnlyTypeIntoFind(t *testing.T) {
	m := newTestHere(60, hereFixture{putback: true})
	key(m, "/")
	for _, letter := range []string{"q", "e", "r", "d", "+", "/", "1", "2"} {
		key(m, letter)
		if m.result.Action != "" || m.mode != hereFind {
			t.Fatalf("%q in find did %+v, mode %v", letter, m.result, m.mode)
		}
	}
	if m.query != "qerd+/12" {
		t.Errorf("query = %q", m.query)
	}
	if s := screen(m); !strings.Contains(s, "nothing matches") {
		t.Errorf("a query nothing matches says nothing:\n%s", s)
	}
}

func TestEnterShowsWhatItBringsBeforeItIsPressed(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "/")
	s := screen(m)
	for _, want := range []string{"ledger", "ledger-dev  Developer", "signs in first", "was payments-staging  Developer", "was checkout", "was payments-staging", "APP_ENV    not set"} {
		if !strings.Contains(s, want) {
			t.Errorf("find shows ledger's lanes without %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "7h41m") {
		t.Errorf("find still shows the terminal's own lanes:\n%s", s)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if s := screen(m); !strings.Contains(s, "~/code/local") {
		t.Errorf("moving the selection did not show local's lanes:\n%s", s)
	}
}

func TestOldValuesAreDimAndNewOnesAreNot(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	m := newTestHere(60, hereFixture{})
	key(m, "/")
	raw := m.View().Content
	if !strings.Contains(raw, "\x1b[2mwas checkout") {
		t.Errorf("the old namespace is not dim: %q", raw)
	}
	if strings.Contains(raw, "\x1b[2mjobs") {
		t.Errorf("the new namespace is dim: %q", raw)
	}
}

func TestNoLineIsWiderThanTheTerminalAtAnyOrdinaryWidth(t *testing.T) {
	long := hereFixture{}
	for _, width := range []int{40, 60, 80, 120} {
		for _, steps := range [][]string{nil, {"/"}, {"/", "down", "down"}, {"1"}, {"/", "l", "e"}} {
			m := newTestHere(width, long)
			key(m, steps...)
			for _, line := range strings.Split(screen(m), "\n") {
				if w := ansi.StringWidth(line); w > width {
					t.Errorf("width %d, keys %v: a line is %d wide: %q", width, steps, w, line)
				}
			}
		}
	}
}

type longFixture struct{ hereFixture }

func (longFixture) Terminal() HereTerminal {
	return HereTerminal{Name: "a-context-with-a-long-name", Lanes: []HereLane{
		{Label: "AWS", Value: "acme-payments-production-eu-west-1", Role: "AdministratorAccess", Check: true, Note: "from acme-prod  7h41m left"},
		{Label: "kubectl", Value: "arn:aws:eks:eu-west-1:123456789012:cluster/payments-prod", Off: true, Note: "should be arn:aws:eks:eu-west-1:123456789012:cluster/payments"},
		{Label: "AWS_SESSION_EXPIRATION", Value: "2026-12-06T17:30:00Z", Check: true},
	}}
}

func TestLongValuesAreCutNotWrapped(t *testing.T) {
	for _, width := range []int{40, 60, 80} {
		m := newTestHere(width, longFixture{})
		for _, line := range strings.Split(screen(m), "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("width %d: a line is %d wide: %q", width, w, line)
			}
		}
	}
}

func TestAChangedLaneIsAmberAndSaysWhatItShouldBe(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	m := newHere(drifted{}, "")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	s := screen(m)
	if !strings.Contains(s, "kubectl    ledger-dev") || !strings.Contains(s, "should be payments-staging") {
		t.Errorf("the changed lane is not shown with what it should be:\n%s", s)
	}
	if !strings.Contains(m.View().Content, "\x1b[38;5;179mledger-dev") {
		t.Errorf("the changed value is not amber: %q", m.View().Content)
	}
	if !strings.Contains(s, "r put back") {
		t.Errorf("a terminal with a changed lane does not offer r:\n%s", s)
	}
	key(m, "r")
	if m.result.Action != "reset" {
		t.Errorf("r did %+v", m.result)
	}
}

type drifted struct{ hereFixture }

func (drifted) Terminal() HereTerminal {
	t := hereFixture{}.Terminal()
	t.Putback = true
	t.Lanes[1] = HereLane{Label: "kubectl", Value: "ledger-dev", Off: true, Note: "should be payments-staging"}
	return t
}

func TestPutBackIsOnlyOfferedWhenSomethingChanged(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "r")
	if m.result.Action != "" || strings.Contains(screen(m), "put back") {
		t.Errorf("r on an unchanged terminal: %+v\n%s", m.result, screen(m))
	}
}

func TestProductionIsToldInWordsAsWellAsColour(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := newTestHere(60, hereFixture{})
	s := screen(m)
	if !strings.Contains(s, "checkout-prod !") {
		t.Errorf("the recent production context has no mark:\n%s", s)
	}
	key(m, "1")
	if s := screen(m); !strings.Contains(s, "\nproduction") && !strings.Contains(s, "┃  production") {
		t.Errorf("the production bar has no word:\n%s", s)
	}
	if strings.Contains(m.View().Content, "\x1b[") {
		t.Errorf("NO_COLOR left colour codes in the screen: %q", m.View().Content)
	}
}

type empty struct{}

func (empty) Lanes() []HereLane                                              { return nil }
func (empty) Keep(int)                                                       {}
func (empty) Import() string                                                 { return "import from AWS" }
func (empty) Terminal() HereTerminal                                         { return HereTerminal{} }
func (empty) Contexts() (recent, all []HereContext, numbersUnavailable bool) { return nil, nil, false }
func (empty) Bring(string) HereTerminal                                      { return HereTerminal{} }
func (empty) LaneChoices(string) []HereContext                               { return nil }
func (empty) Typed(string, string) (HereContext, bool)                       { return HereContext{}, false }
func (empty) BringLane(string, HereContext) HereTerminal                     { return HereTerminal{} }
func (empty) CheckName(string) string                                        { return "" }

func TestTheHeaderCountsOneContextAsAContext(t *testing.T) {
	m := newHere(oneContextData{}, "")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	header := strings.Split(screen(m), "\n")[0]
	if !strings.Contains(header, "1 context") || strings.Contains(header, "1 contexts") {
		t.Errorf("header with one context = %q, want \"1 context\"", header)
	}
	many := strings.Split(screen(newTestHere(60, hereFixture{})), "\n")[0]
	if !strings.Contains(many, "6 contexts") {
		t.Errorf("header with six contexts = %q, want \"6 contexts\"", many)
	}
}

type oneContextData struct{ hereFixture }

func (oneContextData) Contexts() (recent, all []HereContext, numbersUnavailable bool) {
	return nil, []HereContext{{Name: "checkout-staging", Number: 1}}, false
}

func TestWithNoContextsItSaysWhatAContextIsAndOffersNewAndImport(t *testing.T) {
	m := newHere(empty{}, "")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	s := screen(m)
	for _, want := range []string{"A context is everything a terminal needs", "+ new context", "i import from AWS"} {
		if !strings.Contains(s, want) {
			t.Errorf("the empty screen lacks %q:\n%s", want, s)
		}
	}
	key(m, "/")
	if m.mode != hereMain {
		t.Errorf("/ opened a find over nothing")
	}
	key(m, "i")
	if m.result.Action != "discover" {
		t.Errorf("i did %+v", m.result)
	}
	m = newHere(empty{}, "")
	key(m, "+")
	if m.result.Action != "new" {
		t.Errorf("+ did %+v", m.result)
	}
}

func TestEditAndNewLeaveForTheEditScreen(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "e")
	if m.result != (HereResult{Action: "edit", Context: "checkout-staging"}) {
		t.Errorf("e did %+v", m.result)
	}
	m = newTestHere(60, hereFixture{})
	key(m, "+")
	if m.result != (HereResult{Action: "new"}) {
		t.Errorf("+ did %+v", m.result)
	}
}

func TestFindRanksWholeWordsBeforeStartsBeforeTheMiddleOfAWord(t *testing.T) {
	m := newHere(rankFixture{}, "")
	key(m, "/", "p", "r", "o", "d")
	var got []string
	for _, i := range m.found {
		got = append(got, m.all[i].Name)
	}
	if strings.Join(got, " ") != "payments-prod payments-production payments-nonprod" {
		t.Errorf("prod found %v", got)
	}
}

type rankFixture struct{ hereFixture }

func (rankFixture) Contexts() (recent, all []HereContext, numbersUnavailable bool) {
	return nil, []HereContext{{Name: "payments-nonprod"}, {Name: "payments-production"}, {Name: "payments-prod"}}, false
}

func TestAnyTerminalSizeDrawsWithoutFailing(t *testing.T) {
	for _, size := range [][2]int{{0, 0}, {1, 1}, {10, 3}, {30, 5}, {200, 80}} {
		for _, steps := range [][]string{nil, {"/"}, {"1"}, {"/", "x"}} {
			m := newHere(hereFixture{}, "")
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			key(m, steps...)
			if lines := strings.Split(screen(m), "\n"); size[1] > 1 && len(lines) > size[1] {
				t.Errorf("%dx%d, keys %v: %d lines", size[0], size[1], steps, len(lines))
			}
		}
	}
}

func TestPreviewingAnUnsetVariableDrawsItsNotSet(t *testing.T) {
	m := newHere(unsetFixture{}, "")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	key(m, "/") // draws ledger, whose APP_ENV the terminal has and ledger unsets
	if s := screen(m); !strings.Contains(s, "not set") || !strings.Contains(s, "was staging") {
		t.Errorf("the preview of an unset lane:\n%s", s)
	}
}

type unsetFixture struct{ hereFixture }

func (unsetFixture) Bring(name string) HereTerminal {
	return HereTerminal{Name: name, Lanes: []HereLane{
		{Label: "APP", Was: "staging"},
	}}
}

func TestArrowKeysAfterASearchWithNoMatchesKeepNothingSelected(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "/", "x", "y", "z")
	key(m, "up", "down", "up", "enter")
	if m.sel != -1 || m.result.Action != "" {
		t.Fatalf("sel %d result %+v", m.sel, m.result)
	}
	screen(m) // drawing with a selection past the empty list used to panic
	key(m, "backspace", "backspace", "backspace")
	if m.sel < 0 || m.options[m.found[m.sel]].Production {
		t.Errorf("clearing the query selected %d", m.sel)
	}
}

func TestArrowKeysStayOnTheListWhereTheyAreAtItsEnds(t *testing.T) {
	m := newTestHere(60, hereFixture{})
	key(m, "/", "p", "r", "o", "d") // both matches are production: nothing selected
	key(m, "up")
	if m.sel != -1 {
		t.Errorf("up with nothing selected chose %d", m.sel)
	}
	key(m, "down", "down", "down")
	if m.sel != 1 {
		t.Errorf("down past the end chose %d, want the last", m.sel)
	}
}

type manyLanes struct{ hereFixture }

func (manyLanes) Bring(name string) HereTerminal {
	t := HereTerminal{Name: name}
	for i := 1; i <= 20; i++ {
		t.Lanes = append(t.Lanes, HereLane{Label: fmt.Sprintf("LANE_%02d", i), Value: fmt.Sprintf("value-%02d", i), Was: "old"})
	}
	return t
}

func TestEveryLaneCanBeReadBeforeSwitchingWhenTheyDoNotFit(t *testing.T) {
	m := newHere(manyLanes{}, "")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	key(m, "/")
	s := screen(m)
	if !strings.Contains(s, "LANE_01") || strings.Contains(s, "LANE_20") || !strings.Contains(s, "more  pgdn") {
		t.Fatalf("the first screen:\n%s", s)
	}
	seen := map[string]bool{}
	for i := 0; i < 6; i++ {
		for _, line := range strings.Split(screen(m), "\n") {
			if f := strings.Fields(strings.TrimLeft(line, " ┃")); len(f) > 0 && strings.HasPrefix(f[0], "LANE_") {
				seen[f[0]] = true
			}
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	if len(seen) != 20 {
		t.Errorf("paging showed %d of 20 lanes", len(seen))
	}
	if s := screen(m); !strings.Contains(s, "pgup") || strings.Contains(s, "pgdn") {
		t.Errorf("at the end it should offer only pgup:\n%s", s)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if s := screen(m); !strings.Contains(s, "LANE_01") {
		t.Errorf("paging back:\n%s", s)
	}
	key(m, "down") // moving the selection shows the next context from its first lane
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	key(m, "up")
	if s := screen(m); !strings.Contains(s, "LANE_01") {
		t.Errorf("a new selection did not start at its first lane:\n%s", s)
	}
}

// laneFixture can switch one lane: its AWS choices are two contexts (one production) and two roles,
// one of them production by its name.
type laneFixture struct {
	hereFixture
	mix bool
}

func (f laneFixture) Terminal() HereTerminal {
	t := f.hereFixture.Terminal()
	if f.mix {
		t.Putback, t.Mix = true, true
		t.Lanes[0].Source = "from ledger"
		t.Lanes[1].Source = "by hand"
	}
	return t
}

func (laneFixture) Lanes() []HereLane {
	return []HereLane{{Label: "aws", Value: "payments-staging"}, {Label: "kubectl", Value: "payments-staging"}}
}

func (laneFixture) LaneChoices(lane string) []HereContext {
	if lane == "kubectl" {
		return []HereContext{{Name: "ledger"}, {Name: "ledger-dev", Kind: "cluster"}}
	}
	return []HereContext{
		{Name: "checkout-prod", Production: true},
		{Name: "ledger"},
		{Name: "ledger-dev/Developer", Kind: "role"},
		{Name: "payments-prod/Admin", Kind: "role", Production: true},
	}
}

func (laneFixture) BringLane(lane string, c HereContext) HereTerminal {
	source := "from " + c.Name
	if c.Kind != "" {
		source = "by hand"
	}
	return HereTerminal{Name: "checkout-staging", Putback: true, Production: c.Production, Lanes: []HereLane{
		{Label: "AWS", Value: c.Name, Was: "payments-staging  Developer", Source: source},
		{Label: "kubectl", Value: "payments-staging"},
	}}
}

func (laneFixture) CheckName(name string) string {
	if name == "ledger" {
		return "ledger is already a context"
	}
	return ""
}

func TestAOpensAFindOverWhatTheAWSLaneCanTake(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "enter")
	s := screen(m)
	for _, want := range []string{"aws ›", "ledger", "ledger-dev/Developer", "role", "4 of 4"} {
		if !strings.Contains(s, want) {
			t.Errorf("the lane find lacks %q:\n%s", want, s)
		}
	}
	if key(m, "enter"); m.sel != -1 || m.result.Action != "" {
		t.Fatalf("a lane was taken before one was chosen: %+v", m.result)
	}
	if key(m, "down"); m.options[m.found[m.sel]].Production {
		t.Fatalf("the first choice is production: %+v", m.options[m.found[m.sel]])
	}
}

func TestChoosingAContextTakesTheLaneFromIt(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "enter", "down", "enter") // the first choice that is not production
	want := HereResult{Action: "take", Lane: "aws", Context: "ledger"}
	if m.result != want {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
}

// typedFixture is a lane whose values are not listed: a site's name, say.
type typedFixture struct{ laneFixture }

func (typedFixture) Typed(_, value string) (HereContext, bool) {
	return HereContext{Name: value, Kind: "netlify"}, true
}

func TestAValueNoChoiceHasCanBeTyped(t *testing.T) {
	m := newTestHere(60, typedFixture{})
	key(m, "l", "enter", "m", "u", "s")
	if s := screen(m); !strings.Contains(s, "▸ use mus") || !strings.Contains(s, "0 of 4") {
		t.Fatalf("the typed value is not offered:\n%s", s)
	}
	key(m, "enter")
	if want := (HereResult{Action: "lane", Lane: "aws", Value: "mus"}); m.result != want {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
}

func TestChoosingARoleSwitchesTheLaneByHand(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "down", "enter", "down", "down", "enter")
	want := HereResult{Action: "lane", Lane: "kubectl", Value: "ledger-dev"}
	if m.result != want {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
}

func TestAProductionChoiceAsksWhyAndKeepsTheReason(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "enter", "p", "a", "y", "m", "e", "n", "t", "s") // letters in the find only type
	if m.sel != -1 {
		t.Fatalf("a filter that only production matches selected %d", m.sel)
	}
	key(m, "enter")
	if m.result.Action != "" {
		t.Fatalf("enter with nothing selected chose %+v", m.result)
	}
	key(m, "down", "enter")
	if m.mode != hereWhy || m.result.Action != "" {
		t.Fatalf("a production role did not ask why: mode %v, result %+v", m.mode, m.result)
	}
	if s := screen(m); !strings.Contains(s, "Why are you switching?") || !strings.Contains(s, "production") {
		t.Fatalf("the confirm does not say production:\n%s", s)
	}
	key(m, "x", "enter")
	want := HereResult{Action: "lane", Lane: "aws", Value: "payments-prod/Admin", Reason: "x"}
	if m.result != want {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
}

func TestEscapeFromAProductionLaneChoiceGoesBackToTheLaneFind(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "enter", "down", "down", "down", "enter", "esc")
	if m.mode != hereFind || m.lane != "aws" {
		t.Fatalf("mode %v lane %q", m.mode, m.lane)
	}
	key(m, "esc", "esc", "/") // back to the parts, then to the screen
	if m.lane != "" || m.options[0].Name != "checkout-prod" || len(m.options) != 6 {
		t.Fatalf("/ after the lane find lists %d things, lane %q", len(m.options), m.lane)
	}
}

func TestTheLaneFindShowsWhatEnterBringsBeforeItIsPressed(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "enter", "down", "down")
	s := screen(m)
	for _, want := range []string{"ledger-dev/Developer", "was payments-staging", "by hand"} {
		if !strings.Contains(s, want) {
			t.Errorf("the preview lacks %q:\n%s", want, s)
		}
	}
}

func TestEachLaneShowsWhereItsValueCameFromAndNothingElseIsAdded(t *testing.T) {
	plain := screen(newTestHere(60, laneFixture{}))
	mixed := screen(newTestHere(60, laneFixture{mix: true}))
	for _, want := range []string{"from ledger", "by hand"} {
		if !strings.Contains(mixed, want) {
			t.Errorf("the mix does not show %q:\n%s", want, mixed)
		}
	}
	if strings.Contains(plain, "from ") || strings.Contains(plain, "by hand") {
		t.Errorf("a terminal as its context has it shows a source:\n%s", plain)
	}
	// The keys line gains only `s save`, beside `r put back`.
	last := func(s string) string { lines := strings.Split(s, "\n"); return lines[len(lines)-1] }
	if !strings.Contains(last(mixed), "r put back   s save") {
		t.Errorf("the mix's keys line lacks `s save` beside `r put back`: %q", last(mixed))
	}
	for _, word := range []string{"aws", "lane", "kubectl"} {
		if strings.Contains(last(mixed), word) {
			t.Errorf("the keys line says %q: %q", word, last(mixed))
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(last(mixed)), "? keys") || !strings.HasSuffix(strings.TrimSpace(last(plain)), "? keys") {
		t.Errorf("`? keys` is not last on the keys line: %q and %q", last(plain), last(mixed))
	}
	if strings.Contains(last(plain), "save") {
		t.Errorf("a terminal with nothing to save offers save: %q", last(plain))
	}
}

func TestQuestionMarkListsTheKeysTheMainScreenDoesNotShow(t *testing.T) {
	m := newTestHere(60, laneFixture{mix: true})
	key(m, "?")
	s := screen(m)
	for _, want := range []string{"l  switch one lane alone", "s  save", "esc back"} {
		if !strings.Contains(s, want) {
			t.Errorf("? lacks %q:\n%s", want, s)
		}
	}
	key(m, "l") // a letter here is no command
	if m.mode != hereHelp || m.result.Action != "" {
		t.Fatalf("p in the key list opened mode %v, result %+v", m.mode, m.result)
	}
	key(m, "esc")
	if m.mode != hereMain {
		t.Fatalf("esc left to mode %v", m.mode)
	}
	plain := newTestHere(60, laneFixture{})
	key(plain, "?")
	if strings.Contains(screen(plain), "s  save") {
		t.Errorf("? offers save where there is no mix:\n%s", screen(plain))
	}
}

func TestSAsksForANameAndSavesTheMixUnderIt(t *testing.T) {
	m := newTestHere(60, laneFixture{mix: true})
	key(m, "s")
	if m.mode != hereName || !strings.Contains(screen(m), "Name of the new context") {
		t.Fatalf("mode %v:\n%s", m.mode, screen(m))
	}
	key(m, "enter") // no name
	if m.result.Action != "" {
		t.Fatalf("enter with no name saved: %+v", m.result)
	}
	key(m, "l", "e", "d", "g", "e", "r", "enter")
	if m.result.Action != "" || !strings.Contains(screen(m), "ledger is already a context") {
		t.Fatalf("a taken name was accepted or not explained: %+v\n%s", m.result, screen(m))
	}
	key(m, "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "m", "i", "x", "enter")
	if want := (HereResult{Action: "save", Context: "mix"}); m.result != want {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
}

func TestEscapeLeavesTheNameAndSavesNothing(t *testing.T) {
	m := newTestHere(60, laneFixture{mix: true})
	key(m, "s", "x", "esc")
	if m.mode != hereMain || m.result.Action != "" {
		t.Fatalf("mode %v result %+v", m.mode, m.result)
	}
}

func TestSAndTheLaneKeysDoNothingWhereThereIsNothingToDo(t *testing.T) {
	m := newTestHere(60, laneFixture{}) // no mix to save
	key(m, "s")
	if m.mode != hereMain {
		t.Fatalf("s opened %v with nothing to save", m.mode)
	}
	m = newTestHere(60, hereFixture{}) // data that cannot switch a lane
	key(m, "l", "enter", "k", "s")
	if m.mode != hereMain || m.result.Action != "" {
		t.Fatalf("mode %v result %+v", m.mode, m.result)
	}
}

// longSource is a lane taken from a context with a discover-style name.
type longSource struct{ laneFixture }

func (longSource) Terminal() HereTerminal {
	return HereTerminal{Name: "checkout-staging", Putback: true, Mix: true, Lanes: []HereLane{
		{Label: "AWS", Value: "payments-staging", Role: "Developer", Check: true, Note: "7h41m left", Source: "from acme-payments-production-readonly"},
		{Label: "kubectl", Value: "payments-staging", Check: true, Source: "by hand"},
		{Label: "namespace", Value: "default", Check: true},
	}}
}

func TestTheSourceIsShortenedBeforeTheValueOrTheSignInTimeAre(t *testing.T) {
	for _, width := range []int{60, 80} {
		s := screen(newTestHere(width, longSource{}))
		var aws string
		for _, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "AWS") {
				aws = line
			}
		}
		if !strings.Contains(aws, "payments-staging  Developer") || !strings.Contains(aws, "7h41m left") {
			t.Errorf("at %d columns the AWS row is cut, or its expiry has left it: %q\n%s", width, aws, s)
		}
		if !strings.Contains(s, "acme-pay") {
			t.Errorf("at %d columns the source is gone:\n%s", width, s)
		}
		for _, line := range strings.Split(s, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("at %d columns a line is %d wide: %q", width, w, line)
			}
		}
	}
}

func TestALaneFromTheHeadingsOwnContextSaysNothing(t *testing.T) {
	// the cli gives such a lane no Source; the screen must not invent one
	s := screen(newTestHere(60, laneFixture{mix: true}))
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "namespace") && strings.Contains(line, "from") {
			t.Errorf("a lane that is the heading's own says where it is from: %q", line)
		}
	}
}

// A discover-style account name and role are 34 cells: with the check and the expiry they do not fit a
// 60-column row, and the value is the one thing that is never cut.
type longValue struct{ laneFixture }

func (longValue) Terminal() HereTerminal {
	return HereTerminal{Name: "acme-payments-staging", Putback: true, Mix: true, Lanes: []HereLane{
		{Label: "AWS", Value: "acme-ledger-development", Role: "Developer", Check: true, Note: "7h41m left", Source: "from acme-ledger-development"},
		{Label: "kubectl", Value: "acme-payments-production-readonly", Check: true, Source: "from acme-payments-production-readonly"},
	}}
}

func TestTheValueIsNeverCutForTheSourceOrTheExpiry(t *testing.T) {
	for _, width := range []int{60, 80} {
		s := screen(newTestHere(width, longValue{}))
		for _, want := range []string{"acme-ledger-development  Developer", "7h41m left", "from acme-ledger-development", "acme-payments-production-readonly"} {
			if !strings.Contains(s, want) {
				t.Errorf("at %d columns %q is cut or gone:\n%s", width, want, s)
			}
		}
		for _, line := range strings.Split(s, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("at %d columns a line is %d wide: %q", width, w, line)
			}
		}
	}
}

func TestTheExpiryStaysOnTheAWSRowUnlessTheValueItselfLeavesNoRoomForIt(t *testing.T) {
	row := func(width int, data HereData) string {
		for _, line := range strings.Split(screen(newTestHere(width, data)), "\n") {
			if strings.Contains(line, "AWS") {
				return line
			}
		}
		return ""
	}
	// 27 cells of value: the check and the expiry fit beside it at 60 columns, whatever the source is
	if got := row(60, longSource{}); !strings.Contains(got, "7h41m left") {
		t.Errorf("at 60 columns the expiry left a row that has room for it: %q", got)
	}
	// 34 cells: it fits at 80, and at 60 the value is whole and the expiry is under it
	if got := row(80, longValue{}); !strings.Contains(got, "7h41m left") {
		t.Errorf("at 80 columns the expiry left the row: %q", got)
	}
	if got := row(60, longValue{}); strings.Contains(got, "7h41m left") || !strings.Contains(got, "acme-ledger-development  Developer") {
		t.Errorf("at 60 columns the value is cut, or the expiry is crammed onto a row it does not fit: %q", got)
	}
}

// valueOfWidth is an AWS lane whose value and role take n cells: n-11 for the account, two spaces, the role.
type valueOfWidth struct {
	laneFixture
	n int
}

func (v valueOfWidth) Terminal() HereTerminal {
	return HereTerminal{Name: "acme-payments-staging", Putback: true, Mix: true, Lanes: []HereLane{
		{Label: "AWS", Value: strings.Repeat("a", v.n-11), Role: "Developer", Check: true, Note: "7h41m left", Source: "from acme-ledger-development"},
	}}
}

// At 60 columns a row has 42 cells after the label. The check and "7h41m left" need 12 beside a value, the
// check and "7h41m" need 7: the expiry shortens before it leaves the row, which only a value over 33 cells
// forces.
func TestTheExpiryLosesItsWordLeftBeforeItLeavesTheRow(t *testing.T) {
	for _, n := range []int{27, 28, 29, 30, 33, 34} {
		s := screen(newTestHere(60, valueOfWidth{n: n}))
		var row string
		for _, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "AWS") {
				row = line
			}
		}
		value := strings.Repeat("a", n-11) + "  Developer"
		if !strings.Contains(row, value) {
			t.Errorf("%d cells: the value is cut: %q", n, row)
		}
		onRow := strings.Contains(row, "7h41m")
		if n <= 33 && !onRow {
			t.Errorf("%d cells: the expiry left the row, which has room for 7h41m: %q\n%s", n, row, s)
		}
		if n > 33 && onRow {
			t.Errorf("%d cells: the expiry is crammed beside a value that leaves no room: %q", n, row)
		}
		if n <= 28 && !strings.Contains(row, "7h41m left") {
			t.Errorf("%d cells: the word left went although the full expiry fits: %q", n, row)
		}
		if !strings.Contains(s, "7h41m") || !strings.Contains(s, "from acme-ledger-development") {
			t.Errorf("%d cells: the expiry or the source is gone:\n%s", n, s)
		}
	}
}

func TestHereCallsEmptyKubectlNone(t *testing.T) {
	m := &here{}
	got := ansi.Strip(strings.Join(m.laneLines(HereLane{Label: "kubectl", Empty: "none"}, 11, 0, 60), "\n"))
	if !strings.Contains(got, "kubectl    none") {
		t.Fatal(got)
	}
}

type longProductionRole struct{ hereFixture }

func (longProductionRole) Bring(name string) HereTerminal {
	return HereTerminal{Name: name, Production: true, Lanes: []HereLane{
		{Label: "AWS", Value: "acme-payments-production", Role: "AdministratorAccess", Check: true, Note: "7h41m left"},
		{Label: "AWS_SESSION_EXPIRATION", Value: "2026-12-24T18:00:00Z"},
	}}
}

func TestProductionConfirmShowsTheWholeRoleAt60Columns(t *testing.T) {
	m := newTestHere(60, longProductionRole{})
	key(m, "1")
	s := screen(m)
	for _, want := range []string{"acme-payments-production", "AdministratorAccess", "production", "Why are you switching?"} {
		if !strings.Contains(s, want) {
			t.Errorf("the confirm lacks %q:\n%s", want, s)
		}
	}
	for _, line := range strings.Split(s, "\n") {
		if width := ansi.StringWidth(line); width > 60 {
			t.Errorf("line width %d: %q", width, line)
		}
	}
}

func TestLettersGoToAPartByItsName(t *testing.T) {
	m := newTestHere(60, laneFixture{})
	key(m, "l", "k", "u")
	if m.sel != 1 {
		t.Fatalf("ku is on %d", m.sel)
	}
	key(m, "a", "z") // no part starts with az or z: the selection stays
	if m.sel != 0 || m.mode != herePart {
		t.Fatalf("a is on %d", m.sel)
	}
	key(m, "esc")
	if m.mode != hereMain || m.query != "" {
		t.Fatalf("esc left mode %v, query %q", m.mode, m.query)
	}
}

type longChange struct{ hereFixture }

const longURL = "https://records.health-office.example/north/api/"

func (longChange) Terminal() HereTerminal {
	t := hereFixture{}.Terminal()
	t.Lanes = []HereLane{{Label: "RECORDS_URL", Value: longURL + "v2", Off: true, Note: "context now says " + longURL + "v3"}}
	t.Update = "cd ~/work/clients/north-records-office/services/patient-records-and-appointments/api"
	return t
}

// Two long values that part only at the end still look different, and a command too long for its line is
// not cut: `coswitch show` has it whole.
func TestALongChangedValueKeepsBothItsEnds(t *testing.T) {
	for _, width := range []int{60, 80} {
		m := newHere(longChange{}, "")
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		s := screen(m)
		for _, want := range []string{"/v2", "context now says https://", "/v3", "To update, see: coswitch show"} {
			if !strings.Contains(s, want) {
				t.Errorf("at %d columns, no %q in:\n%s", width, want, s)
			}
		}
		if strings.Contains(s, "cd ~/work") {
			t.Errorf("at %d columns, a command is cut:\n%s", width, s)
		}
	}
}

type changedDatabase struct{ hereFixture }

const databaseURL = "postgres://shop:••••••@localhost:5432/"

func (changedDatabase) Terminal() HereTerminal {
	t := hereFixture{}.Terminal()
	t.Lanes = []HereLane{{Label: "DATABASE_URL", Value: databaseURL + "other", Off: true, Note: "should be " + databaseURL + "shop"}}
	return t
}

// The host is what tells one database from another: the hint shows it whole, starting further left or on
// two lines where it must, and what does not fit is cut after it.
func TestTheHintOfAChangedDatabaseKeepsItsHost(t *testing.T) {
	for width, want := range map[int]string{
		100: "should be " + databaseURL + "shop",
		72:  "should be " + databaseURL + "shop",
		50:  databaseURL + "shop",
		40:  "postgres://shop:••••••@localhost",
	} {
		m := newHere(changedDatabase{}, "")
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		s := screen(m)
		if !strings.Contains(s, want) {
			t.Errorf("at %d columns, no %q in:\n%s", width, want, s)
		}
		for _, line := range strings.Split(s, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("at %d columns, a line is %d wide: %q", width, w, line)
			}
		}
	}
}
