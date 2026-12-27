package cli

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/secret"
)

func TestSecretPruneHasHelp(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	cmd := a.secretCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"prune", "--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "List stored items") || !strings.Contains(out.String(), "--yes") {
		t.Fatalf("missing prune help: %s", &out)
	}
}

type memorySecrets map[string]string

func (s memorySecrets) Set(item, value string) error { s[item] = value; return nil }
func (s memorySecrets) Get(item string) (string, error) {
	if value, ok := s[item]; ok {
		return value, nil
	}
	return "", secret.ErrNotFound
}
func (s memorySecrets) Delete(item string) error { delete(s, item); return nil }
func (s memorySecrets) Items() ([]string, error) {
	var items []string
	for item := range s {
		items = append(items, item)
	}
	return items, nil
}
func (s memorySecrets) Where() string                    { return "test store" }
func (s memorySecrets) DeleteCommand(item string) string { return "" }

func TestSecretSetRemovesPlaintextCopyAfterStoring(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	a.cfg.Set("violet", "env.MESSAGE", "made-up-plaintext")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	store := memorySecrets{}
	if err := a.storeSecrets("violet", store, [][2]string{{"MESSAGE", "made-up-secret"}}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "made-up-") {
		t.Fatalf("plaintext remains: %s", saved)
	}
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Contexts["violet"].Settings["secrets.MESSAGE"] != "violet/MESSAGE" || store["violet/MESSAGE"] != "made-up-secret" {
		t.Fatalf("secret was not saved: %s", saved)
	}
}

func TestSecretPruneRefusesMissingConfig(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	cmd := a.secretCmd()
	a.cfg.Exists = false
	cmd.SetArgs([]string{"prune"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "restore your config") {
		t.Fatalf("error = %v", err)
	}
}

type refusedSecrets struct{ memorySecrets }

func (refusedSecrets) Set(string, string) error { return errors.New("permission denied") }

func TestSecretSetKeepsPlaintextWhenStoreRefuses(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	a.cfg.Set("violet", "env.MESSAGE", "invented-plaintext")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.storeSecrets("violet", refusedSecrets{}, [][2]string{{"MESSAGE", "invented-secret"}}); err == nil || !strings.Contains(err.Error(), "config was not changed") {
		t.Fatalf("store refusal did not say what was kept: %v", err)
	}
	after, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("file changed on store failure: %s", after)
	}
}

type failSecondSecret struct{ memorySecrets }

func (s failSecondSecret) Set(item, value string) error {
	if strings.HasSuffix(item, "/SECOND") {
		return errors.New("permission denied")
	}
	return s.memorySecrets.Set(item, value)
}

func TestSecretImportFailureNamesItemsAlreadyStored(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	a.cfg.Set("violet", "env.VISIBLE", "invented")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	store := failSecondSecret{memorySecrets{}}
	err = a.storeSecrets("violet", store, [][2]string{{"FIRST", "invented-first"}, {"SECOND", "invented-second"}})
	if err == nil || !strings.Contains(err.Error(), "violet/FIRST is stored") || !strings.Contains(err.Error(), "config was not saved") {
		t.Fatalf("partial import error = %v", err)
	}
	if store.memorySecrets["violet/FIRST"] != "invented-first" {
		t.Fatal("first write was not retained")
	}
	after, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("partial import changed config: %s", after)
	}
}

func TestMissingKeychainErrorEndsAtRepair(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS Keychain preflight")
	}
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	a.cfg.Set("violet", "env.VISIBLE", "invented")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db")
	cmd := a.secretCmd()
	cmd.SetArgs([]string{"set", "MESSAGE", "--context", "violet"})
	err = cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "keychain ~/absent.keychain-db is unavailable") || strings.Contains(err.Error(), "check the store") || strings.Contains(err.Error(), "config was not changed") {
		t.Fatalf("missing keychain error = %v", err)
	}
}

func TestPruneRefusesConfigsWithoutContexts(t *testing.T) {
	for _, text := range []string{"", "contexts: {}\n"} {
		t.Run(text, func(t *testing.T) {
			var out bytes.Buffer
			a := emptyApp(t, &out, t.TempDir())
			var err error
			a.cfg, err = config.Parse(a.cfg.Path, []byte(text))
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db")
			cmd := a.secretCmd()
			cmd.SetArgs([]string{"prune"})
			err = cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "has no contexts") {
				t.Fatalf("prune error = %v", err)
			}
		})
	}
}

func TestLsAndPruneReportUnavailableKeychainWithShortPath(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS Keychain preflight")
	}
	for _, command := range []string{"ls", "prune"} {
		t.Run(command, func(t *testing.T) {
			var out bytes.Buffer
			a := emptyApp(t, &out, t.TempDir())
			a.cfg.Set("violet", "secrets.MESSAGE", "violet/MESSAGE")
			if err := a.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			var err error
			a.cfg, err = config.Load(a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db")
			cmd := a.secretCmd()
			cmd.SetArgs([]string{command})
			err = cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "keychain ~/absent.keychain-db is unavailable") {
				t.Fatalf("%s error = %v; output = %s", command, err, &out)
			}
			if strings.Contains(out.String(), "not found") {
				t.Fatalf("unavailable keychain was called missing items: %s", &out)
			}
		})
	}
}

func TestATemplatedItemNameIsUsedTheWayASwitchReadsIt(t *testing.T) {
	const yaml = "contexts:\n  tpl:\n    secrets: {DB_PASSWORD: '${context}/db'}\n  child:\n    extends: tpl\n"
	store := memorySecrets{"child/db": "zz-child", "old/db": "zz-nobody's"}
	a, out, _ := importFixture(t, yaml, "", store)
	t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db") // nothing here may reach a real one
	secretCommand := func(args ...string) {
		t.Helper()
		out.Reset()
		cmd := a.secretCmd()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("secret %v: %v", args, err)
		}
	}
	if err := a.storeSecrets("tpl", store, [][2]string{{"DB_PASSWORD", "zz-tpl"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := given(t, a, store, "tpl"); err != nil || got["DB_PASSWORD"] != "zz-tpl" {
		t.Fatalf("set stored it where the switch does not read: %v, %v", slices.Sorted(maps.Keys(store)), err)
	}
	secretCommand("ls")
	if !regexp.MustCompile(`✓ tpl +DB_PASSWORD +tpl/db`).MatchString(out.String()) {
		t.Errorf("ls does not find what the switch reads:\n%s", out)
	}
	secretCommand("prune", "--yes")
	if got := slices.Sorted(maps.Keys(store)); !slices.Equal(got, []string{"child/db", "tpl/db"}) {
		t.Errorf("after prune the keychain has %v; both contexts read theirs", got)
	}
	secretCommand("rm", "DB_PASSWORD", "-c", "tpl")
	if got := slices.Sorted(maps.Keys(store)); !slices.Equal(got, []string{"child/db"}) {
		t.Errorf("after rm the keychain has %v", got)
	}
}

func TestAnItemNameThatCannotBeFilledInChangesNothing(t *testing.T) {
	const yaml = "contexts:\n  tpl:\n    secrets: {DB_PASSWORD: '${env.NOT_SET_ANYWHERE}/db'}\n"
	store := memorySecrets{"some/db": "zz-kept"}
	a, _, _ := importFixture(t, yaml, "", store)
	t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db")
	if err := a.storeSecrets("tpl", store, [][2]string{{"DB_PASSWORD", "zz-new"}}); err == nil || !strings.Contains(err.Error(), "NOT_SET_ANYWHERE") {
		t.Errorf("set: %v", err)
	}
	for _, args := range [][]string{{"prune", "--yes"}, {"rm", "DB_PASSWORD", "-c", "tpl"}} {
		cmd := a.secretCmd()
		cmd.SetArgs(args)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "NOT_SET_ANYWHERE") {
			t.Errorf("secret %v: %v", args, err)
		}
	}
	if !maps.Equal(store, memorySecrets{"some/db": "zz-kept"}) {
		t.Errorf("the keychain changed: %v", slices.Sorted(maps.Keys(store)))
	}
	if written, err := os.ReadFile(a.cfg.Path); err != nil || string(written) != yaml {
		t.Errorf("the file changed: %v\n%s", err, written)
	}
}

// Two templates can stand for one item, and a plain name can name it too: rm of one leaves the others
// working.
func TestRmKeepsAFilledInItemAnotherContextReads(t *testing.T) {
	const yaml = "contexts:\n" +
		"  one:\n    env: {KIND: shared}\n    secrets: {DB_PASSWORD: '${env.KIND}/db'}\n" +
		"  two:\n    env: {KIND: shared}\n    secrets: {DB_PASSWORD: '${env.KIND}/db'}\n" +
		"  three:\n    secrets: {DB_PASSWORD: shared/db}\n"
	store := memorySecrets{"shared/db": "zz-shared"}
	a, out, _ := importFixture(t, yaml, "", store)
	t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db")
	for _, step := range []struct{ context, reader string }{{"one", "two"}, {"two", "three"}} {
		a.cfg = nil // each command reads the file again
		if err := a.load(); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		cmd := a.secretCmd()
		cmd.SetArgs([]string{"rm", "DB_PASSWORD", "-c", step.context})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if got, err := given(t, a, store, step.reader); err != nil || got["DB_PASSWORD"] != "zz-shared" {
			t.Fatalf("rm on %s took the item %s reads: %v", step.context, step.reader, err)
		}
		if want := "Kept shared/db in the test store: " + step.reader + " reads it too."; !strings.Contains(out.String(), want) {
			t.Errorf("want %q:\n%s", want, out)
		}
	}
}

// When it cannot be told who reads a filled-in item, it is kept, and the exit status says it is still there.
func TestRmKeepsAFilledInItemWhenItsReadersAreUnknown(t *testing.T) {
	const yaml = "contexts:\n  one:\n    secrets: {DB_PASSWORD: '${context}/db'}\n  other:\n    secrets: {TOKEN: '${env.NOT_SET_ANYWHERE}/db'}\n"
	store := memorySecrets{"one/db": "zz-kept"}
	a, _, _ := importFixture(t, yaml, "", store)
	t.Setenv("COSWITCH_KEYCHAIN", a.home+"/absent.keychain-db")
	cmd := a.secretCmd()
	cmd.SetArgs([]string{"rm", "DB_PASSWORD", "-c", "one"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "one/db is still in the test store") || !strings.Contains(err.Error(), "NOT_SET_ANYWHERE") {
		t.Errorf("rm: %v", err)
	}
	if !maps.Equal(store, memorySecrets{"one/db": "zz-kept"}) {
		t.Errorf("the keychain changed: %v", slices.Sorted(maps.Keys(store)))
	}
}

type unavailableRemovalSecrets struct{ memorySecrets }

func (unavailableRemovalSecrets) Delete(string) error { return errors.New("store unavailable") }

func TestRemovalGroupsStoreFailuresAfterOpen(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	old := map[string]*config.Context{"retired": {Settings: config.Settings{"secrets.A": "retired/A", "secrets.B": "retired/B"}}}
	next := map[string]*config.Context{"kept": {Settings: config.Settings{}}}
	a.openSecrets = func() (secret.Store, error) { return unavailableRemovalSecrets{}, nil }
	if n := a.pruneRemovedSecrets(old, next); n != 0 {
		t.Fatalf("deleted = %d", n)
	}
	want := "Could not clean secrets retired/A, retired/B: store unavailable; retry with `coswitch secret prune`\n"
	if out.String() != want {
		t.Fatalf("output = %q; want %q", out.String(), want)
	}
}

func TestRemovalCleansVariableFromSurvivingContext(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	store := memorySecrets{"desk/TOKEN": "secret", "shared/TOKEN": "shared", "orphan/TOKEN": "orphan"}
	a.openSecrets = func() (secret.Store, error) { return store, nil }
	old := map[string]*config.Context{"desk": {Settings: config.Settings{"secrets.TOKEN": "desk/TOKEN", "secrets.SHARED": "shared/TOKEN"}}}
	next := map[string]*config.Context{"desk": {Settings: config.Settings{}}, "other": {Settings: config.Settings{"secrets.SHARED": "shared/TOKEN"}}}
	if n := a.pruneChangedSecrets(old, next); n != 1 {
		t.Fatalf("deleted %d", n)
	}
	if _, ok := store["desk/TOKEN"]; ok {
		t.Fatal("removed variable's item retained")
	}
	if len(store) != 2 {
		t.Fatalf("unrelated or shared items deleted: %v", store)
	}
}
