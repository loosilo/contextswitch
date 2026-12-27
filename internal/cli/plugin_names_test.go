package cli

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func TestNewCoswitchNamesKeepExistingPlugins(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	names := map[string][]string{}
	for _, name := range config.ContextKeys() {
		names[name] = nil
	}
	reg := plugins.NewRegistry(nil)
	for _, p := range reg.List {
		part := reg.Part(p)
		for _, name := range append([]string{p.Name(), part.Name}, part.Also...) {
			names[name] = append(names[name], "workspace")
			for _, k := range p.Keys() {
				if k.Name != plugins.AnyName {
					names[name] = append(names[name], k.Name)
					names[k.Name] = append(names[k.Name], "workspace")
				}
			}
		}
	}

	path := filepath.Join(t.TempDir(), "config.yaml")
	keepConfigNames(t)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			keys := names[name]
			slices.Sort(keys)
			keys = slices.Compact(keys)
			tool := "keys:\n  workspace: {sets: OWN_WORKSPACE}\n"
			for _, key := range keys {
				if key != "workspace" {
					tool += fmt.Sprintf("  %s: {sets: OWN_WORKSPACE}\n", key)
				}
			}
			putFile(t, filepath.Join(dir, name+".yaml"), tool)
			reg := plugins.NewRegistry(plugins.FindUser(dir))
			a := &app{reg: reg}
			a.nameParts()
			// Only the names already reserved in 0.1.0 may reject a user's plugin.
			switch name {
			case "aws", "kubernetes", "versions", "venv", "git", "docker", "env", "secrets",
				"description", "extends", "folder", "confirm", "expires":
				if from := reg.UserSource(name); from != "" {
					t.Fatalf("reserved name %s accepted %s", name, from)
				}
				return
			}

			checkPluginName(t, a, path, name, "{workspace: w1}")
			for _, key := range keys {
				// 0.2.1 accepted these mappings while refusing a plugin with that name.
				if slices.Contains([]string{"kubectl", "kube", "k8s"}, name) &&
					slices.Contains([]string{"context", "namespace", "kubectl_namespace", "kubectl"}, key) {
					continue
				}
				if key != "workspace" {
					checkPluginName(t, a, path, name, "{"+key+": w1}")
				}
			}
			if !slices.Contains([]string{"node", "python", "go", "kubectl", "kube", "k8s"}, name) {
				checkPluginName(t, a, path, name, "w1")
			}
		})
	}
}

func checkPluginName(t *testing.T, a *app, path, name, value string) {
	t.Helper()
	cfg, err := config.Parse(path, fmt.Appendf(nil, "contexts: {shop: {%s: %s}}", name, value))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.check(cfg); err != nil {
		t.Fatal(err)
	}
	_, settings, err := cfg.Resolve("shop")
	if err != nil {
		t.Fatal(err)
	}
	typed := name
	switch name {
	case "node", "python", "go", "kubectl", "kube", "k8s", "variables":
		typed = "plugin:" + name
	}
	lane, err := a.lane(typed)
	if err != nil {
		t.Fatal(err)
	}
	a.cfg = cfg
	if err := a.hasLane("shop", lane); err != nil {
		t.Fatal(err)
	}
	cur := terminal.Frame{}
	switched, err := a.laneFrame(cur, lane, "w3", nil)
	if err != nil {
		t.Fatal(err)
	}
	if switched.Set[name+".workspace"] != "w3" || len(switched.Set) != 1 {
		t.Fatalf("lane %s changed %v, want %s.workspace=w3", typed, switched.Set, name)
	}
	taken := switched.WithLane(lane, settings, nil, "shop")
	if !maps.Equal(taken.Set, settings) {
		t.Fatalf("take %s changed %v, want %v", typed, taken.Set, settings)
	}
	if reset := taken.WithoutLane(lane); len(reset.Set) != 0 {
		t.Fatalf("reset %s left %v", typed, reset.Set)
	}
	in := &plugins.Input{Settings: settings}
	out := &plugins.Effect{}
	for _, p := range a.reg.List {
		if err := p.Apply(in, out); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range out.Vars {
		if v.Name == "OWN_WORKSPACE" && v.Value != nil && *v.Value == "w1" {
			return
		}
	}
	t.Fatalf("settings %v did not give the plugin OWN_WORKSPACE=w1", settings)
}

func TestEditingOneSpellingKeepsTheOther(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	keepConfigNames(t)
	dir := t.TempDir()
	putFile(t, filepath.Join(dir, "node.yaml"), "keys: {workspace: {sets: OWN_NODE}}")
	putFile(t, filepath.Join(dir, "kubectl.yaml"), "keys: {workspace: {sets: OWN_WORKSPACE}, context: {sets: OWN_CONTEXT}}")
	a := &app{reg: plugins.NewRegistry(plugins.FindUser(dir))}
	a.nameParts()
	cfg, err := config.Parse("config.yaml", []byte(`contexts:
  shop: {node: "22", kubectl: {workspace: billing, context: dev}}
  lab: {node: {workspace: lab}}
  old: {kubectl: {context: shop, workspace: null}}
  child: {extends: shop, kubectl: {workspace: local, context: other}}
  only-clear: {extends: shop, kubectl: {workspace: null}}
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("shop", "node.workspace", "shop")
	cfg.Set("lab", "versions.node", "20")
	cfg.Unset("shop", "kubectl.workspace")
	cfg.Clear("child", "kubectl.workspace")
	cfg.Set("only-clear", "kubectl.context", "next")
	data, err := cfg.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	read, err := config.Parse("config.yaml", data)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]config.Settings{
		"shop":       {"versions.node": "22", "node.workspace": "shop", "kubectl.context": "dev"},
		"lab":        {"versions.node": "20", "node.workspace": "lab"},
		"old":        {"kubernetes.context": "shop"},
		"child":      {"versions.node": "22", "node.workspace": "shop", "kubectl.context": "other"},
		"only-clear": {"versions.node": "22", "node.workspace": "shop", "kubectl.context": "next"},
	} {
		_, got, err := read.Resolve(name)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range want {
			if got[k] != v || len(got) != len(want) {
				t.Errorf("%s reads %v, want %v\n%s", name, got, want, data)
				break
			}
		}
	}
}

func TestUnknownLaneDoesNotSuggestItself(t *testing.T) {
	a := &app{reg: plugins.NewRegistry(nil)}
	if message := a.unknownPart("node"); message == "" || strings.Contains(message, "did you mean node?") {
		t.Fatal(message)
	}
	if message := a.unknownPart("node"); !strings.Contains(message, "node takes a version") {
		t.Fatal(message)
	}
}

func keepConfigNames(t *testing.T) {
	t.Helper()
	short, section, unknown := config.Short, config.Section, config.Unknown
	source, replaced := config.UserSource, config.Replaced
	t.Cleanup(func() {
		config.Short, config.Section, config.Unknown = short, section, unknown
		config.UserSource, config.Replaced = source, replaced
	})
}
