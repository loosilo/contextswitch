package ui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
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
func TestEditStagesVariablesAndMasksValues(t *testing.T) {
	m := newEditor(EditDraft{}, nil)
	editKeys(m, "local", "enter", "down", "down", "enter", "API_TOKEN=hidden-value", "enter")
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
			editKeys(m, "down", "down", "enter", "PASSWORD=hidden-value")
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
	editKeys(m, "enter")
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
func (editFixture) Choices(string, map[string]string) ([]Item, error) {
	return []Item{{Value: "harbor-prod/ReadOnly"}, {Value: "harbor-dev/Developer"}}, nil
}
func (editFixture) Shown(key string, values map[string]string) string { return values[key] }
func (editFixture) Save(EditDraft) error                              { return nil }

func TestEditKubeAsksNamespaceBeforeChangingSelection(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, editFixture{})
	editKeys(m, "down", "enter", "dev", "enter")
	if m.pickKey != "kubernetes.namespace" || m.row != 1 {
		t.Fatal("namespace not offered after cluster")
	}
	editKeys(m, "jobs", "enter")
	if m.draft.Changes["kubernetes.context"] != "harbor-dev/Developer" || m.draft.Changes["kubernetes.namespace"] != "jobs" || m.row != 2 {
		t.Fatalf("kube draft: %+v row=%d", m.draft, m.row)
	}
}

func TestEditCancellingNamespaceKeepsOriginalPair(t *testing.T) {
	m := newEditor(EditDraft{Name: "local", Values: map[string]string{"kubernetes.context": "old", "kubernetes.namespace": "old-ns"}}, editFixture{})
	editKeys(m, "down", "enter", "dev", "enter", "esc")
	if len(m.draft.Changes) != 0 || m.draft.Values["kubernetes.context"] != "old" {
		t.Fatalf("partial change retained: %+v", m.draft)
	}
}
func TestEditAcceptsBracketedPaste(t *testing.T) {
	m := newEditor(EditDraft{}, nil)
	m.Update(tea.PasteMsg{Content: "pasted-name"})
	editKeys(m, "enter", "down", "down", "enter")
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
	editKeys(m, "down", "down", "down", "enter", "dat", "enter")
	if m.mode != "pick" || m.row != 3 || m.draft.Changes["folder"] != "" {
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
	editKeys(m, "down", "enter", "dev", "enter")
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
	editKeys(m, "down", "enter")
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
	editKeys(m, "down", "down", "enter")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	if _, ok := m.draft.Values["env.APP_ENV"]; ok {
		t.Fatal("variable retained")
	}
	if !m.draft.Removed["APP_ENV"] {
		t.Fatal("removal not staged")
	}
}
func TestEditNoneClearsWholeKubeLane(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"kubernetes.context": "old", "kubernetes.namespace": "jobs"}}, nil)
	editKeys(m, "down", "enter", "none", "enter")
	if m.mode != "" || m.draft.Changes["kubernetes.context"] != "" || m.draft.Values["kubernetes.namespace"] != "" {
		t.Fatalf("lane retained: %+v", m.draft)
	}
	if len(m.draft.Changes) != 1 {
		t.Fatal("form staged individual kubectl keys instead of its lane")
	}
}
func TestEditCountsVariablesWhenTheyDoNotFit(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.A": strings.Repeat("a", 50), "env.B": "b"}}, nil)
	m.width = 60
	if !strings.Contains(ansi.Strip(m.View().Content), "2 variables") {
		t.Fatal("count missing")
	}
}

func TestEditRefusedProfileOffersListedRows(t *testing.T) {
	m := newEditor(EditDraft{Name: "local"}, refusedFolder{})
	editKeys(m, "enter", "typo", "enter")
	if m.pick.filter != "" || len(m.pick.shown) == 0 {
		t.Fatal("repair rows are still filtered away")
	}
}

func TestEditCanAddAfterDeletingTheLastVariable(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"env.A": "one"}}, nil)
	editKeys(m, "down", "down", "enter")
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
	editKeys(m, "down", "down", "enter")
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
	editKeys(m, "enter", "lvie", "enter")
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

func TestEditKeepsLaneClearIntentWhenChoosingAReplacement(t *testing.T) {
	m := newEditor(EditDraft{Name: "desk", Values: map[string]string{"kubernetes.context": "old", "kubernetes.kubectl_namespace": "jobs"}}, editFixture{})
	editKeys(m, "down", "enter", "none", "enter", "up", "enter", "dev", "enter", "payments", "enter")
	if !m.draft.ClearedLanes["kubernetes"] {
		t.Fatal("choosing a replacement lost lane-clear intent")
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
	editKeys(m, "enter", "locla", "enter")
	if strings.Contains(m.problem, "use local") {
		t.Fatal("selected repair repeated in an amber hint")
	}
}

type noRepairFixture struct{ repairFixture }

func (noRepairFixture) Validate(string, string, map[string]string) error {
	return fmt.Errorf("refused folder")
}
func (noRepairFixture) Suggestion(string, string, map[string]string) string { return "" }

func TestEditKubectlNoneIsSaidNotBlank(t *testing.T) {
	row := func(m *editor) string {
		for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if strings.Contains(line, "kubectl") {
				return line
			}
		}
		return ""
	}
	if got := row(newEditor(EditDraft{Name: "local"}, nil)); strings.Contains(got, "none") {
		t.Fatalf("untouched row: %q", got)
	}
	// Cleared in the file: the context inherits a kube context and sets it to nothing.
	if got := row(newEditor(EditDraft{Name: "child", Values: map[string]string{"kubernetes.context": ""}}, nil)); !strings.Contains(got, "none") {
		t.Fatalf("cleared row: %q", got)
	}
	m := newEditor(EditDraft{Name: "local"}, nil)
	editKeys(m, "down", "enter", "enter") // the only choice is "none"
	if got := row(m); !strings.Contains(got, "none") {
		t.Fatalf("chosen none: %q", got)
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
		{"typed", "env.API_TOKEN", []string{"new", "enter", "n"}, "new"},
		{"typed for the keychain", "secrets.API_TOKEN", []string{"new", "enter", "y"}, "new"},
		{"erased", "env.API_TOKEN", []string{"backspace", "enter"}, ""},
		{"erased in the keychain", "secrets.API_TOKEN", []string{"backspace", "enter"}, ""},
		{"erased, then typed", "env.API_TOKEN", []string{"backspace", "new", "enter", "n"}, "new"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newEditor(EditDraft{Name: "desk", Values: map[string]string{tt.key: "saved"}}, editFixture{})
			editKeys(m, "down", "down", "enter", "enter")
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
	editKeys(m, "down", "down", "enter", "enter")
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
