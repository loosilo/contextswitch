package hold

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Message is what stands in place of a line that was not run.
type Message struct {
	Names        []string // the contexts the folder belongs to
	On           string   // the context the terminal is on, "" for none
	OnProduction bool
	Past         *Past // set when the folder is not named and its commits say whose it is
	Title        string
	Rows         []Row    // one for each context that could be meant, up to nine
	Cannot       []Cannot // contexts that could be meant and cannot be switched to
	Now          string   // the value the line would have as the terminal is
	Also         []string // what else switching changes
	First        bool     // nobody on this machine has seen one
	CommitsOnly  bool     // hold waits for commits alone, as a new install has it
}

// Row is what one context would have the line use.
type Row struct {
	Name, Value string
	Production  bool
}

// Cannot is a context the folder belongs to that switching to would fail.
type Cannot struct {
	Name, Why string
	Use       string // the command that says it in full
}

// Past is what the last commits of a folder say.
type Past struct {
	Address   string
	Count, Of int
}

// style marks a piece of the message.
type style func(code, s string) string

func plain(_, s string) string { return s }

func colored(code, s string) string { return "\x1b[" + code + "m" + s + "\x1b[0m" }

const bold, red = "1", "1;31"

// printable keeps a value from drawing on the terminal: a line break, an escape or any other control
// character in it is a space.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func joined(names []string) string {
	switch n := len(names); {
	case n > 4:
		return fmt.Sprintf("%s and %d more", strings.Join(names[:3], ", "), n-3)
	case n == 1:
		return names[0]
	case n > 1:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return ""
}

func (m Message) head(mark style) string {
	names := make([]string, len(m.Names))
	for i, n := range m.Names {
		names[i] = mark(bold, printable(n))
	}
	head := mark(bold, "Not run yet.") + " "
	if p := m.Past; p != nil {
		var some string
		switch {
		case p.Of == 1:
			some = "The last commit here is"
		case p.Count == p.Of:
			some = fmt.Sprintf("The last %d commits here are", p.Of)
		case p.Count == 1:
			some = fmt.Sprintf("1 of the last %d commits here is", p.Of)
		default:
			some = fmt.Sprintf("%d of the last %d commits here are", p.Count, p.Of)
		}
		return head + some + " from " + printable(p.Address) + ", the address of " + joined(names) + "."
	}
	head += "This folder belongs to " + joined(names) + ", "
	if m.On == "" {
		return head + "but this terminal has not been switched."
	}
	head += "but this terminal is on " + mark(bold, printable(m.On))
	if m.OnProduction {
		head += ", which is " + mark(red, "production")
	}
	return head + "."
}

// fold breaks text at its spaces into lines of at most width cells, each indented by two. A word wider than
// that is broken where it must be.
func fold(text string, width int) []string {
	const indent = "  "
	var out []string
	line := indent
	for _, word := range strings.Split(text, " ") {
		if line != indent && ansi.StringWidth(line)+1+ansi.StringWidth(word) > width {
			out, line = append(out, line), indent
		}
		if line != indent {
			line += " "
		}
		line += word
		for ansi.StringWidth(line) > width && width > len(indent) {
			out = append(out, ansi.Truncate(line, width, ""))
			line = indent + ansi.TruncateLeft(line, width, "")
		}
	}
	return append(out, line)
}

// end keeps the last of value that fits in room cells: what tells two values apart is mostly at their end.
func end(value string, room int) string {
	over := ansi.StringWidth(value) - room
	if over <= 0 || room < 2 {
		return value
	}
	return "…" + ansi.TruncateLeft(value, over+1, "")
}

// Text is the message for a terminal width columns wide.
func (m Message) Text(width int, color bool) string {
	mark := style(plain)
	if color {
		mark = colored
	}
	if width <= 0 {
		width = 80
	}
	out := []string{""}
	out = append(out, fold(m.head(mark), width)...)
	for _, c := range m.Cannot {
		out = append(out, "")
		out = append(out, fold(printable(c.Name)+" can't be switched to:", width)...)
		for _, line := range fold(printable(c.Why), width-2) {
			out = append(out, "  "+line)
		}
		use := "`" + printable(c.Use) + "`"
		// not to be cut: it is there to be typed
		for _, line := range fold(strings.ReplaceAll(use, " ", "\u00a0")+" says what to do about it.", width) {
			out = append(out, strings.ReplaceAll(line, "\u00a0", " "))
		}
	}
	out = append(out, "")
	if m.Title != "" {
		out = append(out, fold(printable(m.Title), width)...)
	}

	type row struct{ key, value, action, mark string }
	production := "  " + mark(red, "production")
	var rows []row
	for i, r := range m.Rows {
		x := row{key: fmt.Sprint(i + 1), value: printable(r.Value), action: "switch to " + printable(r.Name) + ", then run it"}
		if r.Production {
			x.mark = production + ", asks why first"
		}
		rows = append(rows, x)
	}
	as := row{key: "r", value: printable(m.Now), action: "run it without switching"}
	if m.OnProduction {
		as.mark = production
	}
	rows = append(rows, as)

	// Value first, action after, in columns where they fit; otherwise the action goes under its value.
	values, after := 0, 0
	for _, r := range rows {
		values = max(values, ansi.StringWidth(r.value))
		after = max(after, ansi.StringWidth(r.action+r.mark))
	}
	const left = 9 // four spaces, the key, and room to the value
	columns := values > 0 && left+values+3+after <= width
	under := func(text string) {
		for _, line := range fold(text, width-left+2) {
			out = append(out, strings.Repeat(" ", left-2)+line)
		}
	}
	for _, r := range rows {
		key := "    " + mark(bold, r.key) + strings.Repeat(" ", left-4-len(r.key))
		if columns {
			out = append(out, key+r.value+strings.Repeat(" ", values-ansi.StringWidth(r.value)+3)+r.action+r.mark)
			continue
		}
		if values == 0 { // only running it as it is, and no value to tell it by
			out = append(out, key+r.action+r.mark)
			continue
		}
		out = append(out, key+end(r.value, width-left))
		if left+ansi.StringWidth(r.action+r.mark) <= width {
			out = append(out, strings.Repeat(" ", left)+r.action+r.mark)
			continue
		}
		under(r.action)
		if r.mark != "" {
			under(strings.TrimSpace(r.mark))
		}
	}
	out = append(out, "    "+mark(bold, "esc")+"  don't run it")
	if len(m.Also) > 0 {
		out = append(out, "")
		out = append(out, fold("Switching also changes "+printable(joined(m.Also))+".", width)...)
	}
	if m.First {
		out = append(out, "")
		// not to be cut: they are there to be typed
		const off, on = "coswitch\u00a0hold\u00a0off", "coswitch\u00a0hold\u00a0on"
		last := []string{"coswitch asks this when a terminal and its folder disagree. To stop it asking: " + off}
		if m.CommitsOnly {
			// no full stop against a command: it would be copied with it
			last = []string{off + " ends it for good; deploys and scripts too: " + on}
		}
		for _, text := range last {
			for _, line := range fold(text, width) {
				out = append(out, strings.ReplaceAll(line, "\u00a0", " "))
			}
		}
	}
	return strings.Join(out, "\n") + "\n"
}
