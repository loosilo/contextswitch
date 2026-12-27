package cli

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func (a *app) paint(code, s string) string {
	if !a.color || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

// missing is what the settings behind some changes point at that is not on this machine.
func missing(p *plan, changes []terminal.Change) []string {
	var out []string
	for _, key := range sortedKeys(p.effect.Missing) {
		if slices.ContainsFunc(changes, func(c terminal.Change) bool { return c.From == key }) {
			out = append(out, p.effect.Missing[key])
		}
	}
	return out
}

// cautions is what a switch to plan p says of settings that may not do what they say. Each sentence is said at
// one switch only, the first that somebody reads; show, Here and doctor go on saying it. Where the output is
// not read in a terminal, it is printed each time and does not count.
func (a *app) cautions(p *plan) []string {
	var out []string
	for _, key := range sortedKeys(p.effect.Cautions) {
		why := p.effect.Cautions[key]
		sum := sha256.Sum256([]byte(why))
		if a.width == 0 || a.firstTime(fmt.Sprintf("caution-%x", sum[:6])) {
			out = append(out, why)
		}
	}
	return out
}

// sayNotes prints notes under a switch's list, broken at spaces to fit.
func (a *app) sayNotes(notes []string) {
	for _, note := range notes {
		fmt.Fprintln(a.stderr, "  "+strings.ReplaceAll(wrapWords("note: "+note, a.reportWidth()-2), "\n", "\n  "))
	}
}

func (a *app) dim(s string) string { return a.paint("2", s) }

func (a *app) printLines(lines []string) {
	for _, line := range lines {
		fmt.Fprintln(a.stderr, line)
	}
}

// printChanges prints one line per variable and file that changed, each with the setting behind it.
// Variables one setting sets to the same value (AWS_REGION and AWS_DEFAULT_REGION) share a line.
//
//   - NAME=value             a variable set that was not set
//     ~ NAME=value (was old)   a variable changed
//   - NAME (was old)         a variable unset
func (a *app) printChanges(p *plan, changes []terminal.Change, files []fileChange) {
	rows := a.changeRows(p, changes, files)
	if p.cd != nil {
		line := a.paint("33", "~") + " cd " + a.short(p.cd.to)
		if p.cd.was != "" {
			line += " (was " + a.short(p.cd.was) + ")"
		}
		var from string
		if p.cd.of != "" {
			from = "folder of " + p.cd.of
		}
		rows = append(rows, [2]string{line, from})
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.stderr, "  No variable or file changed.")
	}
	a.columns(rows)
	for _, why := range missing(p, changes) {
		fmt.Fprintln(a.stderr, "  note: "+why)
	}
	for _, c := range p.effect.Conflicts {
		fmt.Fprintln(a.stderr, "  note: "+c)
	}
}

// changeRows is printChanges' lines for the variables and files.
func (a *app) changeRows(p *plan, changes []terminal.Change, files []fileChange) [][2]string {
	var rows [][2]string
	var shown []terminal.Change
	names := map[int][]string{}
	for _, c := range changes {
		if c.Internal {
			continue
		}
		if i := sameAs(shown, c); a.width > 0 && i >= 0 {
			names[i] = append(names[i], c.Name)
			continue
		}
		names[len(shown)] = []string{c.Name}
		shown = append(shown, c)
	}
	restoringKube := false
	for i, c := range shown {
		from := a.source(p, c.From)
		line := a.changeLine(c, strings.Join(names[i], ", "))
		if to, ok := a.kubeRestore(p, c); ok {
			restoringKube = true
			mark := a.paint("33", "~")
			if c.New == nil {
				mark = a.paint("31", "-")
			}
			line, from = mark+" "+strings.Join(names[i], ", ")+" back to "+to, ""
		}
		if c.Name == "KUBECONFIG" && p.kubeIs != "" {
			line += ": kubectl is on " + p.kubeIs + " again (was none)"
		}
		if c.Name == "PATH" && len(c.Added)+len(c.Removed) == 0 && len(p.effect.Path) > 0 {
			var first []string
			for _, d := range p.dirs() {
				first = append(first, a.short(shownDir(d)))
			}
			line = a.paint("33", "~") + " PATH puts " + strings.Join(first, " ") + " first again"
		}
		if c.Name == "PATH" && len(p.effect.Path) > 0 {
			from = a.pathSource(p)
		}
		rows = append(rows, [2]string{line, from})
	}
	for _, f := range files {
		// Removing this terminal's kubeconfig is part of going back, said on the KUBECONFIG line.
		if f.removed && restoringKube && f.Path == (plugins.Kubernetes{}).Kubeconfig(p.input) {
			continue
		}
		if a.width > 0 && !f.removed {
			marker := a.paint("33", "~")
			if f.created {
				marker = a.paint("32", "+")
			}
			rows = append(rows, [2]string{marker + " " + a.short(f.Path), f.From},
				[2]string{"  " + f.About, ""})
			continue
		}
		switch {
		case f.removed:
			rows = append(rows, [2]string{a.paint("31", "-") + " " + a.short(f.Path), "removed, nothing needs it now"})
		case f.created:
			rows = append(rows, [2]string{a.paint("32", "+") + " " + a.short(f.Path) + ": " + f.About, f.From})
		default:
			rows = append(rows, [2]string{a.paint("33", "~") + " " + a.short(f.Path) + ": " + f.About, f.From})
		}
	}
	return rows
}

// sameAs is the index of the change in shown that c can share a line with: the same setting moving
// another variable the same way. -1 when there is none.
func sameAs(shown []terminal.Change, c terminal.Change) int {
	same := func(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	for i, s := range shown {
		if c.From != "" && s.From == c.From && s.Name != "PATH" && c.Name != "PATH" &&
			sensitiveVar(s.Name, s.Secret) == sensitiveVar(c.Name, c.Secret) &&
			(c.New == nil || plugins.HidePasswords(s.Name, *c.New) == plugins.HidePasswords(c.Name, *c.New)) &&
			same(s.Old, c.Old) && same(s.New, c.New) {
			return i
		}
	}
	return -1
}

// changeLine is the line of a variable's change; name is its name, or the names sharing the line.
func (a *app) changeLine(c terminal.Change, name string) string {
	if c.Name == "PATH" {
		var parts []string
		say := func(d string) string {
			return a.short(shownDir(terminal.Dir{Path: d, Secret: slices.Contains(c.Hidden, d)}))
		}
		for _, d := range c.Added {
			parts = append(parts, "+"+say(d))
		}
		for _, d := range c.Removed {
			parts = append(parts, "-"+say(d))
		}
		if len(parts) == 0 {
			parts = []string{"reordered"}
		}
		return a.paint("33", "~") + " PATH " + strings.Join(parts, " ")
	}
	show := func(v *string) string { return a.said(c.Name, *v, c.Secret) }
	switch {
	case c.New == nil:
		return a.paint("31", "-") + " " + name + " (was " + show(c.Old) + ")"
	case c.Old == nil:
		return a.paint("32", "+") + " " + name + "=" + show(c.New)
	}
	return a.paint("33", "~") + " " + name + "=" + show(c.New) + " (was " + beside(show(c.Old), show(c.New)) + ")"
}

// source says which setting set a variable: "aws.profile", or "env.X = ${kubernetes.namespace}".
func (a *app) source(p *plan, from string) string {
	if from == "" {
		return "as before coswitch"
	}
	s := a.reg.Said(from)
	if raw := a.shown(p.raw, from); raw != mask && len(config.Refs(raw)) > 0 {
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

// shortValue shows paths under the home directory with ~ without dropping any entries.
func (a *app) shortValue(v string) string {
	if v != "" && v == a.home {
		return "~"
	}
	return strings.ReplaceAll(v, a.home+"/", "~/")
}

// columns prints rows as two columns, the second dimmed. A long first column pushes its second
// one along rather than widening every row. Where the second column would not fit on the
// terminal's line, it goes on a line of its own below, indented, so nothing wraps.
func (a *app) columns(rows [][2]string) {
	// An unset line carries "(was value)", so `- GIT_COMMITTER_EMAIL (was developer@example.com)`
	// is already 49 wide: a limit of 48 pushed that one line out of the column.
	const alignedUpTo = 56
	width := 0
	for _, r := range rows {
		if w := visible(r[0]); r[1] != "" && w > width && w <= alignedUpTo {
			width = w
		}
	}
	for _, r := range rows {
		left := "  " + r[0]
		if r[1] == "" {
			a.reportLine(left)
			continue
		}
		at := 2 + max(width, visible(r[0])) + 3
		wrapped := strings.Contains(r[1], "\n") // already broken into lines: they go below
		if !wrapped && (a.width == 0 || at+visible(r[1]) <= a.width) {
			if r[0] == "" { // a second line for the row above
				left = ""
			}
			a.reportLine(left + strings.Repeat(" ", at-visible(left)) + a.dim(r[1]))
			continue
		}
		if r[0] != "" {
			a.reportLine(left)
		}
		for _, line := range strings.Split(r[1], "\n") {
			a.reportLine("    " + a.dim(line))
		}
	}
}

func (a *app) reportLine(s string) {
	s = plugins.HideInText(s) // before it is broken: half a password is not told from a path
	if a.width > 0 {
		s = ansi.Hardwrap(s, a.width, true)
	}
	fmt.Fprintln(a.stderr, s)
}

// visible is the width of s on screen, without color codes.
func visible(s string) int {
	return ansi.StringWidth(s)
}

// clip is cut(s, n), cut a little shorter while the writer that hides passwords would read the cut as one:
// an address that lost its // to the … is a name, a colon and a password to it, and six dots wider.
func clip(cut func(string, int) string, s string, n int) string {
	for ; ; n-- {
		if out := cut(s, n); n <= 1 || out == s || plugins.HideInText(out) == out {
			return out
		}
	}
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

// fit breaks a line at its spaces to the terminal's width, so a long context name does not make the
// terminal wrap it in the middle of a word. Where output is not read in a terminal it is left whole.
func (a *app) fit(s string) string {
	if a.width <= 0 {
		return s
	}
	return wrapWords(s, a.width)
}

func (a *app) reportWidth() int {
	if a.width > 0 {
		return min(a.width, 80)
	}
	return 80
}

func (a *app) printReport(r *hereReport, notes []string) {
	width := a.reportWidth()
	title := a.paint("1", r.title)
	if r.undone { // its heading is a sentence, broken at spaces and never cut
		lines := strings.Split(r.title, "\n")
		for i := range lines {
			lines[i] = a.paint("1", a.fit(lines[i]))
		}
		title = strings.Join(lines, "\n")
	}
	if r.production {
		if visible(title[strings.LastIndex(title, "\n")+1:])+len("  production") > width {
			if !r.undone {
				title = ansi.Truncate(title, width, "…")
			}
			title += "\n  " + a.paint("31", "production")
		} else {
			title += a.paint("31", "  production")
		}
	} else if !r.undone {
		title = ansi.Truncate(title, width, "…")
	}
	fmt.Fprintln(a.stderr, title)
	a.printReportLanes(r.lanes, width, r.production)
	if r.nothing {
		fmt.Fprintln(a.stderr, "  No variable or file changed.")
	}
	a.columns(r.rows)
	if r.stays != "" {
		a.sayStays(r.stays)
	}
	a.sayNotes(notes)
}

// printReportLanes puts the old value under the new one when both do not fit on the same line.
func (a *app) printReportLanes(lanes []ui.HereLane, width int, production bool) {
	labelW := 11 // from ordinary names: one long variable name overhangs its own line, not every line
	for _, l := range lanes {
		if len(l.Label) <= 16 { // the settings' own names; a longer variable overhangs
			labelW = max(labelW, len(l.Label)+2)
		}
	}
	for _, l := range lanes {
		value := l.Value
		if value == "" {
			value = a.dim(l.DisplayValue())
		}
		line := "  " + l.Label + strings.Repeat(" ", max(2, labelW-len(l.Label)))
		var roleBelow string
		if l.Role != "" {
			role := a.dim(l.Role)
			if production && visible(line+value+"  "+role) > width {
				roleBelow = ansi.Truncate(strings.Repeat(" ", 2+labelW)+role, width, "…")
			} else {
				value += "  " + role
			}
		}
		// A value gives up its middle for the word beside it: two addresses are told apart by their ends.
		cut := ui.ClipMiddle
		if l.Role != "" { // the role at the end goes first, and the account stays whole
			cut = func(s string, n int) string { return ansi.Truncate(s, n, "…") }
		}
		room := width - visible(line)
		if l.Mark != "" {
			room -= 2 + len(l.Mark)
		}
		// An old value and a new one are cut by what they share, so that where they part is read in both.
		old := l.Was
		if l.Role == "" && l.Mark == "" && l.Value != "" && old != "" {
			oldRoom := max(1, width-2-labelW-len("was "))
			if visible(value) > room || visible(old) > oldRoom {
				whole := old // the value is cut against the old one as it is, not as it is shown
				cut = func(s string, n int) string { return ui.ClipAgainst(s, whole, n) }
				old = clip(func(s string, n int) string { return ui.ClipAgainst(s, value, n) }, whole, oldRoom)
			}
		}
		line += clip(cut, value, max(1, room))
		var below string
		if since := cmp.Or(l.Mark, old); since != "" {
			if l.Mark == "" {
				since = "was " + since
			}
			was := a.dim(since)
			if roleBelow == "" && visible(line)+2+visible(was) <= width {
				line += "  " + was
			} else {
				below = strings.Repeat(" ", 2+labelW) + clip(ui.ClipMiddle, was, max(1, width-2-labelW))
			}
		}
		// How long a sign-in lasts, as the screen shows it beside the lane.
		var left string
		if strings.HasSuffix(l.Note, " left") {
			left = a.dim(l.Note)
			if roleBelow == "" && below == "" && visible(line)+2+visible(left) <= width {
				line, left = line+"  "+left, ""
			}
		}
		fmt.Fprintln(a.stderr, line)
		if roleBelow != "" {
			fmt.Fprintln(a.stderr, roleBelow)
		}
		if below != "" {
			fmt.Fprintln(a.stderr, below)
		}
		if left != "" {
			fmt.Fprintln(a.stderr, strings.Repeat(" ", 2+labelW)+left)
		}
	}
}

// sayStays prints the line that says why the terminal stayed in its folder.
func (a *app) sayStays(note string) {
	if a.width > 2 {
		note = strings.ReplaceAll(wrapWords(note, a.width-2), "\n", "\n  ")
	}
	fmt.Fprintln(a.stderr, "  "+note)
}

// hereReport is what is printed when Here ends in a switch: the lanes as the screen showed them, each with
// what it was when it changed.
type hereReport struct {
	title      string
	production bool
	lanes      []ui.HereLane
	again      []string // what a switch to the context the terminal has already set right
	repair     bool     // it is such a switch, so the files it rewrites are told too

	// Set by back and off.
	undone  bool          // the title is the sentence that says what was undone
	had     []ui.HereLane // the lanes the terminal had
	rows    [][2]string   // lines that are not about a lane
	stays   string        // why the terminal stayed in its folder
	nothing bool          // no variable or file changed
}

func hereReportFor(title string, t ui.HereTerminal) *hereReport {
	if t.Problem != "" {
		return nil
	}
	return &hereReport{title: title, production: t.Production, lanes: t.Lanes}
}
