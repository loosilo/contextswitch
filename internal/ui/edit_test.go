package ui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/plugins"
	"maps"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
)

func editKeys(m *editor, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k}
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		}
		m.Update(msg)
	}
}

// editRow opens the row of a setting, or adds the setting when the context has none.
func editRow(m *editor, label string) {
	for i, r := range m.rows() {
		if r.label == label {
			m.row = i
			editKeys(m, "enter")
			return
		}
	}
	m.goTo(rowAdd, "")
	editKeys(m, "enter", label, "enter")
}

func TestEditStagesVariablesAndMasksValues(t *testing.T) {
	m := newEditor(EditDraft{}, nil)
	editKeys(m, "local", "enter", "enter", "API_TOKEN=hidden-value", "enter")
	if strings.Contains(m.View().Content, "hidden-value") {
		t.Fatal("value exposed")
	}
	editKeys(m, "y")
	if m.draft.Secrets["API_TOKEN"] != "hidden-value" {
		t.Fatalf("secret not staged: %+v", m.draft)
	}
	if m.done {
		t.Fatal("saved before save selected")
	}
	editKeys(m, "down", "enter")
	if !m.done || m.draft.Name != "local" {
		t.Fatal("explicit save did not finish")
	}
}

// secretTool is a form with one tool, whose variable is named like a secret.
type secretTool struct{ EditData }

func (secretTool) Settings() []EditSetting {
	return []EditSetting{{Key: "openai.name", Label: "openai", Secret: true}}
}
func (secretTool) Choices(string, map[string]string) ([]Item, error) { return nil, nil }
func (secretTool) Validate(string, string, map[string]string) error  { return nil }
func (secretTool) Shown(string, map[string]string) string            { return plugins.Mask }

func TestASecretOfAToolIsNotDrawnWhileItIsTyped(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, secretTool{})
	editRow(m, "openai")
	for _, k := range "hidden" {
		editKeys(m, string(k))
		if s := ansi.Strip(m.View().Content); strings.Contains(s, "› h") || strings.Contains(s, "use h") {
			t.Fatalf("value exposed:\n%s", s)
		}
	}
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "› ••••••") {
		t.Fatalf("nothing shows that something is typed:\n%s", s)
	}
	editKeys(m, "enter")
	if m.draft.Changes["openai.name"] != "hidden" {
		t.Fatalf("draft %+v", m.draft)
	}
	p := &picker{custom: true, secret: true, filter: "hidden"}
	p.refilter()
	if strings.Contains(p.render(), "hidden") {
		t.Fatalf("the list exposes it:\n%s", p.render())
	}
}

// addressForm is a form whose saved variable is an address with its password in the keychain.
type addressForm struct{ editFixture }

const shownAddress = "postgres://app:" + plugins.Mask + "@db.florist.example/shop"

func (addressForm) Shown(string, map[string]string) string   { return shownAddress }
func (addressForm) Address(string, map[string]string) string { return shownAddress }

func TestASavedAddressIsDrawnWhereItIsRetyped(t *testing.T) {
	m := newEditor(EditDraft{Name: "florist", Values: map[string]string{"env.DATABASE_URL": "postgres://app:${DB_PASS}@db.florist.example/shop"}}, addressForm{})
	m.width = 80
	editRow(m, "variables")
	editKeys(m, "enter")
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "› DATABASE_URL="+shownAddress) {
		t.Fatalf("the box does not say which database:\n%s", s)
	}
}

func TestEditCancelDoesNotSave(t *testing.T) {
	m := newEditor(EditDraft{Name: "local", Values: map[string]string{"env.APP_ENV": "dev"}}, nil)
	editKeys(m, "esc")
	if m.done {
		t.Fatal("cancel saved")
	}
}
func TestEditFramesFitAndHonorNoColor(t *testing.T) {
	for _, nc := range []string{"", "1"} {
		t.Setenv("NO_COLOR", nc)
		for w := 40; w <= 120; w++ {
			m := newEditor(EditDraft{Name: strings.Repeat("界", 70), Values: map[string]string{"folder": strings.Repeat("long/", 80)}}, nil)
			m.width = w
			editKeys(m, "enter", "PASSWORD=hidden-value")
			for _, line := range strings.Split(m.View().Content, "\n") {
				if ansi.StringWidth(line) > w {
					t.Fatalf("width %d: %s", w, line)
				}
			}
			if strings.Contains(m.View().Content, "hidden-value") {
				t.Fatal("typing value exposed")
			}
			if nc != "" && strings.Contains(m.View().Content, "\x1b[") {
				t.Fatal("NO_COLOR ignored")
			}
		}
	}
}

func TestEditProductionChoiceIsNeverPreselected(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, editFixture{})
	editRow(m, "AWS")
	if m.pick.cursor != 1 {
		t.Fatalf("production preselected: %d", m.pick.cursor)
	}
	editKeys(m, "prod")
	if m.pick.cursor != -1 {
		t.Fatal("production selected by filtering")
	}
	editKeys(m, "enter")
	if m.draft.Changes["aws.profile"] != "" {
		t.Fatal("entered production without choosing")
	}
	editKeys(m, "down", "enter")
	if m.draft.Changes["aws.profile"] != "harbor-prod/ReadOnly" {
		t.Fatal("explicit production choice lost")
	}
}

type editFixture struct{}

func (editFixture) Names() []string { return nil }
func (editFixture) Settings() []EditSetting {
	return []EditSetting{
		{Key: "git.email", Label: "git", Help: "Who git commits as", Example: "ada@work.example"},
		{Key: "aws.profile", Label: "AWS", Ask: "Which AWS role?", With: []string{"aws.region"}},
		{Key: "aws.region", Label: "AWS region"},
		{Key: "kubernetes.context", Label: "kubectl", Then: "kubernetes.namespace", With: []string{"kubernetes.namespace", "kubernetes.kubectl_namespace"}},
		{Key: "kubernetes.namespace", Label: "namespace"},
		{Key: "kubernetes.kubectl_namespace", Label: "kubectl kubectl_namespace"},
	}
}
func (editFixture) Choices(string, map[string]string) ([]Item, error) {
	return []Item{{Value: "harbor-prod/ReadOnly"}, {Value: "harbor-dev/Developer"}}, nil
}
func (editFixture) Shown(key string, values map[string]string) string { return values[key] }
func (editFixture) Address(string, map[string]string) string          { return "" }
func (editFixture) Save(EditDraft) error                              { return nil }

func TestEditKubeAsksNamespaceBeforeChangingSelection(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, editFixture{})
	editRow(m, "kubectl")
	editKeys(m, "dev", "enter")
	if m.pickKey != "kubernetes.namespace" || len(m.draft.Changes) != 0 {
		t.Fatal("namespace not offered after cluster")
	}
	editKeys(m, "jobs", "enter")
	if m.draft.Changes["kubernetes.context"] != "harbor-dev/Developer" || m.draft.Changes["kubernetes.namespace"] != "jobs" || m.rows()[m.row].kind != rowAdd {
		t.Fatalf("kube draft: %+v row=%d", m.draft, m.row)
	}
}

func TestEditCancellingNamespaceKeepsOriginalPair(t *testing.T) {
	m := newEditor(EditDraft{Name: "local", Values: map[string]string{"kubernetes.context": "old", "kubernetes.namespace": "old-ns"}}, editFixture{})
	editRow(m, "kubectl")
	editKeys(m, "dev", "enter", "esc")
	if len(m.draft.Changes) != 0 || m.draft.Values["kubernetes.context"] != "old" {
		t.Fatalf("partial change retained: %+v", m.draft)
	}
}
func TestEditAcceptsBracketedPaste(t *testing.T) {
	m := newEditor(EditDraft{}, nil)
	m.Update(tea.PasteMsg{Content: "pasted-name"})
	editKeys(m, "enter", "enter")
	m.Update(tea.PasteMsg{Content: "API_TOKEN=pasted-value"})
	editKeys(m, "enter", "y")
	if m.draft.Name != "pasted-name" || m.draft.Secrets["API_TOKEN"] != "pasted-value" {
		t.Fatalf("paste lost: %+v", m.draft)
	}
}

func (editFixture) Validate(string, string, map[string]string) error { return nil }

type refusedFolder struct{ editFixture }

func (refusedFolder) Validate(string, string, map[string]string) error {
	return fmt.Errorf("folder dat: use an absolute path or ~/code/data-lake")
}
func TestEditInvalidFolderStaysInPicker(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, refusedFolder{})
	editRow(m, "folder")
	editKeys(m, "dat", "enter")
	if m.mode != "pick" || m.draft.Changes["folder"] != "" {
		t.Fatalf("invalid folder accepted: %+v", m.draft)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "~/code/data-lake") {
		t.Fatal("folder repair missing")
	}
}

type namespaceFailure struct{ editFixture }

func (namespaceFailure) Choices(key string, values map[string]string) ([]Item, error) {
	if key == "kubernetes.namespace" {
		return nil, fmt.Errorf("could not list the namespaces of rancher-desktop: kubectl is missing from PATH")
	}
	return editFixture{}.Choices(key, values)
}
func TestEditShowsWholeNamespaceFailure(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, namespaceFailure{})
	m.width = 60
	editRow(m, "kubectl")
	editKeys(m, "dev", "enter")
	text := ansi.Strip(m.View().Content)
	if !strings.Contains(text, "kubectl is missing from PATH") {
		t.Fatalf("namespace failure lost its reason:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if ansi.StringWidth(line) > 60 {
			t.Fatal("error wrapped at terminal edge")
		}
	}
}

type kubeSourceFixture struct{ editFixture }

func (kubeSourceFixture) Choices(string, map[string]string) ([]Item, error) {
	return []Item{{Value: "short", Note: "~/.kube/config"}, {Value: "longer-context", Note: "~/clusters.yaml"}}, nil
}
func TestEditAlignsKubeSources(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, kubeSourceFixture{})
	m.width = 60
	editRow(m, "kubectl")
	first, second := -1, -1
	for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if strings.Contains(line, "~/.kube/config") {
			first = ansi.StringWidth(line[:strings.Index(line, "~/.kube/config")])
		}
		if strings.Contains(line, "~/clusters.yaml") {
			second = ansi.StringWidth(line[:strings.Index(line, "~/clusters.yaml")])
		}
	}
	if first < 0 || first != second {
		t.Fatalf("source columns differ: %d != %d", first, second)
	}
}

func TestEditRemovesSelectedVariableWithDelete(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.APP_ENV": "dev", "secrets.TOKEN": "item"}}, nil)
	editKeys(m, "enter")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	if _, ok := m.draft.Values["env.APP_ENV"]; ok {
		t.Fatal("variable retained")
	}
	if !m.draft.Removed["APP_ENV"] {
		t.Fatal("removal not staged")
	}
}
func TestEditNoneTakesOutASettingAndWhatGoesWithIt(t *testing.T) {
	for _, keys := range [][]string{{"enter", "none", "enter"}, {"backspace"}} {
		m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"kubernetes.context": "old", "kubernetes.namespace": "jobs", "git.email": "a@b.example"}}, editFixture{})
		m.goTo(rowSetting, "kubernetes.context")
		for _, k := range keys {
			if k == "backspace" {
				m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
			} else {
				editKeys(m, k)
			}
		}
		_, one := m.draft.Changes["kubernetes.context"]
		_, two := m.draft.Changes["kubernetes.namespace"]
		if m.mode != "" || !one || !two || len(m.draft.Changes) != 2 || len(m.draft.Values) != 1 {
			t.Fatalf("%v: cluster kept, or more than it taken out: %+v", keys, m.draft)
		}
	}
}

func TestEditAddsAnyPart(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk"}, noChoices{})
	if text := ansi.Strip(m.View().Content); !strings.Contains(text, "+ add      git, AWS") {
		t.Fatalf("what can be added is not said:\n%s", text)
	}
	editRow(m, "git")
	if text := ansi.Strip(m.View().Content); !strings.Contains(text, "Type it, like ada@work.example") {
		t.Fatalf("no example of what to type:\n%s", text)
	}
	editKeys(m, "me@home.example", "enter")
	if m.draft.Changes["git.email"] != "me@home.example" || m.rows()[1].label != "git" {
		t.Fatalf("not added: %+v", m.draft)
	}
	editKeys(m, "enter")
	if text := ansi.Strip(m.View().Content); strings.Contains(text, "Who git commits as") {
		t.Fatal("a part the context has is offered again")
	}
}

type noChoices struct{ editFixture }

func (noChoices) Choices(string, map[string]string) ([]Item, error) { return nil, nil }

func TestEditCountsVariablesWhenTheyDoNotFit(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.A": strings.Repeat("a", 50), "env.B": "b"}}, nil)
	m.width = 60
	if !strings.Contains(ansi.Strip(m.View().Content), "2 variables") {
		t.Fatal("count missing")
	}
}

func TestEditRefusedProfileOffersListedRows(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, refusedFolder{})
	editRow(m, "AWS")
	editKeys(m, "typo", "enter")
	if m.pick.filter != "" || len(m.pick.shown) == 0 {
		t.Fatal("repair rows are still filtered away")
	}
}

func TestEditCanAddAfterDeletingTheLastVariable(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.A": "one"}}, nil)
	editKeys(m, "enter")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	editKeys(m, "enter", "B=two", "enter", "n")
	if m.draft.Values["env.B"] != "two" || !m.draft.Removed["A"] {
		t.Fatal("empty list lost removal or cannot add")
	}
}

func TestEditEmptyTerminalSizeDoesNotExposeValues(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"secrets.TOKEN": "private-item"}}, nil)
	m.Update(tea.WindowSizeMsg{Width: 0, Height: 0})
	editKeys(m, "enter")
	if strings.Contains(m.View().Content, "private-item") {
		t.Fatal("secret exposed at zero size")
	}
}

type repairFixture struct{ editFixture }

func (repairFixture) Choices(key string, _ map[string]string) ([]Item, error) {
	if key == "folder" {
		return []Item{{Value: "~"}}, nil
	}
	return []Item{{Value: "default"}, {Value: "local"}}, nil
}
func (repairFixture) Validate(_ string, value string, _ map[string]string) error {
	if value == "locla" || value == "code/data-lake" {
		return fmt.Errorf("refused %s", value)
	}
	return nil
}
func (repairFixture) Suggestion(key, value string, _ map[string]string) string {
	if key == "folder" {
		return "~/code/data-lake"
	}
	return "local"
}
func TestEditRepairIsFirstSelectedAndNotDuplicated(t *testing.T) {
	for _, key := range []string{"aws.profile", "folder"} {
		t.Run(key, func(t *testing.T) {
			m := newEditor(EditDraft{Name: "desk"}, repairFixture{})
			m.openPick(key)
			typed, want := "locla", "local"
			if key == "folder" {
				typed, want = "code/data-lake", "~/code/data-lake"
			}
			for i := 0; i < 2; i++ {
				editKeys(m, typed)
				for m.pick.cursor < len(m.pick.shown) {
					editKeys(m, "down")
				}
				editKeys(m, "enter")
				if m.pick.items[0].Value != want || m.pick.cursor != 0 {
					t.Fatalf("repair not first and selected: %+v cursor %d", m.pick.items, m.pick.cursor)
				}
				count := 0
				for _, it := range m.pick.items {
					if it.Value == want {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("duplicate repairs: %d", count)
				}
			}
			editKeys(m, "enter")
			if m.draft.Changes[key] != want {
				t.Fatalf("enter chose %q, want %q", m.draft.Changes[key], want)
			}
		})
	}
}

func (editFixture) Suggestion(string, string, map[string]string) string { return "" }

type productionRepairFixture struct{ repairFixture }

func (productionRepairFixture) Choices(string, map[string]string) ([]Item, error) {
	return []Item{{Value: "default"}, {Value: "live", Note: "harbor-prod"}}, nil
}
func (productionRepairFixture) Validate(_ string, value string, _ map[string]string) error {
	if value == "lvie" {
		return fmt.Errorf("unknown profile")
	}
	return nil
}
func (productionRepairFixture) Suggestion(string, string, map[string]string) string { return "live" }
func TestEditProductionRepairKeepsMetadataAndRequiresAnExplicitChoice(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk"}, productionRepairFixture{})
	editRow(m, "AWS")
	editKeys(m, "lvie", "enter")
	if m.pick.items[0].Value != "live" || m.pick.items[0].Note != "harbor-prod" {
		t.Fatal("production repair lost metadata")
	}
	if m.pick.cursor != -1 {
		t.Fatal("a repair to production must leave Enter inactive")
	}
	editKeys(m, "enter")
	if m.mode != "pick" {
		t.Fatal("Enter applied a production repair")
	}
	editKeys(m, "down", "enter")
	if m.draft.Changes["aws.profile"] != "live" {
		t.Fatal("explicit production choice lost")
	}
}

func TestEditReplacingACluster(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"kubernetes.context": "old", "kubernetes.kubectl_namespace": "jobs"}}, editFixture{})
	editRow(m, "kubectl")
	editKeys(m, "none", "enter")
	editRow(m, "kubectl")
	editKeys(m, "dev", "enter", "payments", "enter")
	if left, ok := m.draft.Changes["kubernetes.kubectl_namespace"]; !ok || left != "" {
		t.Fatal("choosing a new cluster brought back what went with the old one")
	}
	if m.draft.Changes["kubernetes.namespace"] != "payments" {
		t.Fatal("replacement namespace lost")
	}
}

func TestEditNoRepairSelectsFirstSafeRowWithoutRepeatingHint(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk"}, noRepairFixture{})
	m.openPick("folder")
	editKeys(m, "missing", "enter")
	if m.pick.cursor != 0 {
		t.Fatalf("no repair left Enter without a selected safe row: %d", m.pick.cursor)
	}
	m = newEditor(EditDraft{Name: "desk"}, repairFixture{})
	editRow(m, "AWS")
	editKeys(m, "locla", "enter")
	if strings.Contains(m.problem, "use local") {
		t.Fatal("selected repair repeated in an amber hint")
	}
}

type noRepairFixture struct{ repairFixture }

func (noRepairFixture) Validate(string, string, map[string]string) error {
	return fmt.Errorf("refused folder")
}
func (noRepairFixture) Suggestion(string, string, map[string]string) string { return "" }

func TestEditSettingSetToNothingIsSaidNotBlank(t *testing.T) {
	// The context inherits a kube context and sets it to nothing.
	m := newEditor(EditDraft{Name: "child", Values: map[string]string{"kubernetes.context": ""}}, editFixture{})
	if text := ansi.Strip(m.View().Content); !strings.Contains(text, "kubectl    none") {
		t.Fatalf("cleared row:\n%s", text)
	}
}

// The field of a variable that has a value starts with that value, hidden.
func TestEditKeepsReplacesOrClearsAHiddenValue(t *testing.T) {
	const kept = "nothing staged"
	for _, tt := range []struct {
		name, key string
		keys      []string
		want      string
	}{
		{"untouched", "env.API_TOKEN", []string{"enter"}, kept},
		{"untouched in the keychain", "secrets.API_TOKEN", []string{"enter"}, kept},
		{"left with esc", "env.API_TOKEN", []string{"backspace", "esc"}, kept},
		{"an arrow key is no edit", "env.API_TOKEN", []string{"up", "enter"}, kept},
		{"typed", "env.API_TOKEN", []string{"new", "enter", "n", "p"}, "new"},
		{"typed for the keychain", "secrets.API_TOKEN", []string{"new", "enter", "y"}, "new"},
		{"erased", "env.API_TOKEN", []string{"backspace", "enter"}, ""},
		{"erased in the keychain", "secrets.API_TOKEN", []string{"backspace", "enter"}, ""},
		{"erased, then typed", "env.API_TOKEN", []string{"backspace", "new", "enter", "n", "p"}, "new"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newEditor(EditDraft{Name: "desk", Values: map[string]string{tt.key: "saved"}}, editFixture{})
			editKeys(m, "enter", "enter")
			for _, k := range tt.keys {
				if k == "backspace" {
					m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
					continue
				}
				editKeys(m, k)
			}
			if m.mode != "" {
				t.Fatalf("still asking: %s", m.mode)
			}
			got, staged := m.draft.Changes["env.API_TOKEN"]
			if v, ok := m.draft.Secrets["API_TOKEN"]; ok {
				got, staged = v, true
			}
			if !staged {
				got = kept
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A mask stands for a value: an empty field shows none.
func TestEditFieldShowsAMaskOnlyOverAValue(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.API_TOKEN": "saved"}}, editFixture{})
	field := func() string {
		for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if strings.Contains(line, "› ") {
				return strings.TrimSpace(line)
			}
		}
		return ""
	}
	editKeys(m, "enter", "enter")
	if got := field(); got != "› API_TOKEN=••••▏" {
		t.Errorf("saved: %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := field(); got != "› API_TOKEN=▏" {
		t.Errorf("erased: %q", got)
	}
	editKeys(m, "n")
	if got := field(); got != "› API_TOKEN=••••▏" {
		t.Errorf("typed: %q", got)
	}
}

func TestEditSelectedVariableAcceptsItsNameOrJustTheValue(t *testing.T) {
	for _, tt := range []struct {
		text  string
		paste bool
	}{
		{text: "20"},
		{text: "MIN_COUNT=20"},
		{text: "MIN_COUNT=20", paste: true},
	} {
		t.Run(fmt.Sprintf("%s/paste=%t", tt.text, tt.paste), func(t *testing.T) {
			m := newEditor(EditDraft{Name: "estuary", Values: map[string]string{"env.MIN_COUNT": "10"}}, nil)
			editKeys(m, "enter", "enter")
			if tt.paste {
				m.Update(tea.PasteMsg{Content: tt.text})
			} else {
				for _, c := range tt.text {
					editKeys(m, string(c))
				}
			}
			if field := ansi.Strip(m.View().Content); !strings.Contains(field, "› MIN_COUNT=20▏") {
				t.Errorf("replacement hidden or misread:\n%s", field)
			}
			editKeys(m, "enter", "down", "enter")
			if !m.done || m.draft.Changes["env.MIN_COUNT"] != "20" {
				t.Errorf("saved=%v, changes=%v", m.done, m.draft.Changes)
			}
		})
	}
}

func TestEditSelectedVariableFlagsAnotherAssignmentBeforeAcceptingIt(t *testing.T) {
	m := newEditor(EditDraft{Name: "estuary", Values: map[string]string{"env.MIN_COUNT": "10"}}, nil)
	editKeys(m, "enter", "enter")
	m.Update(tea.PasteMsg{Content: "API_TOKEN=example-private-value"})
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "API_TOKEN is a different variable") || strings.Contains(screen, "example-private-value") {
		t.Errorf("different assignment was not flagged safely:\n%s", screen)
	}
	editKeys(m, "enter", "n", "p")
	if len(m.draft.Changes)+len(m.draft.Secrets) != 0 {
		t.Fatal("accepted a different variable's assignment into the selected value")
	}
}

// A padded key ends in =, and what is before that reads as a name: it is a value, and is never drawn.
func TestEditSelectedVariableTakesAPaddedKeyAsItsValue(t *testing.T) {
	for _, key := range []string{"JBSWY3DPEHPK3PXPJBSWY3DPEE======", "JBSWY3DPEHPK3PXPJBSWY3DPEE=", "KRUGS4ZANFZSA===="} {
		t.Run(key, func(t *testing.T) {
			m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"secrets.TOTP_SECRET": "kept"}}, nil)
			editKeys(m, "enter", "enter")
			m.Update(tea.PasteMsg{Content: key})
			if screen := ansi.Strip(m.View().Content); strings.Contains(screen, strings.TrimRight(key, "=")) || strings.Contains(screen, "different variable") {
				t.Errorf("a key was drawn or read as a name:\n%s", screen)
			}
			editKeys(m, "enter", "enter")
			if m.draft.Secrets["TOTP_SECRET"] != key {
				t.Errorf("not kept whole in the keychain: %v %v", m.draft.Secrets, m.draft.Changes)
			}
		})
	}
}

func TestEditSelectedVariableFlagsWhatReadsAsAnotherName(t *testing.T) {
	for _, tt := range []struct {
		variable, typed, says, hidden string
	}{
		{"MIN_COUNT", "MAX_COUNT=50", "MAX_COUNT is a different variable. Press esc to choose or add it.", ""},
		{"MIN_COUNT", "max_count=50", "max_count is a different variable. Press esc to choose or add it.", ""},
		{"MIN_COUNT", "min_count=20", "Names are upper case here. Type MIN_COUNT= or just the value.", ""},
		{"MIN_COUNT", "JBSWY3DPEHPK3PXPJBSWY3DPEE=x", "type MIN_COUNT= first", "JBSWY3DP"},
		{"MIN_COUNT", "ghp_q8Zr2LmN=x", "type MIN_COUNT= first", "q8Zr2LmN"},
		// What is typed for a secret may be the secret, however much it looks like a name.
		{"API_PASSWORD", "XK9Q=2mf", "type API_PASSWORD= first", "XK9Q"},
	} {
		t.Run(tt.typed, func(t *testing.T) {
			m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env." + tt.variable: "10"}}, nil)
			editKeys(m, "enter", "enter")
			m.Update(tea.PasteMsg{Content: tt.typed})
			screen := ansi.Strip(m.View().Content)
			var words []string
			for line := range strings.SplitSeq(screen, "\n") {
				words = append(words, strings.Fields(strings.Trim(line, " ┃"))...)
			}
			if !strings.Contains(strings.Join(words, " "), tt.says) {
				t.Errorf("missing %q:\n%s", tt.says, screen)
			}
			if tt.hidden != "" && strings.Contains(screen, tt.hidden) {
				t.Errorf("drew %q:\n%s", tt.hidden, screen)
			}
			editKeys(m, "enter", "enter", "tab")
			if len(m.draft.Changes)+len(m.draft.Secrets) != 0 {
				t.Fatalf("taken into %s: %v %v", tt.variable, m.draft.Changes, m.draft.Secrets)
			}
			// Its own name in front keeps the whole of it, on purpose.
			editKeys(m, "ctrl+u", tt.variable+"="+tt.typed, "enter", "enter")
			if got := m.draft.Changes["env."+tt.variable] + m.draft.Secrets[tt.variable]; got != tt.typed {
				t.Errorf("with its own name in front: %q", got)
			}
		})
	}
}

// A connection string begins with a word and =, and is one variable's value.
func TestEditSelectedVariableTakesAConnectionStringAsItsValue(t *testing.T) {
	for _, value := range []string{"host=db.test port=5432", "Server=db.test;Database=survey", "env=prod,team=field"} {
		m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.STORE": "old"}}, nil)
		editKeys(m, "enter", "enter")
		m.Update(tea.PasteMsg{Content: value})
		editKeys(m, "enter", "enter")
		if m.draft.Secrets["STORE"] != value {
			t.Errorf("%q: %v %v\n%s", value, m.draft.Secrets, m.draft.Changes, ansi.Strip(m.View().Content))
		}
	}
}

func TestEditPlainTextForAPossibleSecretRequiresASecondChoice(t *testing.T) {
	for _, answer := range []string{"p", "enter", "esc"} {
		t.Run(answer, func(t *testing.T) {
			m := newEditor(EditDraft{Name: "estuary"}, nil)
			editKeys(m, "API_TOKEN=example-private-value", "enter", "n")
			screen := ansi.Strip(m.View().Content)
			if !strings.Contains(screen, "Use plain text?") || strings.Contains(screen, "example-private-value") {
				t.Errorf("no safe confirmation after n:\n%s", screen)
			}
			editKeys(m, "n")
			m.Update(tea.PasteMsg{Content: "p"})
			if len(m.draft.Changes)+len(m.draft.Secrets) != 0 {
				t.Fatal("repeated n or pasted confirmation staged the value")
			}
			editKeys(m, answer)
			switch answer {
			case "p":
				if m.draft.Changes["env.API_TOKEN"] != "example-private-value" {
					t.Fatal("explicit confirmation did not stage plain text")
				}
			case "enter":
				if m.draft.Secrets["API_TOKEN"] != "example-private-value" || len(m.draft.Changes) != 0 {
					t.Fatal("Enter did not keep the value secret")
				}
			case "esc":
				if len(m.draft.Changes)+len(m.draft.Secrets) != 0 {
					t.Fatal("Escape staged the value")
				}
			}
		})
	}
}

func TestWhatMayBeASecretIsNeitherDrawnNorSavedWithoutAsking(t *testing.T) {
	for typed, secret := range map[string]bool{
		"API_URL=http://localhost:4000": false, "APP_ENV=dev": false, "API_URL=https://staging.client-a.test/v2": false,
		"REGION=eu-west-1": false, "DEBUG=1": false, "LOG_DIR=~/logs/client-a": false, "REDIS=localhost:6379/0": false, "NAME=Ada Lovelace": false,
		"DB_PASS=hunter2hunter": true, "STRIPE_KEY=sk_live_abcdef": true, "STRIPE=sk_live_abcdef": true, "API_TOKEN=abc": true,
		"DATABASE_URL=postgres://ada:pw@db/x": true, "DATABASE_URL=postgres://u:1234/x@h/db": true, "HOOK=https://ada:pw@host/": true,
		"SLACK=https://hooks.example.com/services/T0A1B2C3D/x": true, "WHATEVER=hunter2hunter": true, "X=p@ss!": true,
		"DBPASS=hunter2": true, "SMTPPASS=sunshine": true, "PASSCODE=482913": true, "MASTERKEY=sunshine": true, "CURL_USERPWD=bob:1234": true,
	} {
		m := newEditor(EditDraft{Name: "local"}, nil)
		m.width, m.height = 80, 24
		m.mode, m.input = "variable", typed
		// An @ may still follow an address with nothing after its host, so that one is readable only once entered.
		open := !secret && OpenSignIn(typed) >= 0
		if drawn := strings.Contains(m.View().Content, typed); drawn == (secret || open) {
			t.Errorf("%s drawn: %v", typed, drawn)
		}
		editKeys(m, "enter")
		if asked := m.mode == "secret"; asked != secret {
			t.Errorf("%s asked about: %v", typed, asked)
		}
		if _, value, _ := strings.Cut(typed, "="); open && !strings.Contains(ansi.Strip(m.View().Content), value) {
			t.Errorf("%s not readable after Enter:\n%s", typed, ansi.Strip(m.View().Content))
		}
	}
}

func TestAnyValueCanBeKeptSecret(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, nil)
	m.mode, m.input = "variable", "PLAIN=dev"
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if editKeys(m, "y"); m.draft.Secrets["PLAIN"] != "dev" {
		t.Fatalf("draft %+v", m.draft)
	}
}

func TestAnAddressIsDrawnAllTheWayThroughAsItIsTyped(t *testing.T) {
	for i := range "https://staging.client-a.test:8443/v2" {
		if part := "https://staging.client-a.test:8443/v2"[:i]; holdsSecret("API_URL", part) {
			t.Errorf("%q is hidden", part)
		}
	}
}

func TestAVersionIsTakenAsItIsTyped(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, nil)
	m.mode, m.pick = "pick", &picker{items: []Item{{Value: "22.12.0"}, {Value: "20.1.0"}}, custom: true}
	for typed, want := range map[string]string{"22": "22", "22.12.0": "22.12.0", "20.": "20.1.0"} {
		m.pick.filter = typed
		m.pick.refilter()
		m.safePick()
		m.pick.step(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.pick.chosen != want {
			t.Errorf("typed %s, chose %s, want %s", typed, m.pick.chosen, want)
		}
	}
}

func TestOnlyAValueThatLooksSecretIsAskedAbout(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, nil)
	m.mode, m.input = "variable", "APP_ENV=dev"
	editKeys(m, "enter")
	if m.mode != "" || m.draft.Changes["env.APP_ENV"] != "dev" {
		t.Fatalf("mode %q, draft %+v", m.mode, m.draft)
	}
	m.draft.Values["secrets.PLAIN_NAME"] = "kept" // it is a secret already
	m.mode, m.input = "variable", "PLAIN_NAME=new"
	if editKeys(m, "enter"); m.mode != "secret" {
		t.Fatalf("a secret would be saved in the file: mode %q", m.mode)
	}
}

// The form asks about what the display masks, and not about a folder, a program or a key file.
func TestTheFormAndTheDisplayAgreeOnNames(t *testing.T) {
	for typed, secret := range map[string]bool{
		"MYSQL_PWD=sunshine": true, "COMPOSER_AUTH=sunshine": true, "AZURE_ACCOUNT_SAS=sunshine": true, "GITHUB_PAT=sunshine": true,
		"PWD=/srv/shop": false, "OLDPWD=/srv": false, "GIT_ASKPASS=/usr/bin/ask": false, "SSH_ASKPASS=/usr/bin/ask": false,
		"GIT_SSL_KEY=~/tls/client.pem": false, "VAULT_CLIENT_KEY=~/tls/client.pem": false, "ETCDCTL_KEY=~/tls/client.pem": false,
	} {
		name, value, _ := strings.Cut(typed, "=")
		if got := holdsSecret(name, value); got != secret {
			t.Errorf("%s asked about: %v", typed, got)
		}
	}
}

// Someone who goes on typing gets a variable wherever the form is: a row of it, or the list "+ add"
// opens, where the first "=" says it is no tool that is being looked for.
func TestEditStartsAnotherVariableFromTypingOrPaste(t *testing.T) {
	m := newEditor(EditDraft{Name: "estuary"}, editFixture{})
	editKeys(m, "enter", "MIN_COUNT=10", "enter") // the form is now on "+ add"
	for _, c := range "SURVEY_DATA=~/data/estuary" {
		editKeys(m, string(c))
	}
	editKeys(m, "enter")
	editKeys(m, "enter") // "+ add" opens the list of tools
	for _, c := range "SURVEY_SEASON=winter" {
		editKeys(m, string(c))
	}
	editKeys(m, "enter")
	editKeys(m, "down") // the save row
	m.Update(tea.PasteMsg{Content: "SITE=north\n"})
	editKeys(m, "enter", "enter")
	m.Update(tea.PasteMsg{Content: "TIDE=low"})
	editKeys(m, "enter", "down", "enter")
	want := map[string]string{"env.MIN_COUNT": "10", "env.SURVEY_DATA": "~/data/estuary", "env.SURVEY_SEASON": "winter", "env.SITE": "north", "env.TIDE": "low"}
	if !m.done || !maps.Equal(m.draft.Changes, want) {
		t.Fatalf("saved = %v, changes = %v", m.done, m.draft.Changes)
	}
}

func TestEditHidesASecretTypedIntoTheListOfTools(t *testing.T) {
	m := newEditor(EditDraft{Name: "estuary"}, editFixture{})
	m.goTo(rowAdd, "")
	editKeys(m, "enter")
	for _, c := range "API_TOKEN=abc123def456" {
		editKeys(m, string(c))
		if strings.Contains(m.View().Content, "abc") {
			t.Fatalf("drawn:\n%s", ansi.Strip(m.View().Content))
		}
	}
	if editKeys(m, "enter"); m.mode != "secret" {
		t.Fatalf("not asked about: mode %q", m.mode)
	}
}

func TestEditDrawsAPlainFolderAsItIsTypedAndWhenItIsFilledAgain(t *testing.T) {
	paths := []string{
		"~/data/estuary", "~/data/estuary2026", "~/projects/internationalisation", "~/Noor's shop", "~/données",
		"~/work/client (old)", "~/Dropbox/R&D", "$HOME/data", "/usr/local/estuary2026",
		"~/work/lindgren-bikes", "~/Library/Application Support/Code/User", "/Users/ada/projects/2026-12-survey-final",
		"~/backups/MacBookPro2019Backup", "~/dev/k8s/v1alpha1", "~/dev/EndToEndTests", "~/dev/S3BackupsV2",
		"~/Documents/Invoices-Q3-2026", "~/.config/JetBrains/IntelliJIdea2026.1", "~/clients/McAllisterAndSons/OAuth2Proxy",
		"~/Library/Mobile Documents/com~apple~CloudDocs/Survey", "~/projects/npm-packages-2026-backup", "~/site/locales/sk-SK",
		// A Mac's temporary folder is named at random, and known by its shape, as what mktemp makes there is.
		"/var/folders/by/m9kyfmlx5137rypr2qh4sptr0000gp/T/estuary",
		"/var/folders/by/m9kyfmlx5137rypr2qh4sptr0000gp/T/tmp.Xa81kQpR",
		"/tmp/estuary.oFCmG6Wx/survey.csv", "/tmp/tmp.aZ3kP9qLm2",
	}
	if runtime.GOOS == "darwin" {
		// /private is a Mac's folder: elsewhere a path from there is none, and is asked about.
		paths = append(paths, "/private/tmp/estuary.oFCmG6Wx/survey.csv")
	}
	for _, path := range paths {
		m := newEditor(EditDraft{Name: "estuary"}, nil)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30}) // wide enough that no path here is cut
		editKeys(m, "enter", "SURVEY_DATA=")
		for _, c := range path {
			editKeys(m, string(c))
			if strings.Contains(m.View().Content, "••••") {
				t.Errorf("%s hidden at %q", path, m.input)
				break
			}
		}
		if editKeys(m, "enter"); m.draft.Changes["env.SURVEY_DATA"] != path {
			t.Errorf("%s not saved as plain: mode %q, %v", path, m.mode, m.draft.Changes)
		}
		m.input = ""
		editKeys(m, "esc", "up", "up", "enter", "enter")
		if got := ansi.Strip(m.View().Content); !strings.Contains(got, "› SURVEY_DATA="+path+"▏") {
			t.Errorf("%s hidden when its field is filled again:\n%s", path, got)
		}
	}
}

// A name that asks for hiding still does, whatever the value looks like, and a slash at the start
// alone makes no folder: a generated key can begin with one.
func TestEditStillHidesWhatOnlyLooksLikeAFolder(t *testing.T) {
	for _, typed := range []string{
		"DB_PASSWORD=~/sunshine", "DB_PASS=/usr/sunshine", "X=/wJalrXUtnFEMIK7MDENG", "X=/nowhere-here/bPxRfiCY99",
		"X=~/db?password=sunshine", "X=/tmp/sock:hunter2hunter@db",
	} {
		name, value, _ := strings.Cut(typed, "=")
		if !holdsSecret(name, value) {
			t.Errorf("%s is drawn", typed)
		}
	}
}

// A password may be words with hyphens, each too short to tell: capitals, small letters and digits
// together give it away. What a .env or a form holds that reads alike stays plain.
func TestAWordOfCapitalsSmallLettersAndDigitsIsAskedAbout(t *testing.T) {
	for typed, secret := range map[string]bool{
		"ROOT=Sup3r-Secr3t-Pa55": true, "ADMIN_LOGIN=Sunny-Day-2024": true, "X=stg-yoga-room-7Qx": true,
		"REGION=eu-west-1": false, "LANG=en_US.UTF-8": false, "HOST=Db1.internal.example": false,
		"DATA=/Users/Teo/data2": false, "TITLE=Survey of May 2": false,
	} {
		name, value, _ := strings.Cut(typed, "=")
		if got := holdsSecret(name, value); got != secret {
			t.Errorf("%s asked about: %v", typed, got)
		}
	}
}

func TestEditTellsYouWhenAVariablePasteWouldLoseLines(t *testing.T) {
	m := newEditor(EditDraft{Name: "estuary"}, editFixture{})
	editKeys(m, "enter", "MIN_COUNT=10")
	m.Update(tea.PasteMsg{Content: "\nOFFSET=2"})
	if !strings.Contains(m.View().Content, "Paste one variable at a time") || m.input != "MIN_COUNT=10" {
		t.Fatalf("paste was not refused intact:\n%s", ansi.Strip(m.View().Content))
	}
	editKeys(m, "enter", "enter") // into the list of tools
	m.Update(tea.PasteMsg{Content: "A=1\nB=2"})
	if !strings.Contains(m.View().Content, "Paste one variable at a time") || m.mode != "pick" {
		t.Fatalf("paste into the list was not refused:\n%s", ansi.Strip(m.View().Content))
	}
}

// A sender address is what a client rings about. It is plain when it is one address and nothing else, and
// the name does not say otherwise.
func TestOnlyAPlainEmailAddressUnderAnInnocentNameIsNotAskedAbout(t *testing.T) {
	for typed, secret := range map[string]bool{
		"MAIL_FROM=shop@bakery.example": false, "SMTP_USER=noreply@yoga-room.studio": false,
		"ADMIN_EMAIL=first.last+shop@mail.co.uk": false, "REPLY_TO=john99@acme.com": false,
		// The name decides first.
		"MAIL_PASSWORD=shop@bakery.example": true, "SMTP_AUTH=shop@bakery.example": true, "API_TOKEN=shop@bakery.example": true,
		// Passwords that hold an @ and a dot.
		"X=p@ss.word": true, "X=P@ssw0rd.com": true, "X=Sunny@Day.com": true, "X=summer@beach.house": true,
		"X=pa@ssw0rd.com": true, "X=pa@ss.w0rd": true, "X=se!cret@mail.com": true, "X=pa@ss@word.com": true,
		"X=tr0ub4dor3@horse.com": true, "X=correcthorsebatterystaple@mail.com": true,
		// More than an address.
		"TO=a.one@x.example, b.two@x.example": true, "FROM=Shop <shop@bakery.example>": true,
		"X=shop@bakery.example:hunter": true, "X=user@host": true,
	} {
		name, value, _ := strings.Cut(typed, "=")
		if got := holdsSecret(name, value); got != secret {
			t.Errorf("%s asked about: %v", typed, got)
		}
	}
}

// While it is typed, what follows an @ may still turn out a password: it is not drawn until it is in.
func TestAnAddressIsSavedPlainAndNotDrawnHalfTyped(t *testing.T) {
	m := newEditor(EditDraft{Name: "bakery"}, nil)
	editKeys(m, "enter", "MAIL_FROM=")
	for _, c := range "pa@ss.word!" {
		editKeys(m, string(c))
		if strings.Contains(m.View().Content, "pa@") {
			t.Fatalf("drawn at %q", m.input)
		}
	}
	m = newEditor(EditDraft{Name: "bakery"}, nil)
	editKeys(m, "enter", "MAIL_FROM=shop@bakery.example", "enter")
	if m.mode == "secret" || m.draft.Changes["env.MAIL_FROM"] != "shop@bakery.example" {
		t.Fatalf("mode %q, changes %v", m.mode, m.draft.Changes)
	}
}

// A key that looks like a folder is a key: by its shape, or by a piece that reads as random. It is asked
// about, under a name that says nothing.
func TestAKeyThatLooksLikeAFolderIsAskedAbout(t *testing.T) {
	for _, value := range []string{
		// A shape.
		"~/sk-live-abcDEF123456", "~/.keys/sk-proj-abcdefgh", "/usr/AKIAIOSFODNN7EXAMPLE", "./eyJhbGciOiJIUzI1NiJ9",
		"$HOME/ghp_fixture123456",
		// A piece that reads as random: letters alone, hex, base32, mixed.
		"/wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		"/tmp/xT9qLm2Vb7Rk4Wp1Zc8N", "/tmp/e7a4c2df9650621d1a0096c52fd5f142", "~/JBSWY3DPEHPK3PXP2QZW",
		"$HOME/keys/qzXvTrBnMkLpWsDf", "/var/folders/by/m9kyfmlx5137rypr2qh4sptr0000gp/T/xT9qLm2Vb7Rk4Wp1Zc8N",
		// What mktemp appends is short: a longer piece after a dot, or a key before one, is still a key.
		"/tmp/tmp.xT9qLm2Vb7Rk4Wp1Zc8N", "/tmp/xT9qLm2Vb7Rk4Wp1Zc8N.Xa81kQpR",
	} {
		if !holdsSecret("SURVEY_DATA", value) {
			t.Errorf("%s is drawn", value)
		}
	}
}

// Made-up keys: base64 as AWS's secret keys are, which may begin with a slash, and tokens put in a folder.
func TestFewRandomKeysPassForFoldersOrWords(t *testing.T) {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	random := rand.New(rand.NewPCG(1, 2))
	for _, c := range []struct {
		before, of string
		n          int
		most       float64 // of 20000
	}{
		{"/", letters + "+/", 39, 0.001}, {"/", letters + "+/", 31, 0.003}, {"~/", letters, 40, 0.001},
		{"/tmp/", letters, 24, 0.01}, {"/tmp/", "0123456789abcdef", 32, 0},
	} {
		drawn := 0
		for range 20000 {
			value := []byte(c.before)
			for range c.n {
				value = append(value, c.of[random.IntN(len(c.of))])
			}
			if !holdsSecret("X", string(value)) {
				drawn++
			}
		}
		if share := float64(drawn) / 20000; share > c.most {
			t.Errorf("%s and %d random characters: %.2f%% drawn", c.before, c.n, 100*share)
		}
	}
}

// A line out of a script or a notes file, typed or pasted over a value, gives the value: with export,
// with spaces around the =, and quoted as a script quotes it.
func TestEditReadsALineAsAScriptWritesIt(t *testing.T) {
	for _, line := range []string{
		"export MIN_COUNT=20", "MIN_COUNT = 20", "MIN_COUNT =20", "MIN_COUNT= 20", "  export  MIN_COUNT = 20  ",
		`export MIN_COUNT="20"`, "export MIN_COUNT='20'", `MIN_COUNT = "20"`,
	} {
		for _, paste := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/paste=%t", line, paste), func(t *testing.T) {
				m := newEditor(EditDraft{Name: "estuary", Values: map[string]string{"env.MIN_COUNT": "10"}}, nil)
				editKeys(m, "enter", "enter")
				if paste {
					m.Update(tea.PasteMsg{Content: line})
				} else {
					editKeys(m, "backspace")
					for _, c := range line {
						editKeys(m, string(c))
					}
				}
				if field := ansi.Strip(m.View().Content); !strings.Contains(field, "› MIN_COUNT=20▏") {
					t.Errorf("hidden or misread:\n%s", field)
				}
				editKeys(m, "enter", "down", "enter")
				if !m.done || m.draft.Changes["env.MIN_COUNT"] != "20" || len(m.draft.Secrets) != 0 {
					t.Errorf("saved=%v, changes=%v, secrets=%v", m.done, m.draft.Changes, m.draft.Secrets)
				}
			})
		}
	}
}

func TestEditAddsAVariableFromAnExportLine(t *testing.T) {
	m := newEditor(EditDraft{Name: "estuary"}, nil)
	m.Update(tea.PasteMsg{Content: "export TIDE = low"})
	editKeys(m, "enter", "down", "enter")
	if !m.done || m.draft.Changes["env.TIDE"] != "low" {
		t.Errorf("saved=%v, changes=%v\n%s", m.done, m.draft.Changes, ansi.Strip(m.View().Content))
	}
}

func TestEditRefusesAnotherVariableHoweverItIsWritten(t *testing.T) {
	for _, line := range []string{"export MAX_COUNT=50", "MAX_COUNT = 50"} {
		m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.MIN_COUNT": "10"}}, nil)
		editKeys(m, "enter", "enter")
		m.Update(tea.PasteMsg{Content: line})
		if screen := ansi.Strip(m.View().Content); !strings.Contains(screen, "MAX_COUNT is a different variable") {
			t.Errorf("%s:\n%s", line, screen)
		}
		editKeys(m, "enter", "enter", "tab")
		if len(m.draft.Changes)+len(m.draft.Secrets) != 0 {
			t.Errorf("%s was taken: %v %v", line, m.draft.Changes, m.draft.Secrets)
		}
	}
}

// What was hidden stays hidden in these spellings too, at every key.
func TestEditDrawsNoSecretInAScriptLine(t *testing.T) {
	for _, tt := range []struct{ key, value, line, hidden string }{
		{"env.API_PASSWORD", "old-one", "export API_PASSWORD = XK9Q2mfZ", "XK9"},
		{"env.API_PASSWORD", "old-one", `export API_PASSWORD="XK9Q2mfZ"`, "XK9"},
		{"env.API_PASSWORD", "old-one", "XK9Q = 2mf", "XK9"},
		// A name kept in the keychain: what is typed for it may be it, however much it looks like a name.
		{"secrets.LOGIN", "item", "Correct_Horse = battery", "Correct"},
		{"secrets.LOGIN", "item", "correct_horse=battery", "correct"},
		{"secrets.LOGIN", "item", "export LOGIN = battery-staple", "battery"},
	} {
		m := newEditor(EditDraft{Name: "desk", Values: map[string]string{tt.key: tt.value}}, nil)
		editKeys(m, "enter", "enter", "backspace")
		for i, c := range tt.line {
			editKeys(m, string(c))
			// Before its = or its space the text is a value still, and a secret's is dots from the first key.
			if screen := ansi.Strip(m.View().Content); strings.Contains(screen, tt.hidden) {
				t.Errorf("%q drew %q after %q:\n%s", tt.line, tt.hidden, tt.line[:i+1], screen)
				break
			}
		}
	}
}
