package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestChecklistRowsFitTheTerminalAndKeepTheProductionMark(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	items := []Item{
		{Value: "acme-notifications-production", Note: "! confirm · ReadOnly · cluster api · not kept before"},
		{Value: "acme-catalog-dev", Note: "NonProdAdmin"},
	}
	for _, width := range []int{80, 96} {
		m := &picker{title: "Create contexts?", items: items, multi: true, ticked: make([]bool, 2), width: width}
		m.refilter()
		out := m.render()
		for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("at %d columns, a %d-column row: %q", width, w, ansi.Strip(line))
			}
		}
		if !strings.Contains(ansi.Strip(out), "acme-notifications-production  ! confirm · ReadOnly") {
			t.Errorf("at %d columns the mark or role is cut:\n%s", width, ansi.Strip(out))
		}
	}
}

func TestANarrowTerminalCutsTheTitleWithAnEllipsis(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := &picker{title: "Which contexts should discover create? ! asks why before switching.", items: []Item{{Value: "acme-dev"}},
		multi: true, ticked: make([]bool, 1), width: 60}
	m.refilter()
	lines := strings.Split(m.render(), "\n")
	if ansi.StringWidth(lines[0]) > 60 || !strings.HasSuffix(lines[0], "…") {
		t.Errorf("title at 60 columns: %q", lines[0])
	}
	if ansi.StringWidth(lines[1]) > 60 {
		t.Errorf("help at 60 columns: %q", lines[1])
	}
}
