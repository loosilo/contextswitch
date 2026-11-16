package config

import (
	"errors"
	"os"
	"path/filepath"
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
		"env.E":                "${aws.profile}",
	}, "dev", resolver, env)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"env.A": "payments", "env.B": "payments-dev", "env.C": "payments-dev at /home/me", "env.D": "${literal}", "env.E": ""}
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
	} {
		if _, err := Expand(tc.s, "", resolver, env); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.s, err, tc.want)
		}
	}
}
