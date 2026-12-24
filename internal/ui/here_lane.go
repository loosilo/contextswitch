package ui

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// openFind lists options in the find: every context, or what one lane can take.
func (m *here) openFind(lane string, options []HereContext) {
	m.mode, m.query, m.lane, m.options = hereFind, "", lane, options
	m.refind()
}

// openLane is the find over what a lane can take. With nothing to take it stays on the main screen.
func (m *here) openLane(lane string) {
	if options := m.data.LaneChoices(lane); len(options) > 0 {
		m.openFind(lane, options)
	}
}

// resultOf is what choosing c asks for: a whole context, one lane taken from a context, or one lane
// switched to a role or kube context by hand.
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
