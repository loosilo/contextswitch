package ui

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/plugins"
)

// HereData is what Here shows. The cli package provides it.
type HereData interface {
	// Terminal is what this terminal points at now, each lane checked against the terminal itself.
	Terminal() HereTerminal
	// Contexts lists the contexts used last that have no number key (this terminal's own left out)
	// and every context.
	Contexts() (recent, all []HereContext, numbersUnavailable bool)
	// Keep records that the person has been told whose a number key now is.
	Keep(number int)
	// Bring is what switching to a context would bring, with what the terminal has now in Was.
	Bring(context string) HereTerminal
	// Lanes lists the lanes that can be switched alone: Label is the lane, Value what the terminal has.
	Lanes() []HereLane
	// LaneChoices lists what a lane can take: the contexts that set it, then values of its own.
	LaneChoices(lane string) []HereContext
	// Typed is a value typed for a lane that none of its choices is; false for a lane that takes only those.
	Typed(lane, value string) (HereContext, bool)
	// BringLane is this terminal with the lane taken from the choice, with its old value in Was.
	BringLane(lane string, c HereContext) HereTerminal
	// Import says what can make contexts from what this machine has, "" for nothing.
	Import() string
	// CheckName says why a name cannot be a new context, "" when it can.
	CheckName(name string) string
}

// HereTerminal is a column of lanes under a context's name.
type HereTerminal struct {
	Name       string // "" when the terminal has no context
	Production bool   // the context asks why before it is switched to
	Lanes      []HereLane
	Problem    string // why the lanes could not be worked out
	Putback    bool   // a lane differs from the context's, so `r` has something to put back
	Mix        bool   // a lane was switched or taken here, so `s` has something to save
	Update     string // the command that brings what the context says now, "" when the terminal has it
}

// HereLane is one thing a context sets: a variable, a git identity, a cluster, a folder.
type HereLane struct {
	Key   string // the setting behind it, for the cli package
	Label string
	Value string // "" is not set
	// Whole is what Value is a part of, where a password in it is hidden: two lanes that read alike are
	// told apart by it. It is never drawn.
	Whole string
	Empty string // what no value is called; "not set" when empty
	Role  string // dim, after the value: the role on an account
	Was   string // dim, what the terminal has now, when switching would change it
	// Mark takes the place of Was beside a hidden value in the list a switch prints: new, changed or same.
	Mark  string
	Off   bool // changed outside coswitch: the value is amber and has no check
	Check bool // the terminal is as the context says
	// Missing says that what the value points at is not on this machine, or may not do what it says there, as
	// the note tells; coswitch has nothing to put back.
	Missing bool
	Note    string // dim, at the right: "should be X", "7h41m left"
	// Source is where a switched lane's value comes from, dim, before the note: "from acme-prod" or
	// "by hand". It is empty while the terminal is as its context has it.
	Source string
	// Outranked names the variables in the terminal that can make tools ignore this lane, which Ignored
	// says in words; what puts that right is Fix, a coswitch command when one is needed first, then unsetting Unset.
	Outranked []string
	Ignored   string
	Fix       string
	Unset     []string
}

// Unset is the commands that unset names, each at most width cells wide when a name alone fits.
func Unset(names []string, width int) []string {
	var out []string
	for _, name := range names {
		if n := len(out) - 1; n >= 0 && (width <= 0 || len(out[n])+1+len(name) <= width) {
			out[n] += " " + name
		} else {
			out = append(out, "unset "+name)
		}
	}
	return out
}

// HereContext is a context as the lists show it.
type HereContext struct {
	Name       string
	Production bool
	Search     string // more words to find it by: what it sets, an account, a cluster
	Number     int    // its number key, or zero
	Was        string // who had that key before, until the person has been told
	// Kind is "" for a context, and for a value of a lane itself what it is: "workspace", "role".
	Kind string
	// Typed is a value the person typed that no choice has.
	Typed bool
}

const (
	HereActionUse      HereAction = "use"
	HereActionTake     HereAction = "take"
	HereActionLane     HereAction = "lane"
	HereActionReset    HereAction = "reset"
	HereActionSave     HereAction = "save"
	HereActionNew      HereAction = "new"
	HereActionEdit     HereAction = "edit"
	HereActionDiscover HereAction = "discover"
)

// HereAction is the operation chosen in Here. Its zero value means quit.
type HereAction string

// HereResult is what the person asked for on leaving Here.
type HereResult struct {
	Action  HereAction
	Context string // the context to use, edit or take a lane from; the name of a mix to save
	Lane    string // the lane, for take and lane
	Value   string // what a lane is switched to by hand
	Reason  string // why, for a production context or value
}

// Here runs the screen until the person leaves it. A reason given already (coswitch use --reason)
// is offered for a production context, so it is not asked for twice.
func Here(d HereData, reason string) (HereResult, error) {
	m := newHere(d, reason)
	if _, err := tea.NewProgram(m, tea.WithOutput(os.Stderr)).Run(); err != nil {
		return HereResult{}, err
	}
	return m.result, nil
}

type hereMode uint8

const (
	hereMain hereMode = iota
	hereRecent
	hereFind
	herePart
	hereWhy
	hereName
	hereHelp
)

const (
	HereNumberKeys = 5  // the number keys assigned to contexts
	hereWindow     = 5  // rows of a list
	hereLowerRow   = 13 // where context choices start, so changes above them do not make the screen jump
	hereIndent     = 5  // "  ┃  "
)

type here struct {
	palette
	data          HereData
	term          HereTerminal
	recent, all   []HereContext
	numbered      []HereContext
	width, height int
	mode, from    hereMode // from is where the reason came from, to go back to
	query         string
	parts         []HereLane    // what can be switched alone, while one is being chosen
	options       []HereContext // what find lists: every context, or what a lane can take
	lane          string        // the lane find is for, "" for a whole context
	found         []int         // indexes into options
	sel           int           // index into found; -1 when nothing is selected
	top           int           // the first lane line shown, when the lanes do not fit
	picked        HereContext   // what asks why, or is previewed
	why           string
	problem       string // why the name asked for cannot be used
	given         string
	bring         map[string]HereTerminal
	result        HereResult

	numbersUnavailable bool
	asked              int // the number key that said whose it now is, and waits to be pressed again
}

func newHere(d HereData, reason string) *here {
	m := &here{data: d, width: 80, height: 24, given: reason, bring: map[string]HereTerminal{}}
	m.dark = true
	m.term = d.Terminal()
	m.recent, m.all, m.numbersUnavailable = d.Contexts()
	for _, c := range m.all {
		if c.Number != 0 {
			m.numbered = append(m.numbered, c)
		}
	}
	slices.SortFunc(m.numbered, func(a, b HereContext) int { return a.Number - b.Number })
	return m
}

func (m *here) Init() tea.Cmd { return tea.RequestBackgroundColor }

func (m *here) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "pgdown": // lanes that do not fit are paged, in every mode
			m.top += hereWindow
			return m, nil
		case "pgup":
			m.top = max(0, m.top-hereWindow)
			return m, nil
		}
		m.top = 0
		var done bool
		switch m.mode {
		case hereRecent:
			done = m.recentKey(msg.String())
		case hereFind:
			done = m.findKey(msg)
		case herePart:
			m.partKey(msg.String())
		case hereWhy:
			done = m.whyKey(msg)
		case hereName:
			done = m.nameKey(msg)
		case hereHelp:
			if k := msg.String(); k == "esc" || k == "?" || k == "q" || k == "enter" {
				m.mode = hereMain
			}
		default:
			done = m.mainKey(msg.String())
		}
		if done {
			return m, tea.Quit
		}
	}
	return m, nil
}

// mainKey takes a key on the main screen, where a letter is a command. It says whether Here is done.
func (m *here) mainKey(k string) bool {
	asked := m.asked
	m.asked = 0
	switch {
	case k == "esc" && asked != 0: // only the note goes
	case k == "q" || k == "esc":
		return true
	case k == "/" && len(m.all) > 0:
		m.openFind("", m.all)
	case k == "tab" && len(m.recent) > 0:
		m.mode, m.lane = hereRecent, ""
	case k == "l":
		m.openParts()
	case k == "?":
		m.mode = hereHelp
	case k == "s" && m.term.Mix:
		m.mode, m.query, m.problem = hereName, "", ""
	case k == "+":
		m.result = HereResult{Action: HereActionNew}
		return true
	case k == "e" && m.term.Name != "":
		m.result = HereResult{Action: HereActionEdit, Context: m.term.Name}
		return true
	case k == "r" && m.term.Putback:
		m.result = HereResult{Action: HereActionReset, Context: m.term.Name}
		return true
	case k == "i" && len(m.all) == 0 && m.data.Import() != "":
		m.result = HereResult{Action: HereActionDiscover}
		return true
	default:
		for i, c := range m.numbered {
			if k != strconv.Itoa(c.Number) {
				continue
			}
			if c.Was != "" { // a number pressed from memory must not reach another context unsaid
				m.asked = c.Number
				if asked != c.Number || len(m.note()) > m.height-1 { // said first, and only where it can be read
					return false
				}
				m.asked = 0
				m.data.Keep(c.Number)
				m.numbered[i].Was = ""
			}
			m.lane = ""
			return m.choose(c)
		}
	}
	return false
}

func (m *here) recentKey(k string) bool {
	if k == "esc" || k == "tab" || k == "q" {
		m.mode = hereMain
		return false
	}
	for i, c := range m.recent {
		if k == string(rune('a'+i)) {
			return m.choose(c)
		}
	}
	return false
}

// findKey takes a key in the find list, where every character types into the query and only the
// named keys do anything else.
func (m *here) findKey(msg tea.KeyPressMsg) bool {
	switch k := msg.String(); k {
	case "esc":
		if m.lane != "" {
			m.openParts() // back to the parts, where this one was chosen
			break
		}
		m.mode = hereMain
	case "enter":
		if m.sel >= 0 {
			return m.choose(m.options[m.found[m.sel]])
		}
	case "up", "ctrl+p":
		if m.sel > 0 { // from nothing selected, up stays there
			m.sel--
		}
	case "down", "ctrl+n":
		if m.sel < 0 { // from nothing selected, to the first that is not production when there is one
			m.sel = max(0, slices.IndexFunc(m.found, func(i int) bool { return !m.options[i].Production }))
			m.sel = min(m.sel, len(m.found)-1)
		} else if m.sel < len(m.found)-1 {
			m.sel++
		}
	case "backspace":
		if m.query != "" {
			_, n := utf8.DecodeLastRuneInString(m.query)
			m.query = m.query[:len(m.query)-n]
			m.refind()
		}
	case "ctrl+u":
		m.query = ""
		m.refind()
	default:
		if text := printable(msg.Text); text != "" {
			m.query += text
			m.refind()
		}
	}
	return false
}

// whyKey takes a key in the reason field of a production context.
func (m *here) whyKey(msg tea.KeyPressMsg) bool {
	switch k := msg.String(); k {
	case "esc":
		m.mode = m.from
	case "enter":
		if reason := strings.TrimSpace(m.why); reason != "" {
			m.result = m.resultOf(m.picked, reason)
			return true
		}
	case "backspace":
		if m.why != "" {
			_, n := utf8.DecodeLastRuneInString(m.why)
			m.why = m.why[:len(m.why)-n]
		}
	case "ctrl+u":
		m.why = ""
	default:
		m.why += printable(msg.Text)
	}
	return false
}

// choose switches to a context, or asks why first when it is production: no key switches to
// production without the reason.
func (m *here) choose(c HereContext) bool {
	if !c.Production {
		m.result = m.resultOf(c, "")
		return true
	}
	m.from, m.mode, m.picked, m.why = m.mode, hereWhy, c, m.given
	return false
}

// refind lists the contexts that match the query, best first, and selects the first one that is
// not production: a list never opens or filters with production selected.
func (m *here) refind() {
	m.options = slices.DeleteFunc(slices.Clone(m.options), func(c HereContext) bool { return c.Typed })
	if m.lane != "" && m.query != "" && !slices.ContainsFunc(m.options, func(c HereContext) bool { return c.Name == m.query }) {
		if c, ok := m.data.Typed(m.lane, m.query); ok {
			c.Search, c.Typed = m.query, true
			m.options = append(m.options, c)
		}
	}
	words := strings.Fields(strings.ToLower(m.query))
	type hit struct{ i, rank int }
	var hits []hit
	for i, c := range m.options {
		if rank, ok := hereRank(words, c.Name+" "+c.Search+" "+c.Kind); ok {
			hits = append(hits, hit{i, rank})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.rank - b.rank })
	m.found = m.found[:0]
	for _, h := range hits {
		m.found = append(m.found, h.i)
	}
	m.sel = -1
	if m.lane != "" && m.query == "" {
		return // the first of a lane's choices is someone else's: nothing is taken before it is chosen
	}
	for j, i := range m.found {
		if !m.options[i].Production {
			m.sel = j
			break
		}
	}
}

// hereRank says whether every word of the query is in the text, and how well: a whole word beats
// the start of a word, which beats the middle of one ("prod" is inside "nonprod").
func hereRank(words []string, text string) (int, bool) {
	text = strings.ToLower(text)
	parts := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	total := 0
	for _, w := range words {
		best := 3
		for _, p := range parts {
			switch {
			case p == w:
				best = 0
			case strings.HasPrefix(p, w):
				best = min(best, 1)
			case strings.Contains(p, w):
				best = min(best, 2)
			}
		}
		if best == 3 && !strings.Contains(text, w) {
			return 0, false
		}
		total += min(best, 2)
	}
	return total, true
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
}

func (m *here) View() tea.View {
	v := view(strings.Join(m.lines(), "\n"))
	v.AltScreen = true
	return v
}

// lines is the whole screen, none of them wider than the terminal.
func (m *here) lines() []string {
	w := hereWidth(m.width)
	rows := m.header(w)

	// The lanes of the context the screen is about: the terminal's own, or, while one is being
	// chosen, what choosing it would bring.
	shown := m.term
	switch {
	case m.mode == hereFind && m.sel >= 0:
		shown = m.bringing(m.options[m.found[m.sel]])
	case m.mode == hereWhy:
		shown = m.bringing(m.picked)
	}
	colour := m.barColour(shown)
	for _, r := range m.block(shown, w, max(3, m.height-11)) {
		rows = append(rows, "  "+colour("┃")+"  "+r)
	}
	for top := max(hereLowerRow, len(rows)+1); len(rows) < top; {
		rows = append(rows, "")
	}
	for _, r := range m.lower(w, max(2, min(hereWindow, m.height-len(rows)-4))) {
		rows = append(rows, "    "+r)
	}

	// The note goes under the numbers, and takes the last rows when there is no room there: what is
	// cut for height is the screen above it, never the note.
	keys, note := m.keys(), m.note()
	if m.height > 1 {
		rows = rows[:min(len(rows), max(0, m.height-1-len(note)))]
	}
	rows = append(rows, note...)
	for len(rows) < m.height-1 {
		rows = append(rows, "")
	}
	rows = append(rows, keys)
	if m.width > 0 {
		w = min(w, m.width)
	}
	for i, r := range rows {
		rows[i] = clip(r, w)
	}
	return rows
}

// hereWidth is the width Here is drawn at: the terminal's, at most 72 cells so that a wide terminal does
// not spread the lanes away from their values, and at least 30 so that a very narrow one still draws.
func hereWidth(terminal int) int { return max(30, min(terminal, 72)) }

func (m *here) barColour(t HereTerminal) func(string) string {
	switch {
	case t.Production:
		return m.red
	case t.Name == "":
		return m.grey
	case t.Putback:
		return m.yellow
	}
	return m.cyan
}

func (m *here) header(w int) []string {
	n := ""
	if len(m.all) > 0 {
		word := "contexts"
		if len(m.all) == 1 {
			word = "context"
		}
		n = dim(fmt.Sprintf("%d %s", len(m.all), word))
	}
	top := " " + m.grey("━━━") + " " + m.cyan("●")
	gap := strings.Repeat(" ", max(1, w-2-ansi.StringWidth(top)-ansi.StringWidth(n)))
	return []string{top + gap + n, "     " + m.grey("━━━"), ""}
}

// bringing is what choosing c would bring, asked once.
func (m *here) bringing(c HereContext) HereTerminal {
	id := m.lane + "\x00" + c.Kind + "\x00" + c.Name
	t, ok := m.bring[id]
	if !ok {
		if m.lane == "" {
			t = m.data.Bring(c.Name)
		} else {
			t = m.data.BringLane(m.lane, c)
		}
		m.bring[id] = t
	}
	return t
}

// block is a context's name and its lanes, at most limit lines of lanes.
func (m *here) block(t HereTerminal, w, limit int) []string {
	inner := w - hereIndent - 2
	if t.Name == "" && len(t.Lanes) == 0 && t.Problem == "" {
		return []string{dim("No context in this terminal")}
	}
	var rows []string
	switch {
	case t.Name == "":
		rows = []string{dim("No context in this terminal"), "", ""}
	case t.Production:
		rows = []string{m.red(bold(t.Name)), m.red("production"), ""}
	default:
		rows = []string{bold(t.Name), "", ""}
	}
	if t.Problem != "" {
		wrapped := strings.Split(ansi.Wrap(plugins.HideInText(t.Problem), inner, ""), "\n")
		for _, line := range wrapped[:min(3, len(wrapped))] {
			rows = append(rows, m.yellow(line))
		}
		return rows
	}
	labelW := 11
	for _, l := range t.Lanes {
		labelW = max(labelW, min(len(l.Label)+2, 18))
	}
	// "was ..." has a column of its own, after the widest value of the lanes that can show it beside
	// their value. A lane that cannot puts its "was" on the line below.
	wasAt := 0
	for _, l := range t.Lanes {
		if end := hereValueEnd(l, labelW) + 3; l.Was != "" && end+ansi.StringWidth("was "+l.Was) <= inner {
			wasAt = max(wasAt, end)
		}
	}
	var lanes, update []string
	for _, l := range t.Lanes {
		lanes = append(lanes, m.laneLines(l, labelW, wasAt, inner)...)
	}
	// The command is on a line of its own where the two do not fit, so that it can be copied. One too long
	// for that is not cut: `show` prints it whole.
	if t.Update != "" {
		switch said := "To update: " + t.Update; {
		case ansi.StringWidth(said) <= inner:
			update = []string{"", said}
		case ansi.StringWidth(t.Update) <= inner:
			update = []string{"", "To update, run:", t.Update}
		default:
			update = []string{"", "To update, see: coswitch show"}
		}
		limit = max(3, limit-len(update))
	}
	if len(lanes) > limit {
		window := limit - 1
		m.top = min(m.top, len(lanes)-window)
		hint := "pgup pgdn"
		switch {
		case m.top == 0:
			hint = "pgdn"
		case m.top == len(lanes)-window:
			hint = "pgup"
		}
		more := fmt.Sprintf("+%d more  %s", len(lanes)-window, hint)
		lanes = append(append([]string{}, lanes[m.top:m.top+window]...), dim(more))
	}
	return append(append(rows, lanes...), update...)
}

// userAddress is an address with a user in it: scheme://user@host.
var userAddress = regexp.MustCompile(`://[^/?#\s]*@`)

// laneLines is one lane: its label, value and a check at the right, and when the value is going to
// change, what the terminal has now ("was ...", in a column of its own). A note that does not fit
// beside the value goes under it. Nothing wraps: what still does not fit is cut.
func (m *here) laneLines(l HereLane, labelW, wasAt, inner int) []string {
	value := l.Value
	switch {
	case value == "":
		value = dim(l.DisplayValue())
	case l.Off || l.Missing:
		value = m.yellow(value)
	}
	cut := clip
	// It is compared with what it should be, so both ends stay. Not in an address with a user, as a database
	// has: its host comes after the user and tells one database from another, so only the end may go.
	if l.Off && !userAddress.MatchString(l.Value+" "+l.Note) {
		cut = ClipMiddle
	}
	avail := inner - labelW
	check := ""
	if l.Check {
		check = m.green("✓")
	}
	var below []string
	indent := strings.Repeat(" ", labelW)
	if l.Role != "" {
		role := dim(l.Role)
		if m.mode == hereWhy && ansi.StringWidth(value+"  "+role)+ansi.StringWidth(check)+1 > avail {
			below = append(below, indent+clip(role, avail))
		} else {
			value += "  " + role
		}
	}
	fits := func(r string) bool { return ansi.StringWidth(value)+2+ansi.StringWidth(r) <= avail }
	note := dim(l.Note)
	right := check
	if l.Note != "" {
		right = strings.TrimSpace(check + " " + note)
		// "7h41m left" loses its "left" before it leaves the row; only a value that leaves no room for
		// even "7h41m" sends it under the value.
		if short, ok := strings.CutSuffix(l.Note, " left"); ok && !fits(right) && fits(strings.TrimSpace(check+" "+dim(short))) {
			note = dim(short)
			right = strings.TrimSpace(check + " " + note)
		}
		if !fits(right) {
			// What to do follows a semicolon: a note too long for a row breaks there rather than lose it.
			// An address may start further left than the value, by as much as it needs to stay whole.
			before, _, address := strings.Cut(l.Note, "://")
			address = address && l.Off
			said := []string{l.Note}
			if wrong, todo, ok := strings.Cut(l.Note, "; "); ok && ansi.StringWidth(l.Note) > avail {
				said = []string{wrong + ";", todo}
			} else if i := strings.LastIndex(before, " "); i > 0 && ansi.StringWidth(l.Note) > inner && userAddress.MatchString(l.Note) {
				said = []string{l.Note[:i], l.Note[i+1:]} // the words, then the address on a line of its own
			}
			for _, line := range said {
				start := labelW
				if address {
					start = max(0, min(labelW, inner-ansi.StringWidth(line)))
				}
				below = append(below, strings.Repeat(" ", start)+cut(dim(line), inner-start))
			}
			right, note = check, ""
		}
	}
	// The source is shortened before the value or the note is: "from acme-prod", then "acme-prod". When
	// even that does not fit beside the value, it goes under it, whole. The value is never cut for it.
	if l.Source != "" {
		compose := func(src string) string {
			out := check
			if src != "" {
				out = strings.TrimSpace(out + " " + dim(src))
			}
			if note != "" {
				sep := " "
				if src != "" {
					sep = "  "
				}
				out = strings.TrimSpace(out + sep + note)
			}
			return out
		}
		short := strings.TrimPrefix(l.Source, "from ")
		shown := ""
		for _, cand := range []string{l.Source, short} {
			if shown == "" && fits(compose(cand)) {
				shown = cand
			}
		}
		if shown == "" {
			below = append(below, indent+clip(dim(l.Source), avail))
		}
		right = compose(shown)
	}
	inline := false // right is the "was" column, not the edge
	if l.Was != "" {
		was := dim("was " + l.Was)
		if right == "" && hereValueEnd(l, labelW)+3 <= wasAt && wasAt+ansi.StringWidth(was) <= inner {
			right, inline = strings.Repeat(" ", wasAt-labelW-ansi.StringWidth(value))+was, true
		} else {
			below = append(below, indent+clip(was, avail))
		}
	}
	value = cut(value, avail-ansi.StringWidth(right)-1)
	line := dim(pad(clip(l.Label, labelW-1), labelW)) + value
	if inline {
		line += right
	} else if right != "" {
		line += strings.Repeat(" ", max(1, inner-ansi.StringWidth(line)-ansi.StringWidth(right))) + right
	}
	return append(append([]string{line}, below...), m.outrankedLines(l, labelW, inner)...)
}

// outrankedLines says under a lane that variables outrank it and what to run. Each command is one line,
// since a command broken over two cannot be run as copied: they start under the lane's value, or at its
// label when that is too narrow, and one too long even there is left to `coswitch show` to print.
func (m *here) outrankedLines(l HereLane, labelW, inner int) []string {
	if len(l.Outranked) == 0 {
		return nil
	}
	commands := func(avail int) []string {
		if l.Fix != "" {
			return append([]string{l.Fix}, Unset(l.Unset, avail)...)
		}
		return Unset(l.Unset, avail)
	}
	tooWide := func(lines []string, avail int) bool {
		return slices.ContainsFunc(lines, func(c string) bool { return ansi.StringWidth(c) > avail })
	}
	said := l.Ignored + "; run:"
	indent, avail := strings.Repeat(" ", labelW), inner-labelW
	run := commands(avail)
	// Start at the label rather than split a command that fits whole from there.
	if ansi.StringWidth(said) > avail || tooWide(run, avail) || len(commands(inner)) < len(run) {
		indent, avail, run = "", inner, commands(inner)
	}
	if l.Fix != "" { // the names are not all in the commands
		said = strings.Join(l.Outranked, ", ") + " can override it; run:"
	}
	if tooWide(run, avail) {
		said = strings.Join(l.Outranked, ", ") + " can override it; for the command, run:"
		run = []string{"coswitch show"}
	}
	var out []string
	for _, line := range strings.Split(ansi.Wrap(said, avail, ""), "\n") {
		out = append(out, indent+m.yellow(line))
	}
	for _, command := range run {
		out = append(out, indent+command)
	}
	return out
}

// DisplayValue is the value, or what having none is called.
func (l HereLane) DisplayValue() string {
	if l.Value != "" {
		return l.Value
	}
	if l.Empty != "" {
		return l.Empty
	}
	return "not set"
}

// hereValueEnd measures where the lane's displayed value and optional role end, in terminal cells.
func hereValueEnd(l HereLane, labelW int) int {
	end := labelW + ansi.StringWidth(l.DisplayValue())
	if l.Role != "" {
		end += 2 + ansi.StringWidth(l.Role)
	}
	return end
}

// lower is what sits under the lanes: the numbered contexts, a list, or a field.
func (m *here) lower(w, window int) []string {
	switch m.mode {
	case hereRecent:
		var rows []string
		for i, c := range m.recent {
			rows = append(rows, m.cyan(bold(string(rune('a'+i))))+" "+m.contextName(c, false))
		}
		return rows
	case hereFind:
		return m.findLines(window)
	case herePart:
		return m.partLines(window)
	case hereWhy:
		question := "Why are you switching?"
		if m.lane != "" && m.picked.Kind == "" { // a lane taken from a context: say so before it is taken
			question = "Why are you taking " + m.lane + " from " + m.picked.Name + "?"
		}
		return []string{dim(clip(question, w-4)), m.cyan(bold("› ")) + clip(m.why, w-8) + m.cyan("▏")}
	case hereHelp:
		rows := []string{
			m.cyan(bold("l")) + "  " + dim("switch one lane alone; the others stay"),
		}
		if len(m.recent) > 0 {
			rows = append(rows, m.cyan(bold("tab"))+"  "+dim("switch to another you used lately"))
		}
		if m.term.Mix {
			rows = append(rows, m.cyan(bold("s"))+"  "+dim("save this mix as a new context"))
		}
		if m.term.Name != "" {
			rows = append(rows, m.cyan(bold("e"))+"  "+dim("edit this context"))
		}
		if m.term.Putback {
			rows = append(rows, m.cyan(bold("r"))+"  "+dim("put everything back as the context has it"))
		}
		return append(rows, m.cyan(bold("q esc"))+"  "+dim("leave, from the main screen"))
	case hereName:
		rows := []string{dim("Name of the new context"), m.cyan(bold("› ")) + clip(m.query, w-8) + m.cyan("▏")}
		if m.problem != "" {
			rows = append(rows, m.yellow(clip(m.problem, w-6)))
		}
		return rows
	}
	if len(m.all) == 0 {
		return []string{"A context is everything a terminal needs for", "one piece of work: variables, secrets, a git",
			"identity, or which version of a tool.", "In a work folder, run coswitch new."}
	}
	var cells []string
	width := 0
	for _, c := range m.numbered {
		cell := m.cyan(bold(strconv.Itoa(c.Number))) + " " + m.contextName(c, false)
		cells = append(cells, cell)
		width = max(width, ansi.StringWidth(cell)+4)
	}
	per := max(1, (w-6)/max(1, width))
	var rows []string
	if m.numbersUnavailable {
		rows = append(rows, m.yellow("Number keys unavailable"))
	}
	for i := 0; i < len(cells); i += per {
		var row string
		for _, c := range cells[i:min(i+per, len(cells))] {
			row += pad(c, width)
		}
		rows = append(rows, strings.TrimRight(row, " "))
	}
	return rows
}

// note says whose a number key now is, after its first press.
func (m *here) note() []string {
	w := hereWidth(m.width)
	if m.width > 0 {
		w = min(w, m.width)
	}
	var out []string
	for _, c := range m.numbered {
		if c.Number == m.asked {
			said := fmt.Sprintf("%d was %s. Press %d again for %s.", c.Number, c.Was, c.Number, c.Name)
			for _, line := range strings.Split(ansi.Wrap(said, max(1, w-8), ""), "\n") {
				out = append(out, "    "+m.yellow(line))
			}
		}
	}
	return out
}

func (m *here) contextName(c HereContext, selected bool) string {
	name := plugins.HidePasswords("", c.Name) // a value a lane can take may be an address
	if c.Typed {
		name, c.Kind = "use "+name, ""
	}
	if selected {
		name = bold(name)
	}
	if c.Production {
		name = m.red(name) + m.red(bold(" !"))
	}
	if c.Kind != "" {
		name += "  " + dim(c.Kind)
	}
	return name
}

// count is how many of the choices match, the one typed left out.
func (m *here) count() string {
	of, found := len(m.options), len(m.found)
	if of > 0 && m.options[of-1].Typed {
		of, found = of-1, found-1
	}
	return fmt.Sprintf("%d of %d", found, of)
}

func (m *here) findLines(window int) []string {
	prompt := m.cyan(bold("› "))
	if m.lane != "" {
		prompt = dim(m.lane+" ") + prompt
	}
	rows := []string{prompt + plugins.HidePasswords("", m.query) + m.cyan("▏") + "  " + dim(m.count()), ""}
	if len(m.found) == 0 {
		return append(rows, dim("nothing matches"))
	}
	start := max(0, m.sel-window+1)
	for j := start; j < min(start+window, len(m.found)); j++ {
		c := m.options[m.found[j]]
		mark := "  "
		if j == m.sel {
			mark = m.cyan(bold("▸ "))
		}
		rows = append(rows, mark+m.contextName(c, j == m.sel))
	}
	return rows
}

// keys is the line of keys at the bottom, for what can be done now.
func (m *here) keys() string {
	var pairs [][2]string
	switch m.mode {
	case hereRecent:
		keys := "a"
		if len(m.recent) > 1 {
			keys += "–" + string(rune('a'+len(m.recent)-1))
		}
		pairs = [][2]string{{keys, "switch"}, {"esc", "back"}}
	case hereFind:
		switch {
		case m.sel < 0 && len(m.found) > 0:
			pairs = [][2]string{{"↓", "choose"}, {"esc", "back"}}
		case m.sel < 0:
			pairs = [][2]string{{"esc", "back"}}
		case m.options[m.found[m.sel]].Production:
			pairs = [][2]string{{"enter", "confirm"}, {"↑↓", "move"}, {"esc", "back"}}
		default:
			pairs = [][2]string{{"enter", "switch"}, {"↑↓", "move"}, {"esc", "back"}}
		}
	case hereWhy:
		verb := "switch"
		if m.lane != "" && m.picked.Kind == "" {
			verb = "take"
		}
		pairs = [][2]string{{"enter", verb}, {"esc", "back"}}
	case hereName:
		pairs = [][2]string{{"enter", "save"}, {"esc", "back"}}
	case hereHelp:
		pairs = [][2]string{{"esc", "back"}}
	case herePart:
		pairs = [][2]string{{"enter", "choose"}, {"↑↓", "move"}, {"esc", "back"}}
	default:
		switch {
		case len(m.all) == 0:
			pairs = [][2]string{{"+", "new context"}}
			if from := m.data.Import(); from != "" {
				pairs = append(pairs, [2]string{"i", from})
			}
			pairs = append(pairs, [2]string{"q", "quit"})
		default:
			if n := len(m.numbered); n == 1 {
				pairs = append(pairs, [2]string{strconv.Itoa(m.numbered[0].Number), "switch"})
			} else if n > 1 && m.numbered[n-1].Number == n {
				pairs = append(pairs, [2]string{"1–" + strconv.Itoa(n), "switch"})
			}
			pairs = append(pairs, [2]string{"/", "find"})
			if len(m.recent) > 0 {
				pairs = append(pairs, [2]string{"tab", "recent"})
			}
			pairs = append(pairs, [2]string{"l", "one lane"}, [2]string{"+", "new"})
			if m.term.Putback {
				pairs = append(pairs, [2]string{"r", "put back"})
			}
			if m.term.Mix {
				pairs = append(pairs, [2]string{"s", "save"})
			}
			if m.term.Name != "" {
				pairs = append(pairs, [2]string{"e", "edit"})
			}
			pairs = append(pairs, [2]string{"?", "keys"})
		}
	}
	line := func(pairs [][2]string) string {
		var parts []string
		for _, p := range pairs {
			parts = append(parts, m.cyan(bold(p[0]))+" "+dim(p[1]))
		}
		return "  " + strings.Join(parts, "   ")
	}
	// Numbers are drawn beside their contexts. Keep the keys listed in help from crowding out `? keys`.
	if m.mode == hereMain {
		for _, told := range []string{"switch", "one lane", "edit"} {
			if ansi.StringWidth(line(pairs)) > hereWidth(m.width) {
				pairs = slices.DeleteFunc(pairs, func(p [2]string) bool { return p[1] == told })
			}
		}
	}
	return line(pairs)
}
