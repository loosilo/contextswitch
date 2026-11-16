package kube

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTerminalFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.yaml")
	os.WriteFile(path, Terminal(Context{Name: "dev", Cluster: "c", User: "u"}, "payments", nil), 0o600)
	ctx, ns, ok := Current(path)
	if !ok || ctx != "dev" || ns != "payments" {
		t.Errorf("Current = %q %q %v", ctx, ns, ok)
	}
}

func TestEKSRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eks.kubeconfig")
	in := []Cluster{{Context: "acme-dev/api", AccountID: "111111111111", Region: "eu-west-1", Name: "api", Endpoint: "https://x", CA: "Y2E=", Profile: "acme-dev/ReadOnly"}}
	os.WriteFile(path, EKS(in), 0o600)
	out := ReadEKS(path)
	if len(out) != 1 || out[0] != in[0] {
		t.Fatalf("read back %+v", out)
	}
	f := Read([]string{path})
	c := f.Contexts["acme-dev/api"]
	if account, ok := EKSAccount(c.User); !ok || account != "111111111111" {
		t.Errorf("account of %q = %q", c.User, account)
	}
	if p := Profile(WithProfile(f.Users[c.User], "acme-dev/Admin")); p != "acme-dev/Admin" {
		t.Errorf("profile = %q", p)
	}
}

func TestFirstDefinitionWins(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("current-context: x\ncontexts:\n- name: x\n  context: {cluster: one, user: u}\n"), 0o600)
	os.WriteFile(b, []byte("current-context: y\ncontexts:\n- name: x\n  context: {cluster: two, user: u}\n- name: y\n  context: {cluster: c, user: u}\n"), 0o600)
	f := Read([]string{a, filepath.Join(dir, "missing"), b})
	if f.Current != "x" || f.Contexts["x"].Cluster != "one" || len(f.Order) != 2 {
		t.Errorf("%+v", f)
	}
}

func TestSameTerminalComparesMeaning(t *testing.T) {
	user := map[string]any{"exec": map[string]any{"command": "aws", "env": []any{map[string]any{"name": "AWS_PROFILE", "value": "dev/Admin"}}}}
	base := Terminal(Context{Name: "dev", Cluster: "c1", User: "u1"}, "orders", user)

	// kubectl's own rewrite: other key order, an empty preferences, no comment.
	reformatted := []byte(`kind: Config
apiVersion: v1
preferences: {}
users:
- user:
    exec:
      env:
      - value: dev/Admin
        name: AWS_PROFILE
      command: aws
  name: u1
contexts:
- context:
    namespace: orders
    user: u1
    cluster: c1
  name: dev
current-context: dev
`)
	if !SameTerminal(base, reformatted) {
		t.Error("a reformatted file counts as changed")
	}
	for what, other := range map[string][]byte{
		"cluster":   Terminal(Context{Name: "dev", Cluster: "c2", User: "u1"}, "orders", user),
		"user":      Terminal(Context{Name: "dev", Cluster: "c1", User: "u2"}, "orders", user),
		"namespace": Terminal(Context{Name: "dev", Cluster: "c1", User: "u1"}, "payments", user),
		"sign-in":   Terminal(Context{Name: "dev", Cluster: "c1", User: "u1"}, "orders", WithProfile(user, "dev/ReadOnly")),
	} {
		if SameTerminal(base, other) {
			t.Errorf("a different %s counts as the same", what)
		}
	}
	for old, want := range map[string]string{
		string(Terminal(Context{Name: "dev", Cluster: "c2", User: "u1"}, "orders", user)):                   "kubectl uses context dev, cluster c1 (was c2), namespace orders",
		string(Terminal(Context{Name: "dev", Cluster: "c1", User: "u2"}, "orders", user)):                   "kubectl uses context dev, user u1 (was u2), namespace orders",
		string(Terminal(Context{Name: "dev", Cluster: "c1", User: "u1"}, "payments", user)):                 "kubectl uses context dev, namespace orders (was payments)",
		string(Terminal(Context{Name: "dev", Cluster: "c1", User: "u1"}, "orders", WithProfile(user, "x"))): "kubectl uses context dev, namespace orders, with the sign-in coswitch set up (was another)",
		string(Terminal(Context{Name: "prod", Cluster: "c9", User: "u9"}, "", user)):                        "kubectl uses context dev (was prod), namespace orders",
	} {
		if got := Describe([]byte(old), base); got != want {
			t.Errorf("Describe = %q, want %q", got, want)
		}
	}
	if got := Describe(reformatted, base); got != "kubectl uses context dev, namespace orders" {
		t.Errorf("Describe of a reformatted file = %q", got)
	}
}
