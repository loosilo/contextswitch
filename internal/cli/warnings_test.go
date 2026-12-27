package cli

import (
	"bytes"
	"slices"
	"testing"
)

// A warning stands out of the list above it with no color, by its mark, and with color by both.
func TestAWarningStandsOutWithAndWithoutColor(t *testing.T) {
	for _, tc := range []struct {
		color bool
		width int
		want  string
	}{
		{false, 0, "! This folder belongs to bikehire, but this terminal is on museum.\n"},
		{true, 0, "\x1b[1;33m! This folder belongs to bikehire, but this terminal is on museum.\x1b[0m\n"},
		{false, 40, "! This folder belongs to bikehire, but\n  this terminal is on museum.\n"},
		{true, 40, "\x1b[1;33m! This folder belongs to bikehire, but\x1b[0m\n\x1b[1;33m  this terminal is on museum.\x1b[0m\n"},
	} {
		var out bytes.Buffer
		a := &app{stderr: &out, color: tc.color, width: tc.width}
		a.warn("This folder belongs to bikehire, but this terminal is on museum.")
		if out.String() != tc.want {
			t.Errorf("color %v, width %d: %q, want %q", tc.color, tc.width, out.String(), tc.want)
		}
	}
}

func TestALongListIsCounted(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e"}
	if got := joined(atMost(names, 4)); got != "a, b, c and 2 more" {
		t.Errorf("five of at most four: %q", got)
	}
	if got := joined(atMost(names[:4], 4)); got != "a, b, c and d" {
		t.Errorf("four of at most four: %q", got)
	}
	if !slices.Equal(names, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("the list itself changed: %v", names)
	}
}
