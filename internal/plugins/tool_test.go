package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolsCoswitchBringsAreWhole(t *testing.T) {
	tools := builtinTools()
	if len(tools) < 7 {
		t.Fatalf("%d tools", len(tools))
	}
	for _, p := range tools {
		if p.About() == "" || strings.HasPrefix(p.About(), "Your plugin") {
			t.Errorf("%s does not say what it is for", p.Name())
		}
		for _, k := range p.Keys() {
			if strings.HasPrefix(k.Help, "sets ") || k.Example == "acme-dev" && p.Name() == "azure" {
				t.Errorf("%s.%s has no help of its own", p.Name(), k.Name)
			}
		}
	}
}

func TestToolSetsItsVariables(t *testing.T) {
	one, err := ParseTool("heroku", []byte("about: The Heroku app\nsets: [HEROKU_APP, HEROKU_NAME]\npath: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	var e Effect
	if err := one.Apply(input(World{Home: "/home/ada"}, map[string]string{"heroku.name": "~/x"}), &e); err != nil {
		t.Fatal(err)
	}
	if len(e.Vars) != 2 || *e.Vars[0].Value != "/home/ada/x" || e.Vars[1].Name != "HEROKU_NAME" || e.Vars[0].From != "heroku.name" {
		t.Errorf("vars %+v", e.Vars)
	}
	many, err := ParseTool("acme", []byte("keys:\n  second: {sets: B}\n  first: {sets: A}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if keys := many.Keys(); keys[0].Name != "second" || keys[1].Changes != "A" { // the file's order: the first one leads
		t.Errorf("keys %+v", keys)
	}
}

func TestToolSaysWhatIsWrongWithItsFile(t *testing.T) {
	for text, want := range map[string]string{
		"about: x":                        "say which variable it sets",
		"sets: heroku_app":                "not a variable name",
		"sets: PATH":                      "cannot be set this way",
		"sets: COSWITCH_STATE":            "cannot be set this way",
		"set: HEROKU_APP":                 "line 1: no plugin file has \"set\"",
		"keys: {a: {set: A}}":             "a: ",
		"keys: {a: {sets: A}}\nsets: B":   "use sets: for a tool with one setting",
		"keys: {}":                        "keys must be a map",
		"keys: {a.b: {sets: A}}":          "cannot be a setting's name",
		"":                                "the file is empty",
		"sets: A\nsets: B":                "already defined",
		"keys: {a: {sets: A, path: yep}}": "a: ",
	} {
		if _, err := ParseTool("x", []byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}

func TestFindUserReadsToolsAndPrograms(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	write := func(name, text string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("heroku.yaml", "sets: HEROKU_APP\n", 0o600)
	write("broken.yaml", "set: X\n", 0o600)
	write("docker.yaml", "sets: MINE\n", 0o600)
	write("folder.yaml", "sets: MINE\n", 0o600)
	write("vault", "#!/bin/sh\n", 0o700)
	write("notes.txt", "nothing\n", 0o600)
	found := FindUser(dir)
	var names []string
	for _, p := range found {
		names = append(names, p.Name())
	}
	if got := strings.Join(names, " "); got != "broken docker folder heroku vault" {
		t.Errorf("found %s", got)
	}
	r := NewRegistry(found)
	var told []string
	for _, p := range r.Problems {
		told = append(told, filepath.Base(p.Path))
	}
	if got := strings.Join(told, " "); got != "broken.yaml docker.yaml folder.yaml" {
		t.Errorf("problems %v", r.Problems)
	}
	if _, mine := r.Get("docker").(*Tool); mine {
		t.Error("a user's plugin replaced a built-in")
	}
	if r.Get("folder") != nil {
		t.Error("a plugin took the name of a context's own key")
	}
}

func TestShortNamesAndLabels(t *testing.T) {
	tool, _ := ParseTool("heroku", []byte("sets: HEROKU_APP"))
	r := NewRegistry([]Plugin{tool})
	for name, want := range map[string]string{
		"docker": "docker.context", "git": "git.email", "node": "versions.node", "API_URL": "env.API_URL", "heroku": "heroku.name",
		"aws": "aws.profile", "kubernetes": "kubernetes.context", "k8s": "kubernetes.context", "gcloud": "gcloud.config",
		"versions": "", "env": "", "nope": "",
	} {
		if got := r.Short(name); got != want {
			t.Errorf("Short(%s) = %q, want %q", name, got, want)
		}
	}
	// A context takes every name coswitch itself calls a lane by.
	for name, want := range map[string]string{"variables": "env", "kubectl": "kubernetes", "k8s": "kubernetes", "secrets": "secrets", "nope": ""} {
		if got := r.Plugin(name); got != want {
			t.Errorf("Plugin(%s) = %q, want %q", name, got, want)
		}
	}
	for full, want := range map[string]string{
		"docker.context": "docker", "git.email": "git", "git.name": "git name", "versions.node": "node", "env.API_URL": "API_URL",
		"secrets.TOKEN": "TOKEN", "heroku.name": "heroku", "gcloud.project": "gcloud project", "gcloud.config": "gcloud",
		"kubernetes.namespace": "namespace",
	} {
		if got := r.Label(full); got != want {
			t.Errorf("Label(%s) = %q, want %q", full, got, want)
		}
	}
	if r.Said("heroku.name") != "heroku" || r.Said("git.name") != "git.name" || r.Said("gcloud.config") != "gcloud.config" {
		t.Error("Said")
	}
}

func TestGitSSHKey(t *testing.T) {
	home := t.TempDir()
	in := input(World{Home: home}, map[string]string{"git.ssh_key": "~/id work"})
	if err := (Git{}).Apply(in, &Effect{}); err == nil || !strings.Contains(err.Error(), "there is no file ~/id work") {
		t.Errorf("missing key: %v", err)
	}
	os.WriteFile(filepath.Join(home, "id work"), nil, 0o600)
	var e Effect
	if err := (Git{}).Apply(in, &e); err != nil {
		t.Fatal(err)
	}
	if got := *e.Vars[0].Value; got != "ssh -i '"+home+"/id work' -o IdentitiesOnly=yes" {
		t.Errorf("GIT_SSH_COMMAND = %s", got)
	}
}

func TestAToolSaysWhatIsNotOnThisMachine(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "there"), nil, 0o600)
	folder, err := ParseTool("gh", []byte("sets: GH_CONFIG_DIR\npath: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	checked, err := ParseTool("acme", []byte("sets: ACME\ncheck: test \"$VALUE\" = web\nmissing: acme has no app $VALUE\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tool        *Tool
		value, want string
	}{
		{folder, "~/there", ""}, {folder, "~/gone", "~/gone is not there yet"},
		{checked, "web", ""}, {checked, "wbe", "acme has no app wbe"}, {checked, "$(exit 0)", "acme has no app $(exit 0)"},
	} {
		in := input(World{Home: home}, map[string]string{c.tool.Name() + ".name": c.value})
		if got := c.tool.Missing(in, "name"); got != c.want {
			t.Errorf("%s: %q, want %q", c.value, got, c.want)
		}
	}
}

func TestACheckDoesNotSeeTheContextBeingLeft(t *testing.T) {
	t.Setenv("WHERE", "here") // set by the context the terminal is still in
	tool, err := ParseTool("acme", []byte("sets: ACME\ncheck: test \"$WHERE\" = here\nmissing: not here\n"))
	if err != nil {
		t.Fatal(err)
	}
	in := input(World{}, map[string]string{"acme.name": "x"})
	if got := tool.Missing(in, "name"); got != "not here" {
		t.Errorf("%q", got)
	}
	in.Settings["env.WHERE"] = "here"
	if got := tool.Missing(in, "name"); got != "" {
		t.Errorf("the context's own variable was not seen: %q", got)
	}
}
