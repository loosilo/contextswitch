package ui

import (
	"strings"
	"testing"
)

// longNote is a terminal with one lane whose note says what is wrong and, after a semicolon, what to do.
type longNote struct{ hereFixture }

func (longNote) Terminal() HereTerminal {
	return HereTerminal{Name: "work", Lanes: []HereLane{
		{Label: "github", Value: "~/.config/gh-work", Missing: true, Note: "gh 2.45.0 can mix up accounts; get 2.75 or newer from cli.github.com"},
	}}
}

// What to do is not cut off: a note too long for its row breaks at its semicolon.
func TestALongNoteKeepsWhatToDo(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		got := screen(newTestHere(width, longNote{}))
		for _, want := range []string{"gh 2.45.0 can mix up accounts;", "get 2.75 or newer from cli.github.com"} {
			if !strings.Contains(got, want) {
				t.Errorf("%d columns: no %q in\n%s", width, want, got)
			}
		}
	}
}
