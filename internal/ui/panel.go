package ui

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// PanelData is what the panel shows and changes. The cli package provides it.
type PanelData interface {
	Header() string
	Contexts() []PanelContext
	Rows(context string) ([]PanelRow, string) // the rows, and a problem with the context, if any
	Choices(context, key string) ([]Item, error)
	Save(context, key, value string) (string, error) // what was saved, in a sentence
}

type PanelContext struct {
	Name, Description string
	Current, Confirm  bool
}

type PanelRow struct {
	Plugin, Key string // "kubernetes", "kubernetes.namespace"
	Value, Note string
	Help        string // what the key does and changes
}

// PanelResult is what the person asked for on leaving the panel.
type PanelResult struct {
	Action  string // "use", "edit", "discover", or "" to just quit
	Context string
}

// Panel runs the panel until the person leaves it.
func Panel(d PanelData, start string) (PanelResult, error) {
	m := &panel{data: d, height: 30, width: 110}
	m.contexts = d.Contexts()
	for i, c := range m.contexts {
		if c.Name == start || (start == "" && c.Current) {
			m.ctx = i
		}
	}
	m.load()
	if _, err := tea.NewProgram(m, tea.WithOutput(os.Stderr)).Run(); err != nil {
		return PanelResult{}, err
	}
	return m.result, nil
}

type panel struct {
	data          PanelData
	contexts      []PanelContext
	ctx, row      int
	right         bool // the settings have the focus
	rows          []PanelRow
	problem       string
	msg           string
	pick          *picker
	pickKey       string
	result        PanelResult
	width, height int
}

func (m *panel) load() {
	if len(m.contexts) == 0 {
		return
	}
	m.rows, m.problem = m.data.Rows(m.contexts[m.ctx].Name)
	m.row = min(m.row, max(len(m.rows)-1, 0))
}

func (m *panel) Init() tea.Cmd { return nil }

func (m *panel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		if m.pick != nil {
			if m.pick.handle(msg) {
				if v := m.pick.chosen; v != "" {
					saved, err := m.data.Save(m.contexts[m.ctx].Name, m.pickKey, v)
					m.msg = saved
					if err != nil {
						m.msg = "✗ " + err.Error()
					}
					m.load()
				}
				m.pick = nil
			}
			return m, nil
		}
		return m, m.key(msg.String())
	}
	return m, nil
}

func (m *panel) key(k string) tea.Cmd {
	m.msg = ""
	switch k {
	case "q", "esc", "ctrl+c":
		return tea.Quit
	case "up", "k":
		if m.right && m.row > 0 {
			m.row--
		} else if !m.right && m.ctx > 0 {
			m.ctx--
			m.load()
		}
	case "down", "j":
		if m.right && m.row < len(m.rows)-1 {
			m.row++
		} else if !m.right && m.ctx < len(m.contexts)-1 {
			m.ctx++
			m.load()
		}
	case "right", "l", "tab":
		m.right = len(m.rows) > 0
	case "left", "h", "shift+tab":
		m.right = false
	case "enter":
		if len(m.contexts) == 0 {
			return nil
		}
		if !m.right {
			m.result = PanelResult{Action: "use", Context: m.contexts[m.ctx].Name}
			return tea.Quit
		}
		r := m.rows[m.row]
		items, err := m.data.Choices(m.contexts[m.ctx].Name, r.Key)
		if err != nil {
			m.msg = "✗ " + err.Error() + "; type a value instead"
		}
		m.pick = &picker{title: r.Key + " in " + m.contexts[m.ctx].Name + " (now: " + orDash(r.Value) + ")", items: items, custom: true}
		m.pick.refilter()
		m.pickKey = r.Key
	case "u":
		if len(m.contexts) > 0 {
			m.result = PanelResult{Action: "use", Context: m.contexts[m.ctx].Name}
			return tea.Quit
		}
	case "e":
		m.result = PanelResult{Action: "edit"}
		if len(m.contexts) > 0 {
			m.result.Context = m.contexts[m.ctx].Name
		}
		return tea.Quit
	case "d":
		m.result = PanelResult{Action: "discover"}
		return tea.Quit
	}
	return nil
}

func (m *panel) View() tea.View {
	var b strings.Builder
	b.WriteString(m.data.Header() + "\n\n")
	if m.pick != nil {
		b.WriteString(m.pick.render())
		v := tea.NewView(b.String())
		v.AltScreen = true
		return v
	}
	left := []string{bold("CONTEXTS")}
	for i, c := range m.contexts {
		mark := "  "
		if i == m.ctx {
			mark = "› "
			if m.right {
				mark = "• "
			}
		}
		name := c.Name
		if c.Current {
			name += " ●"
		}
		if c.Confirm {
			name += " !"
		}
		left = append(left, mark+name)
	}
	if len(m.contexts) == 0 {
		left = append(left, dim("none yet:"), dim("d discovers them,"), dim("e opens the file"))
	}

	var right []string
	if len(m.contexts) > 0 {
		c := m.contexts[m.ctx]
		head := bold(c.Name)
		if c.Description != "" {
			head += "  " + c.Description
		}
		right = append(right, head)
		if m.problem != "" {
			right = append(right, "✗ "+m.problem)
		}
		plugin := ""
		for i, r := range m.rows {
			p := ""
			if r.Plugin != plugin {
				p, plugin = r.Plugin, r.Plugin
			}
			mark := "  "
			if m.right && i == m.row {
				mark = "› "
			}
			key := strings.TrimPrefix(r.Key, r.Plugin+".")
			right = append(right, fmt.Sprintf("%s%-11s %-17s %-30s %s", mark, p, key, truncate(orDash(r.Value), 30), dim(r.Note)))
		}
	}
	const leftWidth = 24
	for i := 0; i < max(len(left), len(right)); i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		b.WriteString(pad(l, leftWidth) + r + "\n")
	}
	b.WriteString("\n")
	if m.right && m.row < len(m.rows) {
		b.WriteString(m.rows[m.row].Key + ": " + m.rows[m.row].Help + "\n")
	} else if len(m.contexts) > 0 {
		b.WriteString("enter switches this terminal to " + m.contexts[m.ctx].Name + "; → goes to its settings to change them\n")
	} else {
		b.WriteString("\n")
	}
	if m.msg != "" {
		b.WriteString(m.msg + "\n")
	}
	help := "↑↓ move · → settings · enter switch this terminal · e edit file · d discover · q quit"
	if m.right {
		help = "↑↓ move · ← contexts · enter change it (saved in the file) · e edit file · q quit"
	}
	b.WriteString(dim(help))
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = clip(l, m.width)
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

// clip cuts a line to n columns, keeping its color codes whole.
func clip(s string, n int) string {
	w, esc := 0, false
	for i, r := range s {
		switch {
		case r == '\033':
			esc = true
		case esc:
			esc = r != 'm'
		default:
			if w == n-1 && len(s) > i+len(string(r)) && visibleWidth(s[i:]) > 1 {
				return s[:i] + "…\033[0m"
			}
			w++
		}
	}
	return s
}

func visibleWidth(s string) int {
	w, esc := 0, false
	for _, r := range s {
		switch {
		case r == '\033':
			esc = true
		case esc:
			esc = r != 'm'
		default:
			w++
		}
	}
	return w
}

func bold(s string) string {
	if os.Getenv("NO_COLOR") != "" {
		return s
	}
	return "\033[1m" + s + "\033[0m"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// pad pads s to n columns, ignoring color codes.
func pad(s string, n int) string {
	w := visibleWidth(s)
	if w >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-w)
}
