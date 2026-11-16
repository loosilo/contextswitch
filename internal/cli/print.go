package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) paint(code, s string) string {
	if !a.color || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (a *app) dim(s string) string { return a.paint("2", s) }

// printChanges prints one line per variable and file that changed, each with the setting behind it.
//
//   - NAME=value             a variable set that was not set
//     ~ NAME=value (was old)   a variable changed
//   - NAME (was old)         a variable unset
func (a *app) printChanges(p *plan, changes []terminal.Change, files []fileChange) {
	var rows [][2]string
	for _, c := range changes {
		if c.Internal {
			continue
		}
		from := a.source(p, c.From)
		line := a.changeLine(c)
		if c.Name == "PATH" && len(c.Added)+len(c.Removed) == 0 && len(p.effect.Path) > 0 {
			var first []string
			for _, d := range p.effect.Path {
				first = append(first, a.short(d.Path))
			}
			line = a.paint("33", "~") + " PATH puts " + strings.Join(first, " ") + " first again"
		}
		if c.Name == "PATH" && len(p.effect.Path) > 0 {
			from = a.pathSource(p)
		}
		rows = append(rows, [2]string{line, from})
	}
	for _, f := range files {
		switch {
		case f.removed:
			rows = append(rows, [2]string{a.paint("31", "-") + " " + a.short(f.Path), "removed, nothing needs it now"})
		case f.created:
			rows = append(rows, [2]string{a.paint("32", "+") + " " + a.short(f.Path) + ": " + f.About, f.From})
		default:
			rows = append(rows, [2]string{a.paint("33", "~") + " " + a.short(f.Path) + ": " + f.About, f.From})
		}
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.stderr, "  No variable or file changed.")
	}
	a.columns(rows)
	for _, c := range p.effect.Conflicts {
		fmt.Fprintln(a.stderr, "  note: "+c)
	}
}

func (a *app) changeLine(c terminal.Change) string {
	if c.Name == "PATH" {
		var parts []string
		for _, d := range c.Added {
			parts = append(parts, "+"+a.short(d))
		}
		for _, d := range c.Removed {
			parts = append(parts, "-"+a.short(d))
		}
		if len(parts) == 0 {
			parts = []string{"reordered"}
		}
		return a.paint("33", "~") + " PATH " + strings.Join(parts, " ")
	}
	show := func(v *string) string {
		if sensitiveVar(c.Name, c.Secret) {
			return mask
		}
		return a.shortValue(*v)
	}
	switch {
	case c.New == nil:
		return a.paint("31", "-") + " " + c.Name + " (was " + show(c.Old) + ")"
	case c.Old == nil:
		return a.paint("32", "+") + " " + c.Name + "=" + show(c.New)
	}
	return a.paint("33", "~") + " " + c.Name + "=" + show(c.New) + " (was " + show(c.Old) + ")"
}

// source says which setting set a variable: "aws.profile", or "env.X = ${kubernetes.namespace}".
func (a *app) source(p *plan, from string) string {
	if from == "" {
		return "as before coswitch"
	}
	s := from
	if raw := p.raw[from]; len(config.Refs(raw)) > 0 {
		s += " = " + raw
	}
	if note := p.effect.Notes[from]; note != "" {
		s += ", " + note
	}
	return s
}

// pathSource names the settings that put directories first on PATH.
func (a *app) pathSource(p *plan) string {
	var parts []string
	seen := map[string]bool{}
	for _, d := range p.effect.Path {
		if seen[d.From] {
			continue
		}
		seen[d.From] = true
		s := d.From
		if note := p.effect.Notes[d.From]; note != "" {
			s += " " + note
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// shortValue shows paths under the home directory with ~.
func (a *app) shortValue(v string) string {
	return strings.ReplaceAll(v, a.home+"/", "~/")
}

// columns prints rows as two columns, the second dimmed. A long first column pushes its second
// one along rather than widening every row.
func (a *app) columns(rows [][2]string) {
	width := 0
	for _, r := range rows {
		if w := visible(r[0]); w > width && w <= 48 {
			width = w
		}
	}
	for _, r := range rows {
		line := "  " + r[0]
		if r[0] == "" { // a second line for the row above
			line = "  " + strings.Repeat(" ", width)
		}
		if r[1] != "" {
			pad := width - visible(r[0])
			if pad < 0 {
				pad = 0
			}
			line += strings.Repeat(" ", pad+3) + a.dim(r[1])
		}
		fmt.Fprintln(a.stderr, line)
	}
}

// visible is the width of s on screen, without color codes.
func visible(s string) int {
	n, esc := 0, false
	for _, r := range s {
		switch {
		case r == '\033':
			esc = true
		case esc:
			if r == 'm' {
				esc = false
			}
		default:
			n++
		}
	}
	return n
}

// human prints a duration the way people write it: 1h, 1h30m, 45m.
func human(d time.Duration) string {
	d = d.Round(time.Minute)
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh%dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dm", m)
}

func describe(f terminal.Frame) string {
	switch {
	case f.Context != "" && len(f.Set) > 0:
		return f.Context + " with changes"
	case f.Context != "":
		return f.Context
	case len(f.Set) > 0:
		return "no context, with changes"
	}
	return "nothing (coswitch off)"
}
