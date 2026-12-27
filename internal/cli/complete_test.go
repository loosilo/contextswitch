package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/plugins"
)

type keysOnly []plugins.Key

func (keysOnly) Name() string                                { return "infra" }
func (keysOnly) About() string                               { return "" }
func (k keysOnly) Keys() []plugins.Key                       { return k }
func (keysOnly) Apply(*plugins.Input, *plugins.Effect) error { return nil }

// Only the NAME placeholder of env and secrets is left out: a key that merely contains it is a key.
func TestCompletionKeepsKeysContainingNAME(t *testing.T) {
	a := &app{reg: plugins.NewRegistry([]plugins.Plugin{keysOnly{{Name: "CLUSTER_NAME"}, {Name: "DB_NAME"}}})}
	got := strings.Join(a.completeKeysEq(), "\n")
	for _, want := range []string{"infra.CLUSTER_NAME=", "infra.DB_NAME="} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is not offered:\n%s", want, got)
		}
	}
	if strings.Contains(got, ".NAME=") {
		t.Errorf("the NAME placeholder is offered:\n%s", got)
	}
}

// Tab draws its list on the screen: a value that is, or may hold, a password is never in it.
func TestTabOffersNoPasswords(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("COSWITCH_CONFIG", "")
	dir := filepath.Join(home, ".config", "coswitch")
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "plugins", "db.yaml"), "keys:\n  url: {sets: DB_URL}\n  token: {sets: DB_TOKEN}\n", 0o600)
	write(filepath.Join(dir, "plugins", "scripted"), "#!/bin/sh\nprintf 'value\\n'\n", 0o700)
	write(filepath.Join(dir, "config.yaml"), `contexts:
  a:
    env: {PLAIN: shown-nowhere}
    db: {url: "postgres://app:hunter2@db.example/a", token: hunter2}
    scripted: {value: may-be-a-password}
    docker: colima
  b:
    db: {url: "${secrets.DB}", token: other}
    docker: colima
  c:
    db: {url: "https://db.example/c"}
`, 0o600)
	a, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.load(); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string][]string{
		"db.url":         {"https://db.example/c"},
		"db.token":       nil,
		"env.PLAIN":      nil,
		"scripted.value": nil,
		"docker.context": {"colima"},
	} {
		if got := a.knownValues(key); !slices.Equal(got, want) {
			t.Errorf("%s offers %q, want %q", key, got, want)
		}
	}
}

// secret set and rm change one context's own secrets: the terminal's, unless --context says another. The
// names the contexts write are what set takes, never a value or the name of a keychain item.
func TestTabOffersSecretAndVariableNames(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("COSWITCH_CONFIG", "")
	dir := filepath.Join(home, ".config", "coswitch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(`contexts:
  museum:
    env: {DB_NAME: hunter2}
    secrets: {DB_PASS: keychain/item, API_KEY: keychain/key}
  annex:
    extends: museum
    secrets: {ANNEX_KEY: keychain/annex}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	a.state.Context = "museum"
	for flag, want := range map[string][]string{
		"":       {"API_KEY", "DB_PASS"},
		"annex":  {"ANNEX_KEY"}, // what annex inherits is not its own to remove
		"nobody": nil,
	} {
		got, directive := a.completeSecret(&flag)(nil, nil, "")
		if !slices.Equal(got, want) || directive != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("--context %q offers %q (%d), want %q and no file", flag, got, directive, want)
		}
	}
	if got, want := a.variableNames("env", "secrets"), []string{"ANNEX_KEY", "API_KEY", "DB_NAME", "DB_PASS"}; !slices.Equal(got, want) {
		t.Errorf("set is offered %q, want %q", got, want)
	}
}

// A mistake in one context, of the kind that stops every command, takes no name from the others.
func TestTabReadsPastAMistakeElsewhere(t *testing.T) {
	for what, mistake := range map[string]string{
		"a lane nobody has":   "kubernets: {namespace: typo}",
		"a duration mistyped": "expires: soon",
		"a list for a value":  "env: {A: [1]}",
	} {
		t.Run(what, func(t *testing.T) {
			a := appWith(t, `contexts:
  museum:
    env: {DB_NAME: hunter2}
    secrets: {DB_PASS: keychain/item}
    docker: colima
  bakery:
    `+mistake+"\n")
			museum := "mus"
			if got, _ := a.completeSecret(&museum)(nil, nil, ""); !slices.Equal(got, []string{"DB_PASS"}) {
				t.Errorf("secret rm -c mus offers %q, want DB_PASS", got)
			}
			if got, want := a.variableNames("env", "secrets"), []string{"DB_NAME", "DB_PASS"}; !slices.Equal(got, want) {
				t.Errorf("set is offered %q, want %q", got, want)
			}
			if got, want := a.knownValues("docker.context"), []string{"colima"}; !slices.Equal(got, want) {
				t.Errorf("docker offers %q, want %q", got, want)
			}
		})
	}
}

// The only context there is is not the terminal's until it is switched to: secret rm would not take it.
func TestTabOffersNoSecretsWithNoContextSelected(t *testing.T) {
	a := appWith(t, "contexts:\n  museum:\n    secrets: {DB_PASS: keychain/item}\n")
	flag := ""
	if got, _ := a.completeSecret(&flag)(nil, nil, ""); len(got) != 0 {
		t.Errorf("with no context selected, secret rm offers %q", got)
	}
}

// appWith is coswitch in a home whose contexts file is body.
func appWith(t *testing.T, body string) *app {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("COSWITCH_CONFIG", "")
	dir := filepath.Join(home, ".config", "coswitch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	a.state.Context = ""
	return a
}
