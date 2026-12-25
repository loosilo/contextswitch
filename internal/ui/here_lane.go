package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// openFind lists options in the find: every context, or what one lane can take.
func (m *here) openFind(lane string, options []HereContext) {
	m.mode, m.query, m.lane, m.options = hereFind, "", lane, options
	m.refind()
}

// openParts lists the lanes, to choose the one to switch alone. With none it stays on the main screen.
func (m *here) openParts() {
	was := m.lane
	m.lane, m.query, m.mode = "", "", hereMain
	if m.parts = m.data.Lanes(); len(m.parts) == 0 {
		return
	}
	m.mode, m.sel = herePart, max(0, slices.IndexFunc(m.parts, func(l HereLane) bool { return l.Label == was }))
}

// partKey takes a key in the list of lanes. Letters go to the lane whose name starts with them.
func (m *here) partKey(k string) {
	typed := m.query
	m.query = ""
	switch k {
	case "esc":
		m.mode = hereMain
	case "up", "ctrl+p":
		m.sel = max(0, m.sel-1)
	case "down", "ctrl+n":
		m.sel = min(len(m.parts)-1, m.sel+1)
	case "enter":
		lane := m.parts[m.sel].Label
		if options := m.data.LaneChoices(lane); len(options) > 0 || m.takesTyped(lane) {
			m.openFind(lane, options)
		}
	default:
		for _, start := range []string{typed + k, k} { // a letter that does not go on starts again
			at := slices.IndexFunc(m.parts, func(l HereLane) bool { return strings.HasPrefix(strings.ToLower(l.Label), strings.ToLower(start)) })
			if at >= 0 {
				m.sel, m.query = at, start
				return
			}
		}
	}
}

func (m *here) takesTyped(lane string) bool {
	_, ok := m.data.Typed(lane, "x")
	return ok
}

func (m *here) partLines(window int) []string {
	rows := []string{dim("Which lane? The others stay as they are."), ""}
	width := 0
	for _, l := range m.parts {
		width = max(width, ansi.StringWidth(l.Label)+3)
	}
	start := max(0, m.sel-window+1)
	for j := start; j < min(start+window, len(m.parts)); j++ {
		mark, name := "  ", m.parts[j].Label
		if j == m.sel {
			mark, name = m.cyan(bold("▸ ")), bold(name)
		}
		rows = append(rows, mark+pad(name, width)+dim(m.parts[j].Value))
	}
	return rows
}

// resultOf is what choosing c asks for: a whole context, one lane taken from a context, or one lane
// switched to a value of its own by hand.
func (m *here) resultOf(c HereContext, reason string) HereResult {
	switch {
	case m.lane == "":
		return HereResult{Action: HereActionUse, Context: c.Name, Reason: reason}
	case c.Kind != "":
		return HereResult{Action: HereActionLane, Lane: m.lane, Value: c.Name, Reason: reason}
	}
	return HereResult{Action: HereActionTake, Lane: m.lane, Context: c.Name, Reason: reason}
}

// nameKey takes a key in the name asked for a mix that is saved as a new context.
func (m *here) nameKey(msg tea.KeyPressMsg) bool {
	switch k := msg.String(); k {
	case "esc":
		m.mode = hereMain
	case "enter":
		name := strings.TrimSpace(m.query)
		if name == "" {
			return false
		}
		if m.problem = m.data.CheckName(name); m.problem == "" {
			m.result = HereResult{Action: HereActionSave, Context: name}
			return true
		}
	case "backspace":
		if m.query != "" {
			_, n := utf8.DecodeLastRuneInString(m.query)
			m.query = m.query[:len(m.query)-n]
		}
		m.problem = ""
	case "ctrl+u":
		m.query, m.problem = "", ""
	default:
		m.query += printable(msg.Text)
		m.problem = ""
	}
	return false
}
