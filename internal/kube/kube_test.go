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
