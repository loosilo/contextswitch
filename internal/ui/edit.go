package ui

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/plugins"
)

// EditDraft holds the displayed values and only the settings changed by the form.
// Secret values stay in memory until Save; they are never drawn.
type EditDraft struct {
	Name    string
	Values  map[string]string
	Changes map[string]string
	Secrets map[string]string
	Removed map[string]bool
	// ClearedLanes keeps removal intent when a lane later takes a replacement value.
	ClearedLanes map[string]bool
}

type EditData interface {
	Names() []string
	Validate(key, value string, values map[string]string) error
	Shown(key string, values map[string]string) string
	Suggestion(key, value string, values map[string]string) string
	Choices(key string, values map[string]string) ([]Item, error)
	Save(EditDraft) error
}

func Edit(d EditData, draft EditDraft) (string, error) {
	m := newEditor(draft, d)
	if _, err := tea.NewProgram(m, tea.WithOutput(os.Stderr)).Run(); err != nil {
		return "", err
	}
	if m.done {
		return m.draft.Name, nil
	}
	return "", nil
}

type editor struct {
	palette
	data                    EditData
	draft                   EditDraft
	mode                    string
	row                     int
	input, problem, pickKey string
	pendingKube             string
	saved                   bool // the field holds the variable's value as it was, which nobody has touched
	pick                    *picker
	width, height           int
	done                    bool
}

func newEditor(d EditDraft, data EditData) *editor {
	d.Values = maps.Clone(d.Values)
	if d.Values == nil {
		d.Values = map[string]string{}
	}
	d.Changes = map[string]string{}
	d.Secrets = map[string]string{}
	d.Removed = map[string]bool{}
	d.ClearedLanes = map[string]bool{}
	mode := ""
	if d.Name == "" {
		mode = "name"
	}
	return &editor{palette: palette{dark: true}, data: data, draft: d, mode: mode, width: 80, height: 24}
}
func (m *editor) Init() tea.Cmd { return tea.RequestBackgroundColor }
func (m *editor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case tea.PasteMsg:
		if m.mode == "name" || m.mode == "variable" || m.mode == "pick" {
			return m.Update(tea.KeyPressMsg{Text: printable(msg.Content)})
		}
	case tea.KeyPressMsg:
		k := msg.String()
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		m.problem = ""
		switch m.mode {
		case "name":
			if k == "esc" {
				return m, tea.Quit
			}
			if k == "enter" {
				name := strings.TrimSpace(m.input)
				if name == "" {
					m.problem = "Give the context a name"
					break
				}
				if m.data != nil {
					for _, n := range m.data.Names() {
						if n == name {
							m.problem = "That context already exists"
						}
					}
					if err := m.data.Validate("name", name, nil); m.problem == "" && err != nil {
						m.problem = err.Error()
					}
				}
				if m.problem == "" {
					m.draft.Name, m.input, m.mode = name, "", ""
				}
			} else {
				m.typeKey(msg)
			}
		case "variables":
			names := m.variableNames()
			switch k {
			case "esc":
				m.mode = ""
			case "up":
				m.pick.cursor = max(0, m.pick.cursor-1)
			case "down":
				m.pick.cursor = min(len(names), m.pick.cursor+1)
			case "delete", "backspace":
				if m.pick.cursor < len(names) {
					name := names[m.pick.cursor]
					delete(m.draft.Values, "env."+name)
					delete(m.draft.Values, "secrets."+name)
					delete(m.draft.Changes, "env."+name)
					delete(m.draft.Secrets, name)
					m.draft.Removed[name] = true
					m.pick.cursor = min(m.pick.cursor, len(names)-1)
				}
			case "enter":
				m.input, m.saved = "", false
				if m.pick.cursor < len(names) {
					name := names[m.pick.cursor]
					m.input = name + "="
					m.saved = m.draft.Values["env."+name]+m.draft.Values["secrets."+name] != ""
				}
				m.mode = "variable"
			}
		case "variable":
			if k == "esc" {
				m.mode, m.input = "", ""
				break
			}
			if k == "enter" && m.saved {
				m.mode, m.input = "", ""
				m.row++
				break
			}
			if k == "backspace" && m.saved {
				m.saved = false
				break
			}
			if k == "enter" {
				name, value, ok := strings.Cut(m.input, "=")
				if !ok || !plugins.IsVariable(name) {
					m.problem = "Use NAME=value, like APP_ENV=dev"
					break
				}
				if value == "" { // nothing to keep secret, and a keychain stores no empty value
					m.stage(name, "", false)
					break
				}
				m.mode = "secret"
			} else {
				before := m.input
				m.typeKey(msg)
				m.saved = m.saved && m.input == before
			}
		case "secret":
			if k == "esc" {
				m.mode = "variable"
				break
			}
			if k == "y" || k == "n" {
				name, value, _ := strings.Cut(m.input, "=")
				m.stage(name, value, k == "y")
			}
		case "pick":
			if k == "esc" {
				m.mode = ""
				m.pick = nil
				m.pendingKube = ""
				break
			}
			if k == "enter" && m.pick.cursor < 0 {
				break
			}
			before := m.pick.filter
			if m.pick.handle(msg) {
				value := m.pick.chosen
				if value == "" {
					lane, _, _ := strings.Cut(m.pickKey, ".")
					m.draft.ClearedLanes[lane] = true
					m.draft.Values[m.pickKey], m.draft.Changes[m.pickKey] = "", ""
					if m.pickKey == "kubernetes.context" {
						for key := range m.draft.Values {
							if strings.HasPrefix(key, "kubernetes.") {
								delete(m.draft.Values, key)
							}
						}
					}
					m.pick, m.mode = nil, ""
					m.row++
					break
				}
				if m.data != nil {
					if err := m.data.Validate(m.pickKey, value, m.draft.Values); err != nil {
						m.problem = err.Error()
						m.pick.chosen = ""
						m.pick.finished = false
						suggestion := m.data.Suggestion(m.pickKey, value, m.draft.Values)
						if suggestion != "" {
							item := Item{Value: suggestion}
							if i := slices.IndexFunc(m.pick.items, func(it Item) bool { return it.Value == suggestion }); i >= 0 {
								item = m.pick.items[i]
								m.pick.items = slices.Delete(m.pick.items, i, i+1)
							}
							m.pick.items = append([]Item{item}, m.pick.items...)
						}
						m.pick.filter = ""
						m.pick.refilter()
						m.safePick()
						if suggestion != "" && editProduction(m.pick.items[0].Value+" "+m.pick.items[0].Note) {
							m.pick.cursor = -1
						}
						break
					}
				}
				if m.pickKey == "kubernetes.context" {
					m.pendingKube = value
					m.openPick("kubernetes.namespace")
				} else {
					if m.pickKey == "kubernetes.namespace" {
						m.draft.Values["kubernetes.context"] = m.pendingKube
						m.draft.Changes["kubernetes.context"] = m.pendingKube
						m.pendingKube = ""
					}
					m.draft.Values[m.pickKey] = value
					m.draft.Changes[m.pickKey] = value
					m.pick = nil
					m.mode = ""
					m.row++
				}
			}
			if m.pick != nil && before != m.pick.filter {
				m.safePick()
			}
		default:
			switch k {
			case "esc":
				return m, tea.Quit
			case "up":
				m.row = max(0, m.row-1)
			case "down":
				m.row = min(4, m.row+1)
			case "enter":
				if m.row == 4 {
					if m.data != nil {
						if err := m.data.Save(m.draft); err != nil {
							m.problem = err.Error()
							break
						}
					}
					m.done = true
					return m, tea.Quit
				}
				if m.row == 2 {
					m.mode, m.input, m.saved = "variable", "", false
					if len(m.variableNames()) > 0 {
						m.mode = "variables"
						m.pick = &picker{}
					}
				} else {
					m.openPick([]string{"aws.profile", "kubernetes.context", "", "folder"}[m.row])
				}
			}
		}
	}
	return m, nil
}

// stage takes a variable's new value into the draft, as a secret or as plain text.
func (m *editor) stage(name, value string, secret bool) {
	delete(m.draft.Removed, name)
	if secret {
		m.draft.Secrets[name] = value
		delete(m.draft.Changes, "env."+name)
		m.draft.Values["secrets."+name] = "stored on save"
		delete(m.draft.Values, "env."+name)
	} else {
		m.draft.Changes["env."+name] = value
		m.draft.Values["env."+name] = value
		delete(m.draft.Secrets, name)
		delete(m.draft.Values, "secrets."+name)
	}
	m.mode, m.input = "", ""
	m.row++
}

func (m *editor) typeKey(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "backspace":
		if m.input != "" {
			_, n := utf8.DecodeLastRuneInString(m.input)
			m.input = m.input[:len(m.input)-n]
		}
	case "ctrl+u":
		m.input = ""
	default:
		m.input += printable(msg.Text)
	}
}
func (m *editor) openPick(key string) {
	var items []Item
	if m.data != nil {
		var err error
		values := maps.Clone(m.draft.Values)
		if key == "kubernetes.namespace" {
			values["kubernetes.context"] = m.pendingKube
		}
		items, err = m.data.Choices(key, values)
		if err != nil {
			m.problem = err.Error()
		}
	}
	if key != "kubernetes.namespace" {
		items = append(items, Item{Note: "none"})
	}
	m.pickKey, m.mode = key, "pick"
	m.pick = &picker{items: items, custom: true}
	m.pick.refilter()
	m.safePick()
}
func (m *editor) View() tea.View {
	w := max(1, m.width)
	inner := max(1, w-7)
	name := m.draft.Name
	if m.mode == "name" {
		name = m.input + "▏"
	}
	rows := []string{" " + m.grey("━━━") + " " + m.cyan("●"), "     " + m.grey("━━━"), "", "  " + m.cyan("┃") + "  " + bold(clip(name, inner)), "  " + m.cyan("┃")}
	values := []string{m.shown("aws.profile"), m.shown("kubernetes.context"), "", m.draft.Values["folder"], "save"}
	if ns := m.shown("kubernetes.namespace"); ns != "" {
		values[1] += "  " + ns
	}
	var vars []string
	for k := range m.draft.Values {
		if strings.HasPrefix(k, "env.") || strings.HasPrefix(k, "secrets.") {
			name := strings.TrimPrefix(strings.TrimPrefix(k, "env."), "secrets.")
			vars = append(vars, name+"="+m.shown(k))
		}
	}
	slices.Sort(vars)
	values[2] = strings.Join(vars, "  ")
	if ansi.StringWidth(values[2]) > max(1, inner-13) {
		values[2] = fmt.Sprintf("%d variables", len(vars))
		if len(vars) == 1 {
			values[2] = "1 variable"
		}
	}
	labels := []string{"AWS", "kubectl", "variables", "folder", ""}
	for i, v := range values {
		mark := "  "
		if i == m.row && m.mode == "" {
			mark = m.cyan("▸ ")
		}
		if v == "" {
			v = dim("━━━━━━━━━━━━")
			if i == 1 && m.kubeNone() {
				v = dim("none")
			}
		}
		rows = append(rows, "  "+m.cyan("┃")+"  "+mark+dim(pad(labels[i], 11))+clip(v, max(1, inner-13)))
	}
	for len(rows) < 13 {
		rows = append(rows, "")
	}
	var problems []string
	if m.problem != "" {
		for _, line := range strings.Split(ansi.Wrap(m.problem, max(1, w-8), ""), "\n") {
			problems = append(problems, "    "+m.yellow(line))
		}
	}
	help := "↑↓ choose   enter fill   esc cancel"
	switch m.mode {
	case "name":
		rows = append(rows, "    What do you call it?")
		help = "enter next   esc cancel"
	case "variables":
		rows = append(rows, "    Which variable?")
		names := append(m.variableNames(), "add variable")
		start := max(0, m.pick.cursor-3)
		for i := start; i < min(len(names), start+5); i++ {
			mark := "  "
			if i == m.pick.cursor {
				mark = m.cyan("▸ ")
			}
			rows = append(rows, "    "+mark+clip(names[i], w-8))
		}
		help = "↑↓ choose   enter fill   delete remove   esc back"
	case "variable":
		shown := m.input
		if name, value, ok := strings.Cut(shown, "="); ok && (m.saved || value != "") {
			shown = name + "=••••"
		}
		if shown == "" {
			shown = dim("NAME=value")
		}
		rows = append(rows, "    Which variable?", "    › "+clip(shown, w-8)+"▏")
		if m.saved {
			rows = append(rows, "    enter keeps it; type to replace it, backspace to clear")
		}
		help = "enter next   esc back"
	case "secret":
		rows = append(rows, "    Keep this value secret?", "    The value will be stored in the keychain.")
		help = "y secret   n plain text   esc back"
	case "pick":
		title := map[string]string{"aws.profile": "Which AWS role?", "kubernetes.context": "Which kube context?", "kubernetes.namespace": "Which namespace?", "folder": "Which folder?"}[m.pickKey]
		rows = append(rows, "    "+title, "    › "+clip(m.pick.filter, w-8)+"▏")
		rows = append(rows, problems...)
		start := max(0, m.pick.cursor-4)
		column := 0
		for i := start; i < min(start+5, len(m.pick.shown)); i++ {
			column = max(column, ansi.StringWidth(m.pick.items[m.pick.shown[i]].Value)+2)
		}
		for i := start; i < min(start+5, m.pick.options()); i++ {
			mark := "  "
			if i == m.pick.cursor {
				mark = m.cyan("▸ ")
			}
			value := "use " + m.pick.filter
			if i < len(m.pick.shown) {
				it := m.pick.items[m.pick.shown[i]]
				value = pad(it.Value, column) + dim(it.Note)
				if it.Value == "" {
					value = "none"
				}
				if editProduction(it.Value + " " + it.Note) {
					value = m.red(value + " !")
				}
			}
			rows = append(rows, "    "+mark+clip(value, w-8))
		}
		if m.pick.options() == 0 {
			rows = append(rows, "    No choices yet; type a value")
		}
		help = "type to filter   enter choose   esc back"
	default:
		if m.row == 4 {
			help = "↑↓ choose   enter save & switch   esc cancel"
		}
	}
	if m.mode != "pick" {
		rows = append(rows, problems...)
	}
	h := max(2, m.height)
	if len(rows) > h-2 {
		rows = rows[:h-2]
	}
	for len(rows) < h-1 {
		rows = append(rows, "")
	}
	rows = append(rows, "  "+m.cyan(help))
	for i := range rows {
		rows[i] = clip(rows[i], w)
	}
	v := tea.NewView(strings.Join(rows, "\n"))
	v.AltScreen = true
	return v
}

// shown is a setting of the draft as it may be drawn.
func (m *editor) shown(key string) string {
	if m.data == nil {
		return m.draft.Values[key]
	}
	return m.data.Shown(key, m.draft.Values)
}

// kubeNone says the kubectl row holds nothing on purpose: "none" was chosen, or the context cleared
// what it inherits. A row nobody has touched stays an empty bar.
func (m *editor) kubeNone() bool {
	value, set := m.draft.Values["kubernetes.context"]
	return set && value == "" || m.draft.ClearedLanes["kubernetes"]
}

func editProduction(value string) bool {
	for _, part := range strings.FieldsFunc(strings.ToLower(value), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if part == "prod" || part == "production" {
			return true
		}
	}
	return false
}
func (m *editor) safePick() {
	m.pick.cursor = -1
	for j, i := range m.pick.shown {
		it := m.pick.items[i]
		if !editProduction(it.Value + " " + it.Note) {
			m.pick.cursor = j
			return
		}
	}
	if m.pick.custom && m.pick.filter != "" && !editProduction(m.pick.filter) {
		m.pick.cursor = len(m.pick.shown)
	}
}

func (m *editor) variableNames() []string {
	names := map[string]bool{}
	for key := range m.draft.Values {
		if name, ok := strings.CutPrefix(key, "env."); ok {
			names[name] = true
		}
		if name, ok := strings.CutPrefix(key, "secrets."); ok {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}
