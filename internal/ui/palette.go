package ui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// palette colours text for a dark or a light terminal, and not at all under NO_COLOR. Each colour
// has a 256-colour value for each background, since yellow that reads on dark is unreadable on
// white. Here uses it.
type palette struct{ dark bool }

func (p palette) shade(dark, light int) int {
	if p.dark {
		return dark
	}
	return light
}

// paint colours text, and colours it again after any reset inside it.
func (p palette) paint(color int, text string) string {
	if os.Getenv("NO_COLOR") != "" {
		return text
	}
	prefix := fmt.Sprintf("\033[38;5;%dm", color)
	return prefix + strings.ReplaceAll(text, "\033[0m", "\033[0m"+prefix) + reset()
}

func (p palette) accent(text string) string { return p.paint(p.shade(110, 25), text) }
func (p palette) red(text string) string    { return p.paint(p.shade(203, 160), text) }
func (p palette) green(text string) string  { return p.paint(p.shade(114, 28), text) }
func (p palette) yellow(text string) string { return p.paint(p.shade(179, 130), text) }

// cyan is coswitch's own colour, the disc of its mark: "this terminal is here".
func (p palette) cyan(text string) string { return p.paint(p.shade(45, 31), text) }

// grey is for the bar of a terminal that has no context.
func (p palette) grey(text string) string { return p.paint(p.shade(240, 246), text) }

// highlight puts the cursor's background under a line of width columns.
func (p palette) highlight(text string, width int) string {
	if os.Getenv("NO_COLOR") != "" {
		return text
	}
	bg := fmt.Sprintf("\033[48;5;%dm", p.shade(237, 254))
	return bg + strings.ReplaceAll(pad(text, width), "\033[0m", "\033[0m"+bg) + reset()
}

func (p palette) environment(text string, confirm bool) string {
	return p.environmentName(text, text, confirm)
}

// environmentName colours text by what name says it is: dev and sandbox green, staging yellow, and
// anything that asks before switching red.
func (p palette) environmentName(text, name string, confirm bool) string {
	var paint func(string) string
	for _, part := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '-' || r == '_' || r == '/' || r == '.' || r == ' ' }) {
		switch part {
		case "dev", "development", "sandbox":
			if paint == nil {
				paint = p.green
			}
		case "stage", "staging":
			paint = p.yellow
		}
	}
	if confirm {
		paint = p.red
	}
	if paint == nil {
		return text
	}
	return paint(text)
}

func reset() string {
	if os.Getenv("NO_COLOR") != "" {
		return ""
	}
	return "\033[0m"
}

func bold(s string) string {
	if os.Getenv("NO_COLOR") != "" {
		return s
	}
	return "\033[1m" + s + reset()
}

func clip(s string, n int) string { return ansi.Truncate(s, max(0, n), "…") }
func pad(s string, n int) string  { return s + strings.Repeat(" ", max(0, n-ansi.StringWidth(s))) }
