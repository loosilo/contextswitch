package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/kube"
)

func TestResolve(t *testing.T) {
	r := NewRegistry(nil)
	for in, want := range map[string]string{
		"namespace": "kubernetes.namespace", "kubernetes.namespace": "kubernetes.namespace",
		"python": "versions.python", "API_URL": "env.API_URL", "secrets.DB_PASSWORD": "secrets.DB_PASSWORD",
	} {
		if got, err := r.Resolve(in); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]string{
		"context":       "context is ambiguous: say kubernetes.context or docker.context",
		"namspace":      "namspace is not a setting. Did you mean namespace?",
		"kubernetes.ns": "kubernetes.ns is not a setting: kubernetes has context, namespace",
		"kubernets.x":   `no plugin "kubernets". Did you mean kubernetes?`,
		"env.lowercase": "env.lowercase is not a setting",
	} {
		if _, err := r.Resolve(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Resolve(%q) = %v; want %q", in, err, want)
		}
	}
}

func world(t *testing.T) World {
	home := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", "")
	return World{Home: home, StateDir: filepath.Join(home, "state"), ConfDir: filepath.Join(home, "conf")}
}

func input(w World, settings map[string]string) *Input {
	return &Input{Settings: settings, Terminal: "42", World: w, Base: func(k string) (string, bool) { return "", false }}
}

func TestKubernetesSignsInWithTheTerminalsRole(t *testing.T) {
	w := world(t)
	os.MkdirAll(filepath.Join(w.Home, ".aws"), 0o700)
	os.WriteFile(filepath.Join(w.Home, ".aws", "config"), []byte(
		"[profile dev/Admin]\nsso_account_id = 111111111111\n[profile other/Admin]\nsso_account_id = 222222222222\n"), 0o600)
	os.MkdirAll(w.ConfDir, 0o700)
	os.WriteFile(filepath.Join(w.ConfDir, "eks.kubeconfig"), kube.EKS([]kube.Cluster{{Context: "dev/api", AccountID: "111111111111",
		Region: "eu-west-1", Name: "api", Endpoint: "https://x", Profile: "dev/ReadOnly"}}), 0o600)

	for profile, want := range map[string]string{"dev/Admin": "dev/Admin", "other/Admin": "dev/ReadOnly", "": "dev/ReadOnly"} {
		var e Effect
		in := input(w, map[string]string{"kubernetes.context": "dev/api", "kubernetes.namespace": "orders", "aws.profile": profile})
		if err := (Kubernetes{}).Apply(in, &e); err != nil {
			t.Fatal(err)
		}
		if got := e.Notes["kubernetes.context"]; got != "signs in as "+want {
			t.Errorf("aws.profile %q: %q, want signs in as %s", profile, got, want)
		}
		path := filepath.Join(w.StateDir, "kube", "42.yaml")
		if e.Files[0].Path != path || !strings.HasPrefix(*e.Vars[0].Value, path+":") {
			t.Errorf("files %v vars %v", e.Files, *e.Vars[0].Value)
		}
	}
}

func TestKubernetesUnknownContext(t *testing.T) {
	var e Effect
	err := (Kubernetes{}).Apply(input(world(t), map[string]string{"kubernetes.context": "prod"}), &e)
	if err == nil || !strings.Contains(err.Error(), `kubernetes.context: no kube context "prod"`) {
		t.Errorf("err = %v", err)
	}
}

func TestVersions(t *testing.T) {
	w := world(t)
	for _, d := range []string{".pyenv/versions/3.11.9/bin", ".pyenv/versions/3.11.10/bin", ".pyenv/versions/3.12.1/bin", ".nvm/versions/node/v20.11.1/bin"} {
		os.MkdirAll(filepath.Join(w.Home, d), 0o700)
	}
	t.Setenv("HOMEBREW_PREFIX", filepath.Join(w.Home, "brew"))
	t.Setenv("MISE_DATA_DIR", filepath.Join(w.Home, "mise"))
	var e Effect
	if err := (Versions{}).Apply(input(w, map[string]string{"versions.python": "3.11", "versions.node": "20"}), &e); err != nil {
		t.Fatal(err)
	}
	if e.Notes["versions.python"] != "3.11.10 (pyenv)" || len(e.Path) != 2 {
		t.Errorf("notes %v path %v", e.Notes, e.Path)
	}
	err := (Versions{}).Apply(input(w, map[string]string{"versions.python": "3.13"}), &Effect{})
	if err == nil || !strings.Contains(err.Error(), "3.13 is not installed (installed: 3.12.1, 3.11.10, 3.11.9)") {
		t.Errorf("err = %v", err)
	}
}

func TestEnvWinsAndSaysSo(t *testing.T) {
	var e Effect
	e.Set("AWS_PROFILE", "a", "aws.profile")
	(Env{}).Apply(input(World{}, map[string]string{"env.AWS_PROFILE": "b"}), &e)
	if *e.Vars[0].Value != "b" || len(e.Conflicts) != 1 || e.Conflicts[0] != "AWS_PROFILE: env.AWS_PROFILE replaces aws.profile" {
		t.Errorf("vars %v conflicts %v", e.Vars, e.Conflicts)
	}
}

func TestExternalPlugin(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase $1 in\n  describe) printf 'workspace\\tTerraform workspace\\n' ;;\n  apply) echo \"TF_WORKSPACE=$COSWITCH_WORKSPACE\" ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "terraform"), []byte(script), 0o755)
	t.Setenv("PATH", "/usr/bin:/bin")
	found := FindExternal(dir)
	if len(found) != 1 || found[0].Name() != "terraform" || found[0].Keys()[0].Name != "workspace" {
		t.Fatalf("found %v", found)
	}
	r := NewRegistry(found)
	if full, err := r.Resolve("workspace"); err != nil || full != "terraform.workspace" {
		t.Errorf("Resolve = %q %v", full, err)
	}
	var e Effect
	if err := found[0].Apply(input(World{}, map[string]string{"terraform.workspace": "staging"}), &e); err != nil {
		t.Fatal(err)
	}
	if len(e.Vars) != 1 || *e.Vars[0].Value != "staging" || e.Vars[0].From != "terraform.workspace" {
		t.Errorf("vars %+v", e.Vars)
	}
}

func TestKubectlFollowsOnlyWhenAsked(t *testing.T) {
	w := world(t)
	os.MkdirAll(filepath.Join(w.Home, ".kube"), 0o700)
	os.WriteFile(filepath.Join(w.Home, ".kube", "config"), []byte("current-context: dev\ncontexts:\n- name: dev\n  context: {cluster: c, user: u}\n"), 0o600)

	var e Effect
	in := input(w, map[string]string{"kubernetes.context": "dev", "kubernetes.namespace": "payments", "kubernetes.kubectl_namespace": "orders"})
	if err := (Kubernetes{}).Apply(in, &e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(e.Files[0].Data), "namespace: orders") {
		t.Errorf("kubectl_namespace was not used:\n%s", e.Files[0].Data)
	}

	e = Effect{}
	in = input(w, map[string]string{"kubernetes.context": "dev", "kubernetes.namespace": "payments", "kubernetes.kubectl": "false"})
	if err := (Kubernetes{}).Apply(in, &e); err != nil {
		t.Fatal(err)
	}
	if len(e.Files)+len(e.Vars) != 0 || e.Notes["kubernetes.kubectl"] == "" {
		t.Errorf("kubectl: false still changed kubectl: %+v", e)
	}

	err := (Kubernetes{}).Apply(input(w, map[string]string{"kubernetes.namespace": "x", "kubernetes.kubectl": "maybe"}), &Effect{})
	if err == nil || !strings.Contains(err.Error(), "it can be true or false") {
		t.Errorf("err = %v", err)
	}
}

func TestKubectlFalseAloneLeavesKubectlAlone(t *testing.T) {
	in := input(World{Home: t.TempDir(), StateDir: t.TempDir()}, map[string]string{"kubernetes.kubectl": "false"})
	in.ContextName = "hand-written"
	var effect Effect
	if err := (Kubernetes{}).Apply(in, &effect); err != nil {
		t.Fatal(err)
	}
	if len(effect.Files)+len(effect.Vars) != 0 {
		t.Fatalf("kubectl false changed terminal: %+v", effect)
	}
}

// A plugin that cannot start says why, as the system gives it.
func TestAPluginThatCannotStartSaysWhy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken")
	if err := os.WriteFile(path, []byte("#!/no/such/interpreter\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	e := &External{name: "broken", path: path}
	err := e.Apply(&Input{Settings: map[string]string{"broken.value": "x"}}, &Effect{})
	if err == nil || !strings.Contains(err.Error(), "no such file or directory") {
		t.Fatalf("%v", err)
	}
}
