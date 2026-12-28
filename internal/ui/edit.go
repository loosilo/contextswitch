package ui

import (
	"fmt"
	"maps"
	"os"
	"regexp"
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
}

// EditSetting is a setting the form can add to a context. A plugin's keys say all of it.
type EditSetting struct {
	Key, Label string
	Ask        string   // the question its list answers
	Help       string   // what it does
	Example    string   // for one with no list to choose from
	Then       string   // the setting asked for right after it, "" for none
	With       []string // the settings that go when it is removed
	Secret     bool     // its value is never drawn
	What       string   // what a value of it is, said when it is asked for
	Extra      bool     // more of a part, offered after what every part is chosen for
}

type EditData interface {
	Names() []string
	// Settings lists every setting but variables, in the order the form offers them.
	Settings() []EditSetting
	Validate(key, value string, values map[string]string) error
	Shown(key string, values map[string]string) string
	// Address is a setting with a secret in it as an address with only that secret as dots, or "" for
	// one that is shown no part of.
	Address(key string, values map[string]string) string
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
	variable                string            // the selected variable, if any
	pending                 map[string]string // settings chosen before the one that comes with them
	saved                   bool              // the field holds the variable's value as it was, which nobody has touched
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
	mode := ""
	if d.Name == "" {
		mode = "name"
	}
	return &editor{palette: palette{dark: true}, data: data, draft: d, mode: mode, width: 80, height: 24}
}

// formRow is one line of the form.
type formRow struct{ kind, key, label string }

const (
	rowVariables = "variables"
	rowSetting   = "setting"
	rowFolder    = "folder"
	rowAdd       = "add"
	rowSave      = "save"
)

// rows are the variables, each setting the context has, the folder, a way to add another, and save.
func (m *editor) rows() []formRow {
	out := []formRow{{kind: rowVariables, label: "variables"}}
	for _, s := range m.settings() {
		if _, has := m.draft.Values[s.Key]; has { // one set to nothing is there on purpose
			out = append(out, formRow{rowSetting, s.Key, s.Label})
		}
	}
	return append(out, formRow{rowFolder, "folder", "folder"}, formRow{kind: rowAdd, label: "+ add"}, formRow{kind: rowSave})
}

func (m *editor) settings() []EditSetting {
	if m.data == nil {
		return nil
	}
	return m.data.Settings()
}

func (m *editor) setting(key string) EditSetting {
	for _, s := range m.settings() {
		if s.Key == key {
			return s
		}
	}
	return EditSetting{Key: key, Label: key}
}

// goTo moves to the row of a kind, and a key when it has one.
func (m *editor) goTo(kind, key string) {
	m.row = max(0, slices.IndexFunc(m.rows(), func(r formRow) bool { return r.kind == kind && r.key == key }))
}

// set takes a value into the draft; remove takes a setting out, with what means nothing without it.
func (m *editor) set(key, value string) { m.draft.Values[key], m.draft.Changes[key] = value, value }

func (m *editor) remove(key string) {
	for _, k := range append([]string{key}, m.setting(key).With...) {
		if _, had := m.draft.Values[k]; had || k == key {
			delete(m.draft.Values, k)
			m.draft.Changes[k] = ""
		}
	}
}

func (m *editor) Init() tea.Cmd { return tea.RequestBackgroundColor }
func (m *editor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case tea.PasteMsg:
		return m.paste(msg.Content)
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
				m.input, m.variable, m.saved = "", "", false
				if m.pick.cursor < len(names) {
					m.variable = names[m.pick.cursor]
					m.saved = m.draft.Values["env."+m.variable]+m.draft.Values["secrets."+m.variable] != ""
				}
				m.mode = "variable"
			default:
				m.startVariable(msg.Text)
			}
		case "variable":
			if k == "esc" {
				m.mode, m.input = "", ""
				break
			}
			if k == "enter" && m.saved {
				m.mode, m.input = "", ""
				m.goTo(rowAdd, "")
				break
			}
			if k == "backspace" && m.saved {
				m.saved = false
				break
			}
			if k == "tab" && m.saved {
				break // nothing typed yet to keep secret
			}
			if k == "enter" || k == "tab" {
				name, value, other := m.variableInput()
				if other != "" {
					break // the field already explains whose value it takes
				}
				if !plugins.IsVariable(name) {
					m.problem = "Use NAME=value, like APP_ENV=dev"
					break
				}
				if value == "" { // nothing to keep secret, and a keychain stores no empty value
					m.stage(name, "", false)
					break
				}
				// A line made with a password holds none itself: the contexts file keeps it as the line.
				if k != "tab" && (madeLine(name, value) || !holdsSecret(name, value)) && m.draft.Values["secrets."+name] == "" {
					m.stage(name, value, false)
					break
				}
				m.mode = "secret"
			} else {
				before := m.input
				m.typeKey(msg)
				m.saved = m.saved && m.input == before
			}
		case "secret", "plain":
			switch {
			case k == "esc":
				if m.mode == "plain" {
					m.mode = "secret"
				} else {
					m.mode = "variable"
				}
			case k == "n" && m.mode == "secret":
				m.mode = "plain"
			case k == "y" || k == "enter" || k == "p" && m.mode == "plain":
				name, value, _ := m.variableInput()
				m.stage(name, value, k != "p")
			case printable(msg.Text) != "":
				m.problem = "Use the keys below to choose"
			}
		case "pick":
			if k == "esc" {
				m.mode = ""
				m.pick, m.pending = nil, nil
				break
			}
			if k == "enter" && m.pick.cursor < 0 {
				break
			}
			before := m.pick.filter
			if m.pick.handle(msg) {
				value := m.pick.chosen
				if m.pickKey == "" { // the list of what can be added
					for _, s := range m.settings() {
						if s.Label == value {
							m.openPick(s.Key)
							break
						}
					}
					break
				}
				if value == "" {
					m.remove(m.pickKey)
					m.pick, m.mode = nil, ""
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
				if then := m.setting(m.pickKey).Then; then != "" {
					m.pending = map[string]string{m.pickKey: value}
					m.openPick(then)
					break
				}
				for key, chosen := range m.pending {
					m.set(key, chosen)
				}
				m.set(m.pickKey, value)
				m.pick, m.pending, m.mode = nil, nil, ""
				if m.pickKey == "folder" {
					m.goTo(rowSave, "")
				} else {
					m.goTo(rowAdd, "") // there may be more to add
				}
			}
			// No tool has "=" in its name: a variable is being typed into the list of tools.
			if m.pick != nil && m.pickKey == "" && strings.Contains(m.pick.filter, "=") {
				m.startVariable(m.pick.filter)
				m.pick = nil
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
				m.row = min(len(m.rows())-1, m.row+1)
			case "delete", "backspace":
				if r := m.rows()[m.row]; r.kind == rowSetting || r.kind == rowFolder {
					m.remove(r.key)
				}
			case "enter":
				switch r := m.rows()[m.row]; r.kind {
				case rowSave:
					if m.data != nil {
						if err := m.data.Save(m.draft); err != nil {
							m.problem = err.Error()
							break
						}
					}
					m.done = true
					return m, tea.Quit
				case rowVariables:
					m.mode, m.input, m.variable, m.saved = "variable", "", "", false
					if len(m.variableNames()) > 0 {
						m.mode = "variables"
						m.pick = &picker{}
					}
				case rowAdd:
					m.openAdd()
				default:
					m.openPick(r.key)
				}
			default:
				m.startVariable(msg.Text) // no letter is a command here: typing is another variable
			}
		}
	}
	return m, nil
}

// paste takes pasted text where the typing would go. More than one line is refused rather than run
// together, and nothing pasted is read as a key.
func (m *editor) paste(content string) (tea.Model, tea.Cmd) {
	text := strings.TrimRight(content, "\r\n") // a copied line often ends in one
	list := m.mode == "pick" && m.pickKey == ""
	onForm := m.mode == "" || m.mode == "variables"
	m.problem = ""
	switch {
	case m.mode == "secret" || m.mode == "plain":
		m.problem = "Use the keys below to choose"
	case strings.ContainsAny(text, "\r\n") && (onForm || list || m.mode == "variable"):
		m.problem = "Paste one variable at a time"
	case onForm:
		m.startVariable(text)
	case m.mode == "variable" || m.mode == "name":
		if text = printable(text); text != "" {
			m.input, m.saved = m.input+text, false
		}
	default:
		return m.Update(tea.KeyPressMsg{Text: printable(text)})
	}
	return m, nil
}

func (m *editor) startVariable(text string) {
	if text = printable(text); strings.TrimSpace(text) != "" {
		m.mode, m.input, m.variable, m.saved = "variable", text, "", false
	}
}

// cutAssignment splits NAME=value, also as a script or a notes file has it: after export, with spaces
// around the =, and then with the value in quotes. A plain NAME=value is taken exactly as typed.
func cutAssignment(line string) (name, value string, ok bool) {
	left, value, ok := strings.Cut(line, "=")
	name = strings.TrimSpace(left)
	if after, export := strings.CutPrefix(name, "export "); export {
		name = strings.TrimSpace(after)
	}
	if !ok || name == left && strings.TrimSpace(value) == value {
		return name, value, ok
	}
	value = strings.TrimSpace(value)
	if len(value) > 1 && (value[0] == '"' || value[0] == '\'') && strings.IndexByte(value[1:], value[0]) == len(value)-2 {
		value = value[1 : len(value)-1]
	}
	return name, value, ok
}

// A selected variable takes either a bare value or its own assignment.
func (m *editor) variableInput() (name, value, other string) {
	typed, right, assignment := cutAssignment(m.input)
	if m.variable == "" {
		if !assignment {
			return "", "", ""
		}
		return typed, right, ""
	}
	switch {
	case assignment && typed == m.variable:
		return m.variable, right, ""
	// A key that ends in = is padded, not an assignment.
	case !assignment || strings.Trim(right, "= ") == "" || !m.readsAsName(typed):
		return m.variable, m.input, ""
	}
	return m.variable, "", typed
}

// readsAsName says whether what comes before an = is meant as a variable. In lower case that takes an
// underscore or a name the context has: a connection string begins with host= or Server=.
func (m *editor) readsAsName(text string) bool {
	upper := strings.ToUpper(text)
	return plugins.IsVariable(text) || plugins.IsVariable(upper) &&
		(strings.Contains(text, "_") || slices.Contains(m.variableNames(), upper))
}

// otherHint says why the field of one variable does not take what reads as another. What is typed there
// is drawn only when it cannot be a secret of that variable: stored says it is kept in the keychain.
func otherHint(name, other string, stored bool) string {
	switch {
	case strings.EqualFold(name, other):
		return "Names are upper case here. Type " + name + "= or just the value."
	case stored || holdsSecret(name, other):
		return "This reads as another variable. Press esc to choose it, or type " + name + "= first to keep all of it."
	}
	return other + " is a different variable. Press esc to choose or add it."
}

// madeLine says whether a value is made with others and holds no secret of its own.
func madeLine(name, value string) bool { return Refers(name, value) && NoSecretBeside(value) }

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
	m.goTo(rowAdd, "")
}

// holdsSecret says whether what is typed for a variable may be a secret: it is then not drawn, and asked
// about. Only what is plainly none is let through: by its name, and a value that reads as an address of the
// web or of mail, words, a path or a number, with no key in any piece of it.
func holdsSecret(name, value string) bool {
	if value == "" {
		return false
	}
	words := strings.Split(strings.ToUpper(name), "_")
	if plugins.NamesNoSecret(name) {
		words = nil // the value can still give it away
	}
	for _, word := range words {
		if slices.Contains(secretWords, word) || strings.Contains(word, "PASS") || strings.Contains(word, "PWD") || strings.Contains(word, "CRED") ||
			strings.HasSuffix(word, "KEY") || strings.HasPrefix(word, "KEY") || strings.HasSuffix(word, "AUTH") {
			return true // DBPASS and MASTERKEY as well: to ask about a MONKEY costs one key
		}
	}
	if plugins.LooksSecret(name) || holdsKey(value) {
		return true
	}
	if isFolder(value) {
		return false
	}
	if knownKey.MatchString(value) || !plainValue.MatchString(value) && !emailAddress(value) || mixedWord(value) {
		return true
	}
	return slices.ContainsFunc(run.FindAllString(value, -1), long)
}

// long says whether a run of letters and digits is too long, or too mixed, to be a word.
func long(s string) bool {
	return len(s) >= 20 || len(s) >= 8 && hasDigit(s) && strings.IndexFunc(s, unicode.IsLetter) >= 0
}

func hasDigit(s string) bool { return strings.IndexFunc(s, unicode.IsDigit) >= 0 }

// holdsKey says whether any piece of a value has a key's shape or reads as random, in a folder or not: a
// key may hold a slash, and begin with one.
func holdsKey(value string) bool {
	value = macTemp.ReplaceAllString(mktemp.ReplaceAllString(value, "${1}${2}"), "")
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == ' ' }) {
		// The prefix alone is also how folders are named, like npm-cache or sk-SK.
		if knownKey.MatchString(part) && (liveKey.MatchString(part) || slices.ContainsFunc(run.FindAllString(part, -1), long)) {
			return true
		}
	}
	return slices.ContainsFunc(run.FindAllString(value, -1), random)
}

// random says whether a run of letters and digits reads as made by a machine: broken into many short
// pieces, as w·Jalr·X·Utn·FEMI is, or long hexadecimal or base32. A name is a few words and a number.
func random(s string) bool {
	if len(s) < 8 {
		return false
	}
	n := pieces(version.ReplaceAllString(s, "v"))
	switch {
	case n >= 5 && 3*n > len(s):
		return true
	case len(s) >= 32 && (s == strings.ToLower(s) || s == strings.ToUpper(s)):
		return true
	case len(s) < 16 || !hasDigit(s) || strings.IndexFunc(s, unicode.IsLetter) < 0:
		return false
	}
	// Capitals, small letters and digits together need fewer pieces to tell.
	mixed := strings.ToLower(s) != s && strings.ToUpper(s) != s
	return hexadecimal.MatchString(s) || strings.ToUpper(s) == s || mixed && n >= 6 && 4*n > len(s)
}

// pieces counts the words and numbers of a run: MacBookPro2019 is Mac, Book, Pro and 2019.
func pieces(s string) int {
	r := []rune(s)
	n := 1
	for i := 1; i < len(r); i++ {
		a, b := r[i-1], r[i]
		if unicode.IsDigit(a) != unicode.IsDigit(b) || unicode.IsLower(a) && unicode.IsUpper(b) ||
			unicode.IsUpper(a) && unicode.IsUpper(b) && i+1 < len(r) && unicode.IsLower(r[i+1]) {
			n++
		}
	}
	return n
}

// isFolder says whether a value is a path as a person writes one: from the home folder or this one,
// or from a folder this machine has at its root. A generated key can begin with a slash, so a slash
// alone is not enough, and an address with a sign-in or a query in it is no folder.
func isFolder(value string) bool {
	if strings.ContainsAny(value, ":=?@") {
		return false
	}
	if strings.HasPrefix("$HOME/", value) {
		return true // $ is no character of plain text: without this it is hidden until the slash
	}
	for _, start := range []string{"~/", "./", "../", "$HOME/"} {
		if strings.HasPrefix(value, start) {
			return true
		}
	}
	rest, fromRoot := strings.CutPrefix(value, "/")
	top, _, deeper := strings.Cut(rest, "/")
	if !fromRoot || !deeper || top == "" {
		return false
	}
	info, err := os.Stat("/" + top)
	return err == nil && info.IsDir()
}

// mixedWord says whether a value is one word with capitals, small letters and digits, as many passwords
// are: Sunny-Day-2024. What has a space, a slash or a dot reads as words, a path or a host.
func mixedWord(value string) bool {
	return !strings.ContainsAny(value, " /.") && strings.IndexFunc(value, unicode.IsUpper) >= 0 &&
		strings.IndexFunc(value, unicode.IsLower) >= 0 && strings.IndexFunc(value, unicode.IsDigit) >= 0
}

// emailAddress says whether a value is one address and nothing else, as addresses are written in a file:
// in small letters, with a common ending and no digits among the letters of its domain. A password that
// holds an @ and a dot, like p@ss.word or pa@ssw0rd.com, is none.
func emailAddress(value string) bool {
	m := address.FindStringSubmatch(value)
	return m != nil && !slices.ContainsFunc(strings.Split(m[1], "."), func(part string) bool {
		return strings.IndexFunc(part, unicode.IsDigit) >= 0 && strings.IndexFunc(part, unicode.IsLetter) >= 0
	})
}

var (
	address     = regexp.MustCompile(`^[a-z0-9._+-]{2,}@((?:[a-z0-9-]+\.)+)(?:[a-z]{2,3}|info|shop|studio|online|email|agency|example|test|local)$`)
	secretWords = []string{"PW", "PAT", "PIN", "OTP", "SALT", "SEED", "COOKIE", "SESSION", "DSN", "WEBHOOK", "CERT", "SIGNATURE", "JWT", "BEARER"}
	knownKey    = regexp.MustCompile(`^((sk|pk|rk|gh[a-z]|github_pat|glpat|xox[a-z]|npm|hf|whsec|pypi)[-_]|AKIA|ASIA|eyJ)`)
	plainValue  = regexp.MustCompile(`^((https?|wss?):/{0,2}|(https?|wss?)://[\w.-]*(:\d{0,5})?(/[\w./-]*)?|[\w ./~,+-]*|[\w.-]+:\d{0,5}(/[\w./-]*)?)$`)
	run         = regexp.MustCompile(`[A-Za-z0-9]+`)
	liveKey     = regexp.MustCompile(`^(sk|pk|rk)[-_](live|test|proj|ant|svcacct)[-_]`)
	version     = regexp.MustCompile(`[vV][0-9]{1,2}$`) // one word at the end of a name, as in BackupsV2
	hexadecimal = regexp.MustCompile(`^([0-9a-f]+|[0-9A-F]+)$`)
	// A Mac's temporary folder, whole or as far as it is typed: its name is random and no key.
	macTemp = regexp.MustCompile(`^(/private)?/var/folders/[0-9a-z_+]{2}/([0-9a-z_+]{30}/[TC0](/|$)|[0-9a-z_+]{0,30}(/[TC0]?)?$)`)
	// What mktemp puts after the dot of a name there, as in tmp.Xa81kQpR: too short to be a key.
	mktemp = regexp.MustCompile(`^((?:/private)?(?:/tmp|/var/folders/[0-9a-z_+]{2}/[0-9a-z_+]{30}/T)/[\w-]+\.)[0-9A-Za-z]{0,10}(/|$)`)
)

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
		maps.Copy(values, m.pending)
		items, err = m.data.Choices(key, values)
		if err != nil {
			m.problem = err.Error()
		}
	}
	if m.draft.Values[key] != "" && m.pending == nil { // there is something to take out
		items = append(items, Item{Note: "none"})
	}
	m.pickKey, m.mode = key, "pick"
	m.pick = &picker{name: key, items: items, custom: true, secret: m.setting(key).Secret}
	m.pick.refilter()
	m.safePick()
}

// openAdd lists the settings the context does not have yet.
func (m *editor) openAdd() {
	var items []Item
	for _, s := range m.missing() {
		items = append(items, Item{Value: s.Label, Note: s.Help})
	}
	m.pickKey, m.mode, m.pick = "", "pick", &picker{items: items}
	m.pick.refilter()
}

func (m *editor) View() tea.View {
	w := max(1, m.width)
	inner := max(1, w-7)
	name := m.draft.Name
	if m.mode == "name" {
		name = m.input + "▏"
	}
	rows := []string{" " + m.grey("━━━") + " " + m.cyan("●"), "     " + m.grey("━━━"), "", "  " + m.cyan("┃") + "  " + bold(clip(name, inner)), "  " + m.cyan("┃")}
	var vars []string
	for k := range m.draft.Values {
		if strings.HasPrefix(k, "env.") || strings.HasPrefix(k, "secrets.") {
			name := strings.TrimPrefix(strings.TrimPrefix(k, "env."), "secrets.")
			vars = append(vars, name+"="+m.shown(k))
		}
	}
	slices.Sort(vars)
	form := m.rows()
	labelW := 11
	for _, r := range form {
		labelW = max(labelW, min(ansi.StringWidth(r.label)+2, 20))
	}
	room := max(1, inner-labelW-2)
	said := strings.Join(vars, "  ")
	if ansi.StringWidth(said) > room {
		said = fmt.Sprintf("%d variables", len(vars))
		if len(vars) == 1 {
			said = "1 variable"
		}
	}
	// With more settings than the screen has lines for, the rows around the current one are shown.
	most := max(3, m.height-13)
	first := min(max(0, m.row-most+2), max(0, len(form)-most))
	for i, r := range form {
		if i < first || i >= first+most {
			continue
		}
		var v string
		switch r.kind {
		case rowVariables:
			v = said
		case rowAdd:
			v = dim(m.canAdd(room))
		case rowSave:
			v = "save"
		case rowFolder:
			v = m.draft.Values["folder"]
		default:
			if v = m.shown(r.key); v == "" {
				v = dim("none")
			}
		}
		if v == "" {
			v = dim("━━━━━━━━━━━━")
		}
		mark := "  "
		if i == m.row && m.mode == "" {
			mark = m.cyan("▸ ")
		}
		rows = append(rows, "  "+m.cyan("┃")+"  "+mark+dim(pad(clip(r.label, labelW-1), labelW))+clip(v, room))
	}
	for len(rows) < 13 {
		rows = append(rows, "")
	}
	var problems []string
	if m.problem != "" {
		for _, line := range strings.Split(ansi.Wrap(plugins.HideInText(m.problem), max(1, w-8), ""), "\n") {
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
		name, value, other := m.variableInput()
		if name != "" || strings.Contains(shown, "=") {
			stored := m.draft.Values["secrets."+name] != ""
			address := ""
			if m.saved && !stored {
				value = m.shown("env." + name)
				if m.data != nil {
					address = m.data.Address("env."+name, m.draft.Values)
				}
			}
			// An @ is not drawn past while it is typed, though an address is plain: it may turn out a password.
			typedAt := !m.saved && strings.Contains(value, "@")
			if address != "" {
				value = address
			} else if other != "" || (m.saved || value != "") && (stored || !madeLine(name, value) && (typedAt || holdsSecret(name, value))) {
				value = "••••"
			} else if at := OpenSignIn(value); at >= 0 && !m.saved && !madeLine(name, value) {
				value = value[:at] + "••••"
			}
			shown = name + "=" + value
		} else if at := OpenSignIn(shown); at >= 0 && (!strings.Contains(shown[at:], ":") || holdsSecret("", strings.Split(shown[at:], ":")[0])) {
			shown = shown[:at] + "••••"
		} else {
			shown = plugins.HideTyped("", shown)
		}
		if shown == "" {
			shown = dim("NAME=value")
		}
		rows = append(rows, "    Which variable?", "    › "+clip(shown, w-8)+"▏")
		if m.saved {
			rows = append(rows, "    enter keeps it; type to replace it, backspace to clear")
		}
		if other != "" {
			stored := m.draft.Values["secrets."+name] != ""
			for line := range strings.SplitSeq(ansi.Wrap(otherHint(name, other, stored), max(1, w-8), ""), "\n") {
				rows = append(rows, "    "+m.yellow(line))
			}
		}
		help = "enter next   tab keep it secret   esc back"
	case "secret":
		rows = append(rows, "    Keep this value secret?", "    The value will be stored in the keychain.")
		help = "enter secret   n plain text   esc back"
	case "plain":
		rows = append(rows, "    Use plain text?", "    Anyone with the file can read it.")
		help = "enter secret   p plain text   esc back"
	case "pick":
		title := m.setting(m.pickKey).Ask
		switch {
		case m.pickKey == "":
			title = "What else belongs to this context?"
		case m.pickKey == "folder":
			title = "Which folder?"
		case title == "":
			title = "What should " + m.setting(m.pickKey).Label + " be?"
		}
		rows = append(rows, "    "+title, "    › "+clip(m.pick.typed(), w-8)+"▏")
		if s := m.setting(m.pickKey); m.pickKey != "" && s.Ask == "" && s.What != "" {
			rows = append(rows, "    "+dim(clip(s.What, w-8)))
		}
		rows = append(rows, problems...)
		start := max(0, m.pick.cursor-4)
		column := 0
		for i := start; i < min(start+5, len(m.pick.shown)); i++ {
			column = max(column, ansi.StringWidth(plugins.HidePasswords(m.pick.name, m.pick.items[m.pick.shown[i]].Value))+2)
		}
		for i := start; i < min(start+5, m.pick.options()); i++ {
			mark := "  "
			if i == m.pick.cursor {
				mark = m.cyan("▸ ")
			}
			value := "use " + m.pick.typed()
			if i < len(m.pick.shown) {
				it := m.pick.items[m.pick.shown[i]]
				value = pad(plugins.HidePasswords(m.pick.name, it.Value), column) + dim(plugins.HideInText(it.Note))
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
			text := "No choices yet; type a value"
			if example := m.setting(m.pickKey).Example; example != "" {
				text = "Type it, like " + strings.Trim(example, `"`)
			}
			if m.pickKey == "" {
				text = "Nothing matches"
			}
			rows = append(rows, "    "+text)
		}
		help = "type to filter   enter choose   esc back"
	default:
		switch form[min(m.row, len(form)-1)].kind {
		case rowSave:
			help = "↑↓ choose   enter save & switch   esc cancel"
		case rowSetting:
			help = "↑↓ choose   enter change   delete remove   esc cancel"
		case rowFolder:
			if m.draft.Values["folder"] != "" {
				help = "↑↓ choose   enter change   delete remove   esc cancel"
			}
		case rowAdd:
			help = "type NAME=value   enter add   ↑↓ choose   esc cancel"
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
	v := view(strings.Join(rows, "\n"))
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

// missing are the settings the context does not have: each part first, then the rest of the parts.
func (m *editor) missing() []EditSetting {
	var parts, rest []EditSetting
	for _, s := range m.settings() {
		switch {
		case m.draft.Values[s.Key] != "":
		case s.Extra:
			rest = append(rest, s)
		default:
			parts = append(parts, s)
		}
	}
	return append(parts, rest...)
}

// canAdd names what the context does not have yet, as many as fit.
func (m *editor) canAdd(room int) string {
	var out string
	for _, s := range m.missing() {
		next := strings.TrimPrefix(out+", "+s.Label, ", ")
		if ansi.StringWidth(next) > room-3 {
			return out + ", …"
		}
		out = next
	}
	return out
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
	if first := m.pick.shown; m.pick.custom && len(first) > 0 && aVersion.MatchString(m.pick.filter) && strings.HasPrefix(m.pick.items[first[0]].Value, m.pick.filter+".") {
		m.pick.cursor = len(first) // 22 is a version as it is typed, not the 22.12.0 there is today
		return
	}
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

var aVersion = regexp.MustCompile(`^\d+(\.\d+)*$`)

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
