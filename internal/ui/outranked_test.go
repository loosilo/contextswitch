package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestUnsetSplitsIntoWholeCommands(t *testing.T) {
	names := []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"}
	for width, want := range map[int][]string{
		0:  {"unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN"},
		45: {"unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY", "unset AWS_SESSION_TOKEN"},
		10: {"unset AWS_ACCESS_KEY_ID", "unset AWS_SECRET_ACCESS_KEY", "unset AWS_SESSION_TOKEN"},
	} {
		if got := Unset(names, width); !slices.Equal(got, want) {
			t.Errorf("width %d: %q", width, got)
		}
	}
}

// The command that puts an outranked profile right is whole at every width, with and without colour.
func TestOutrankedLaneKeepsItsCommandsWhole(t *testing.T) {
	all := []string{"AWS_DEFAULT_PROFILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_BEARER_TOKEN_BEDROCK"}
	for _, noColor := range []string{"", "1"} {
		t.Setenv("NO_COLOR", noColor)
		for width := 40; width <= 120; width++ {
			for _, names := range [][]string{all[1:3], all} {
				l := HereLane{Label: "AWS", Value: "payments", Off: true, Outranked: names, Unset: names}
				screen := hereScreen(t, width, l)
				var unset []string
				for _, line := range strings.Split(screen, "\n") {
					if _, command, ok := strings.Cut(line, "unset "); ok {
						unset = append(unset, strings.Fields(command)...)
					}
				}
				if !slices.Equal(unset, names) || strings.Contains(screen, "✓") {
					t.Fatalf("width %d: commands unset %v, want %v\n%s", width, unset, names, screen)
				}
			}
		}
	}
}

// A command is never broken over lines: one too long for the screen is left to coswitch show.
func TestOutrankedLaneNeverBreaksACommand(t *testing.T) {
	long := "coswitch set aws.profile=payments-production-administrator-access-eu-west-1"
	l := HereLane{Label: "AWS", Value: "payments", Off: true, Outranked: []string{"AWS_SESSION_TOKEN"}, Fix: long}
	for width := 40; width <= 120; width++ {
		screen := hereScreen(t, width, l)
		whole := strings.Contains(screen, long+"\n")
		if !whole && (strings.Contains(screen, "coswitch set") || !strings.Contains(screen, "coswitch show\n")) {
			t.Fatalf("width %d:\n%s", width, screen)
		}
		if !strings.Contains(screen, "AWS_SESSION_TOKEN") {
			t.Fatalf("width %d does not name the variable:\n%s", width, screen)
		}
	}
}

// hereScreen is the text of Here with one lane, at a width.
func hereScreen(t *testing.T, width int, l HereLane) string {
	t.Helper()
	m := newHere(oneLane{l: l}, "")
	m.width, m.height = width, 30
	return ansi.Strip(strings.Join(m.lines(), "\n"))
}

type oneLane struct {
	HereData
	l HereLane
}

func (d oneLane) Terminal() HereTerminal {
	return HereTerminal{Name: "payments", Lanes: []HereLane{d.l}}
}

func (d oneLane) Contexts() (recent, all []HereContext, numbersUnavailable bool) {
	return nil, []HereContext{{Name: "payments"}}, false
}
