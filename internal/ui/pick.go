// Package ui has coswitch's interactive screens: a filterable picker, a checklist, and Here.
// They draw on stderr, so stdout stays for data and the shell function's code stays on fd 3.
package ui

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/plugins"
)

type Item struct {
	Value string
	Note  string
}

const rows = 12

// Pick lets the person choose one item, filtering as they type. With custom, what they typed can
// be chosen even when it matches nothing; a secret one is not drawn. name is the setting asked for.
// It returns "" when they cancel.
func Pick(title, name string, items []Item, custom, secret bool) (string, error) {
	m := &picker{title: title, name: name, items: items, custom: custom, secret: secret}
	m.refilter()
	if _, err := tea.NewProgram(alone{m}, tea.WithOutput(os.Stderr)).Run(); err != nil {
		return "", err
	}
	return m.chosen, nil
}

// PickMany is a checklist: space ticks, a ticks all, enter accepts. It returns the indexes ticked,
// empty when none is, or nil when the person cancels.
func PickMany(title string, items []Item, ticked []bool) ([]int, error) {
	m := &picker{title: title, items: items, multi: true, ticked: append([]bool(nil), ticked...)}
	m.refilter()
	if _, err := tea.NewProgram(alone{m}, tea.WithOutput(os.Stderr)).Run(); err != nil {
		return nil, err
	}
	if !m.done {
		return nil, nil
	}
	out := []int{}
	for i, t := range m.ticked {
		if t {
			out = append(out, i)
		}
	}
	return out, nil
}

type picker struct {
	title         string
	name          string // the setting that is asked for: some values only its name can tell to hide
	items         []Item
	custom, multi bool
	secret        bool // what is typed is not drawn
	ticked        []bool
	filter        string
	shown         []int // indexes into items
	cursor, top   int
	chosen        string
	done          bool // a checklist was accepted
	finished      bool
	width         int // the terminal's columns, once known; notes are cut to fit
}

// alone runs a picker as a program of its own.
type alone struct{ p *picker }

func (a alone) Init() tea.Cmd { return nil }
func (a alone) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.p.width = msg.Width
	case tea.KeyPressMsg:
		if a.p.handle(msg) {
			return a, tea.Quit
		}
	}
	return a, nil
}
func (a alone) View() tea.View {
	if a.p.finished {
		return view("")
	}
	return view(a.p.render())
}

func (m *picker) refilter() {
	m.shown = m.shown[:0]
	f := strings.ToLower(m.filter)
	for i, it := range m.items {
		if strings.Contains(strings.ToLower(it.Value+" "+it.Note), f) {
			m.shown = append(m.shown, i)
		}
	}
	m.cursor, m.top = 0, 0
}

func (m *picker) options() int {
	n := len(m.shown)
	if m.custom && m.filter != "" {
		n++ // the typed value itself
	}
	return n
}

// handle takes one key and says whether the picker is finished.
func (m *picker) handle(key tea.KeyPressMsg) bool {
	m.finished = m.step(key)
	return m.finished
}

func (m *picker) step(key tea.KeyPressMsg) bool {
	switch key.String() {
	case "ctrl+c", "esc":
		return true
	case "up", "ctrl+p":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "ctrl+n", "tab":
		if m.cursor < m.options()-1 {
			m.cursor++
		}
	case "enter":
		if m.multi {
			m.done = true
			return true
		}
		if m.cursor < len(m.shown) {
			m.chosen = m.items[m.shown[m.cursor]].Value
		} else if m.custom && m.filter != "" {
			m.chosen = m.filter
		}
		return true
	case "space":
		if m.multi && m.cursor < len(m.shown) {
			i := m.shown[m.cursor]
			m.ticked[i] = !m.ticked[i]
			return false
		}
		m.filter += " "
		m.refilter()
	case "backspace":
		if m.filter != "" {
			m.filter = m.filter[:len(m.filter)-1]
			m.refilter()
		}
	default:
		if m.multi && key.String() == "a" {
			all := true
			for _, t := range m.ticked {
				all = all && t
			}
			for i := range m.ticked {
				m.ticked[i] = !all
			}
			return false
		}
		if key.Text != "" {
			m.filter += key.Text
			m.refilter()
		}
	}
	if m.cursor < m.top {
		m.top = m.cursor
	}
	if m.cursor >= m.top+rows {
		m.top = m.cursor - rows + 1
	}
	return false
}

// typed is what the person typed, as it may be drawn.
func (m *picker) typed() string {
	if m.secret && m.filter != "" {
		return plugins.Mask
	}
	return plugins.HideTyped(m.name, m.filter)
}

func (m *picker) render() string {
	var b strings.Builder
	help := "type to filter · ↑↓ move · enter choose · esc cancel"
	if m.multi {
		help = "space tick · a all · ↑↓ move · enter accept · esc cancel"
	}
	title := m.title
	if m.width > 0 {
		title, help = ansi.Truncate(title, m.width, "…"), ansi.Truncate(help, m.width, "…")
	}
	fmt.Fprintf(&b, "%s\n%s\n", title, dim(help))
	if !m.multi {
		fmt.Fprintf(&b, "> %s\n", m.typed())
	}
	width := 0
	for _, i := range m.shown {
		width = max(width, len(plugins.HidePasswords(m.name, m.items[i].Value)))
	}
	for row := m.top; row < min(m.top+rows, m.options()); row++ {
		mark := "  "
		if row == m.cursor {
			mark = "› "
		}
		if row >= len(m.shown) {
			fmt.Fprintf(&b, "%suse %q\n", mark, m.typed())
			continue
		}
		it := m.items[m.shown[row]]
		box := ""
		if m.multi {
			box = "[ ] "
			if m.ticked[m.shown[row]] {
				box = "[x] "
			}
		}
		row := fmt.Sprintf("%s%s%-*s  ", mark, box, width, plugins.HidePasswords(m.name, it.Value))
		note := plugins.HideInText(it.Note)
		if m.width > 0 { // the end of a note matters least: cut it there
			note = ansi.Truncate(note, max(m.width-ansi.StringWidth(row), 0), "…")
		}
		fmt.Fprintf(&b, "%s%s\n", row, dim(note))
	}
	if m.options() == 0 {
		b.WriteString("  " + dim("nothing matches") + "\n")
	}
	return b.String()
}

func dim(s string) string {
	if s == "" || os.Getenv("NO_COLOR") != "" {
		return s
	}
	return "\033[2m" + s + "\033[0m"
}
