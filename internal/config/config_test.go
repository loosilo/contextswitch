package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sample = `# my contexts
contexts:
  base:
    description: shared
    kubernetes:
      context: acme-dev/api   # the dev cluster
      namespace: orders
  dev:
    extends: base
    confirm: true
    expires: 30m
    versions:
      python: "3.11"
`

func TestResolveFollowsExtends(t *testing.T) {
	c, err := Parse("config.yaml", []byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	ctx, s, err := c.Resolve("dev")
	if err != nil {
		t.Fatal(err)
	}
	if s["kubernetes.namespace"] != "orders" || s["versions.python"] != "3.11" {
		t.Errorf("settings = %v", s)
	}
	if !ctx.Confirm || ctx.Expires.Minutes() != 30 || ctx.Description != "" {
		t.Errorf("context = %+v", ctx)
	}
}

func TestErrorsNameTheLine(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"contexts:\n  dev:\n    kubernetes: payments\n", "config.yaml:3: dev.kubernetes must be a map of keys"},
		{"contexts:\n  dev:\n    extends: nope\n", "dev extends \"nope\", which is not a context"},
		{"contexts:\n  a:\n    extends: b\n  b:\n    extends: a\n", "extends itself"},
		{"contexts:\n  dev:\n    expires: soon\n", "config.yaml:3: dev.expires must be a duration"},
		{"context:\n  dev: {}\n", "unknown key \"context\""},
	} {
		_, err := Parse("config.yaml", []byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want %q", tc.yaml, err, tc.want)
		}
	}
}

func TestSetKeepsCommentsAndQuotesVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(sample), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c.Set("base", "kubernetes.namespace", "payments")
	c.Set("dev", "versions.python", "3.10")
	c.Set("new", "aws.profile", "acme/ReadOnly")
	c.Unset("dev", "versions.python")
	c.Set("dev", "versions.node", "20")
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	out := string(b)
	for _, want := range []string{"# my contexts", "# the dev cluster", "namespace: payments", `node: "20"`, "aws:\n      profile: acme/ReadOnly"} {
		if !strings.Contains(out, want) {
			t.Errorf("saved file lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "python") {
		t.Errorf("python was not removed:\n%s", out)
	}
}

func TestDiscoverSessionsAreRememberedBesideRegions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(sample+"discover:\n  regions: [eu-west-1] # where clusters are\n"), 0o600)
	c, _ := Load(path)
	c.SetDiscoverSessions([]string{"acme", "other org"})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Sessions, ",") != "acme,other org" || strings.Join(c.Regions, ",") != "eu-west-1" {
		t.Errorf("read back sessions %q and regions %q from:\n%s", c.Sessions, c.Regions, b)
	}
	if !strings.Contains(string(b), "# where clusters are") {
		t.Errorf("the comment on regions is gone:\n%s", b)
	}
}

func TestDiscoverOfferedKeepsEachAccountsRolesAndNamesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(sample+"discover:\n  offered:\n    \"111111111111\": [Admin] # acme-dev\n"), 0o600)
	c, _ := Load(path)
	c.AddDiscoverOffered([]Offered{
		{Key: "111111111111", Label: "acme-dev", Roles: []string{"Admin", "ReadOnly"}},
		{Key: "012345678901", Label: "acme-prod", Roles: []string{"ReadOnly"}},
	})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(c.Offered); got != "map[012345678901:[ReadOnly] 111111111111:[Admin ReadOnly]]" {
		t.Errorf("read back %s from:\n%s", got, b)
	}
	if !strings.Contains(string(b), `"111111111111": [Admin, ReadOnly] # acme-dev`) || !strings.Contains(string(b), `"012345678901": [ReadOnly] # acme-prod`) {
		t.Errorf("an account is not on one line with its name:\n%s", b)
	}
}

// An earlier discover kept accounts, and a cluster's account, without their roles: they count
// as seen with all their roles, and stay so when the list becomes a map.
func TestDiscoverOfferedReadsTheListOfAccountsAnEarlierDiscoverWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(sample+"discover:\n  offered:\n    - \"111111111111\" # acme-dev\n    - \"012345678901/api\" # acme-prod/api\n"), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	roles, ok := c.Offered["012345678901"]
	if len(c.Offered) != 2 || !ok || roles != nil {
		t.Fatalf("offered %#v", c.Offered)
	}
	c.AddDiscoverOffered([]Offered{{Key: "222222222222", Label: "acme-staging", Roles: []string{"Admin"}}})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(path); err != nil {
		t.Fatal(err)
	}
	if roles, ok := c.Offered["111111111111"]; !ok || roles != nil || len(c.Offered) != 3 {
		t.Errorf("after a save: %#v", c.Offered)
	}
}

func TestSaveRefusesWhatWouldNotReadBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(sample), 0o600)
	c, _ := Load(path)
	c.SetContextKey("dev", "extends", "missing")
	if err := c.Save(); err == nil {
		t.Fatal("saved a config that extends a missing context")
	}
	b, _ := os.ReadFile(path)
	if string(b) != sample {
		t.Error("the file changed after a refused save")
	}
}

func TestMissingFileIsEmpty(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil || c.Exists || len(c.Contexts) != 0 {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func resolver(name string) (string, error) {
	switch name {
	case "namespace", "kubernetes.namespace":
		return "kubernetes.namespace", nil
	case "context.name":
		return "", errors.New("no such setting")
	}
	if strings.Contains(name, ".") {
		return name, nil
	}
	return "", errors.New(name + " is not a setting. Did you mean namespace?")
}

func TestExpand(t *testing.T) {
	env := func(k string) (string, bool) { return map[string]string{"HOME": "/home/me"}[k], k == "HOME" }
	got, err := Expand(Settings{
		"kubernetes.namespace": "payments",
		"env.A":                "${kubernetes.namespace}",
		"env.B":                "${namespace}-${context}",
		"env.C":                "${env.B} at ${HOME}",
		"env.D":                "$${literal}",
	}, "dev", resolver, env)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"env.A": "payments", "env.B": "payments-dev", "env.C": "payments-dev at /home/me", "env.D": "${literal}"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestExpandErrors(t *testing.T) {
	env := func(string) (string, bool) { return "", false }
	for _, tc := range []struct {
		s    Settings
		want string
	}{
		{Settings{"env.A": "${env.B}", "env.B": "${env.A}"}, "refers to itself"},
		{Settings{"env.A": "${namspace}"}, "env.A uses ${namspace}: namspace is not a setting. Did you mean namespace?"},
		{Settings{"env.A": "${namespace"}, "without a closing }"},
		{Settings{"env.E": "${aws.profile}"}, "env.E uses ${aws.profile}, which is not set"},
	} {
		if _, err := Expand(tc.s, "", resolver, env); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.s, err, tc.want)
		}
	}
}

func TestFolderIsAContextKeyThatExtendingContextsInherit(t *testing.T) {
	c, err := Parse("config.yaml", []byte("contexts:\n  api:\n    folder: ~/code/api\n  api-staging:\n    extends: api\n  web:\n    folder: ~/code/web\n    extends: api\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"api": "~/code/api", "api-staging": "~/code/api", "web": "~/code/web"} {
		ctx, _, err := c.Resolve(name)
		if err != nil || ctx.Folder != want {
			t.Errorf("%s folder = %q, %v; want %q", name, ctx.Folder, err, want)
		}
	}
	if _, err := Parse("config.yaml", []byte("contexts:\n  api:\n    folder: {a: b}\n")); err == nil || !strings.Contains(err.Error(), "api.folder must be a single value") {
		t.Errorf("a folder that is a map: %v", err)
	}
}

func TestSetContextKeyWritesAndRemovesAFolder(t *testing.T) {
	c, _ := Parse("config.yaml", []byte(sample))
	c.SetContextKey("dev", "folder", "~/code/api")
	b, err := c.Bytes()
	if err != nil || !strings.Contains(string(b), "folder: ~/code/api") {
		t.Fatalf("%v\n%s", err, b)
	}
	c.SetContextKey("dev", "folder", "")
	if b, _ = c.Bytes(); strings.Contains(string(b), "folder") {
		t.Errorf("folder was not removed:\n%s", b)
	}
}

func TestDefaultPathFollowsChosenHomeButEnvironmentWins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("COSWITCH_CONFIG", "")
	target := filepath.Join(home, "dotfiles", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("contexts: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(Dir(home), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(Dir(home), "config.yaml")); err != nil {
		t.Fatal(err)
	}
	if got := DefaultPath(home); got != target {
		t.Fatalf("got %s, want %s", got, target)
	}
	t.Setenv("COSWITCH_CONFIG", "explicit.yaml")
	if got := DefaultPath(home); got != "explicit.yaml" {
		t.Fatal(got)
	}
}

func TestResolvingNoContextIsAnErrorNotAPanic(t *testing.T) {
	c := &Config{Path: "config.yaml", Contexts: map[string]*Context{}}
	if _, _, err := c.Resolve(""); err == nil {
		t.Fatal("Resolve(\"\") returned no error")
	}
}

func TestClearOverridesInheritedSettingsAndFolder(t *testing.T) {
	c, err := Parse("test.yaml", []byte("contexts:\n  base:\n    folder: /tmp\n    aws: {profile: local}\n    env: {KEEP: yes}\n  desk:\n    extends: base # parent\n"))
	if err != nil {
		t.Fatal(err)
	}
	c.Clear("desk", "aws.profile")
	c.Clear("desk", "folder")
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	c, err = Parse("test.yaml", b)
	if err != nil {
		t.Fatal(err)
	}
	ctx, s, err := c.Resolve("desk")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Folder != "" || s["aws.profile"] != "" || s["env.KEEP"] != "yes" {
		t.Fatalf("clear lost: %+v %v", ctx, s)
	}
	if !strings.Contains(string(b), "extends: base # parent") {
		t.Fatal("parent comment lost")
	}
}

func TestResolveClearedFolderDoesNotDependOnSourceLines(t *testing.T) {
	c, err := Parse("config.yaml", []byte("contexts:\n  base: {folder: /tmp}\n  desk: {extends: base, folder: null}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ctx := range c.Contexts {
		ctx.Lines = nil
	}
	ctx, _, err := c.Resolve("desk")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Folder != "" {
		t.Fatalf("cleared folder inherited %q", ctx.Folder)
	}
	if !slices.Contains(c.Contexts["desk"].Cleared, "folder") {
		t.Fatal("folder clear not recorded with cleared settings")
	}
}

func TestResolveEmptyFolderKeepsBaseBranchInheritance(t *testing.T) {
	c, err := Parse("config.yaml", []byte("contexts:\n  base: {folder: /tmp}\n  desk: {extends: base, folder: \"\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, err := c.Resolve("desk")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Folder != "/tmp" {
		t.Fatalf("empty string changed established inheritance: %q", ctx.Folder)
	}
}

func TestSecretReplacesInheritedVariable(t *testing.T) {
	cfg, err := Parse("config.yaml", []byte(`contexts:
  local: {env: {DATABASE_URL: 'http://localhost'}}
  staging:
    extends: local
    secrets: {DATABASE_URL: staging/url}
`))
	if err != nil {
		t.Fatal(err)
	}
	_, staging, err := cfg.Resolve("staging")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := staging["env.DATABASE_URL"]; ok || staging["secrets.DATABASE_URL"] != "staging/url" {
		t.Errorf("staging settings = %v", staging)
	}
	_, local, err := cfg.Resolve("local")
	if err != nil || local["env.DATABASE_URL"] != "http://localhost" {
		t.Errorf("local settings = %v (%v)", local, err)
	}
}
