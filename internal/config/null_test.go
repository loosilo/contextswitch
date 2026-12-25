package config

import (
	"fmt"
	"testing"
)

// null on a plugin's name leaves out all the parent says about it, and stays so when one key is set again.
func TestNullOnAPluginLeavesOutAllOfIt(t *testing.T) {
	const parent = "contexts:\n  a: {git: {name: Ada, email: ada@a.example, ssh_key: k}, docker: {context: colima}}\n  b:\n    extends: a\n"
	for _, c := range []struct {
		name, child string
		change      func(*Config)
		want        string
	}{
		{"as written", "    git: null\n", func(*Config) {}, "map[docker.context:colima]"},
		{"a key set", "    git: null\n", func(c *Config) { c.Set("b", "git.name", "Bob") }, "map[docker.context:colima git.name:Bob]"},
		{"a key it does not have taken out", "    git: null\n", func(c *Config) { c.Unset("b", "git.email") }, "map[docker.context:colima]"},
		{"one key left out", "    git: {name: Bob}\n", func(c *Config) { c.Clear("b", "git.email") }, "map[docker.context:colima git.name:Bob git.ssh_key:k]"},
	} {
		cfg, err := Parse("config.yaml", []byte(parent+c.child))
		if err != nil {
			t.Fatal(err)
		}
		c.change(cfg)
		b, err := cfg.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		again, err := Parse("config.yaml", b)
		if err != nil {
			t.Fatalf("%s: %v in:\n%s", c.name, err, b)
		}
		_, s, err := again.Resolve("b")
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(map[string]string(s)); got != c.want {
			t.Errorf("%s: %s, want %s in:\n%s", c.name, got, c.want, b)
		}
	}
}

func TestNamedFillsInTheContextAlone(t *testing.T) {
	for raw, want := range map[string]string{
		"x-${context}":         "x-client-a",
		"${ context }/${HOME}": "client-a/${HOME}",
		"$${context}":          "$${context}",
		"${git.email}":         "${git.email}",
	} {
		if got := Named(raw, "client-a"); got != want {
			t.Errorf("%s: %s, want %s", raw, got, want)
		}
	}
}
