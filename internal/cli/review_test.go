package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func (w *hereWorld) reconfigure(data string) {
	w.t.Helper()
	path := config.DefaultPath(w.a.home)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		w.t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		w.t.Fatal(err)
	}
	w.a.cfg = cfg
}

// A context may name its own kubeconfig. The lanes must say what kubectl reads from that file, not
// from the shared one.
func TestLanesReadTheKubeconfigTheContextNames(t *testing.T) {
	for name, settings := range map[string]string{
		"its own file alone":         `env: {KUBECONFIG: "${HOME}/own.yaml"}`,
		"over a kube context of its": "kubernetes: {context: rancher-desktop}\n    env: {KUBECONFIG: \"${HOME}/own.yaml\"}",
	} {
		t.Run(name, func(t *testing.T) {
			w := newHereWorld(t)
			own := "apiVersion: v1\nkind: Config\ncurrent-context: prod-live\ncontexts:\n- name: prod-live\n  context: {cluster: c, user: u, namespace: live}\nclusters:\n- name: c\n  cluster: {server: 'https://127.0.0.1:1'}\nusers:\n- name: u\n  user: {}\n"
			if err := os.WriteFile(filepath.Join(w.a.home, "own.yaml"), []byte(own), 0o600); err != nil {
				t.Fatal(err)
			}
			w.env["HOME"] = w.a.home
			w.reconfigure("contexts:\n  start:\n    kubernetes: {context: rancher-desktop}\n  own:\n    " + settings + "\n")
			w.switchTo(terminal.Frame{Context: "start"})
			r := (&hereData{a: w.a}).reportFrame("Switched to own", terminal.Frame{Context: "own"})
			if r == nil {
				t.Fatal("no report")
			}
			if got := lane(t, r.lanes, "kubectl").Value; got != "prod-live" {
				t.Errorf("kubectl = %q, want prod-live", got)
			}
			if got := lane(t, r.lanes, "namespace").Value; got != "live" {
				t.Errorf("namespace = %q, want live", got)
			}
		})
	}
}

// A repair for a saved value changes where it is saved: `set` would leave it, and `use` would fail again.
func TestARepairForASavedValueEditsItsContext(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure(`contexts:
  base:
    kubernetes: {context: nope}
  child:
    extends: base
  word:
    kubernetes: {kubectl: maybe}
  version:
    versions: {python: "9.9"}
  lost:
    kubernetes: {namespace: orders}
  good:
    env: {A: b}
`)
	if err := os.WriteFile(filepath.Join(w.a.home, ".kube", "config"), []byte("apiVersion: v1\nkind: Config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for context, owner := range map[string]string{"base": "base", "child": "base", "word": "word", "version": "version", "lost": "lost"} {
		_, err := w.a.planHere(terminal.Frame{Context: context})
		if err == nil || !strings.Contains(err.Error(), "`coswitch edit "+owner+"`") || strings.Contains(err.Error(), "coswitch set") {
			t.Errorf("%s: %v, want a repair that edits %s", context, err, owner)
		}
	}
	// A value typed for this terminal is repaired by typing another.
	_, err := w.a.planHere(terminal.Frame{Context: "good", Set: map[string]string{"kubernetes.context": "nope"}})
	if err == nil || !strings.Contains(err.Error(), "`coswitch set kubernetes.context`") {
		t.Errorf("typed: %v", err)
	}
}

func TestHelpForAnUnknownCommandSaysSo(t *testing.T) {
	for typed, near := range map[string]string{"help usee": "`coswitch use`", "help secret lss": "`coswitch secret ls`"} {
		a, _, _ := commandApp(t)
		root := a.commands()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(strings.Fields(typed))
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", typed, err)
		}
		if !strings.Contains(out.String(), "unknown command") || !strings.Contains(out.String(), near) || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v: %s", typed, out.String())
		}
	}
}

// A relative path is read from whichever folder kubectl runs in, so the list claims nothing for it.
func TestLanesLeaveKubectlOutForARelativeKubeconfig(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure("contexts:\n  start:\n    kubernetes: {context: rancher-desktop}\n  own:\n    env: {KUBECONFIG: own.yaml}\n")
	w.switchTo(terminal.Frame{Context: "start"})
	r := (&hereData{a: w.a}).reportFrame("Switched to own", terminal.Frame{Context: "own"})
	if r == nil {
		t.Fatal("no report")
	}
	for _, l := range r.lanes {
		if l.Label == "kubectl" || l.Label == "namespace" {
			t.Errorf("claims %s %q", l.Label, l.DisplayValue())
		}
	}
}

// A typed AWS profile is in no context, so editing one cannot repair it.
func TestARepairForAnAWSProfileFitsWhereItCameFrom(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure("contexts:\n  badaws:\n    aws: {profile: nope}\n  good:\n    env: {A: b}\n")
	typed := terminal.Frame{Context: "good", Set: map[string]string{"aws.profile": "nope"}}
	for name, c := range map[string]struct {
		frame      terminal.Frame
		want, deny string
	}{
		"typed": {typed, "`coswitch set aws.profile` lists the profiles to pick from", "coswitch edit"},
		"saved": {terminal.Frame{Context: "badaws"}, "`coswitch edit badaws`", "coswitch set"},
	} {
		_, err := w.a.planHere(c.frame)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), c.deny) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// With no profile at all there is nothing to list.
	if err := os.WriteFile(filepath.Join(w.a.home, ".aws", "config"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.planHere(typed); err == nil || !strings.Contains(err.Error(), "`coswitch discover`") || strings.Contains(err.Error(), "coswitch set") {
		t.Errorf("no profiles: %v", err)
	}
}

func TestDiscoverRepairForASavedProfileNeedsAMatchingBackup(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure("contexts:\n  checkout: {aws: {profile: " + sharedAdmin + "}}\n")
	path := filepath.Join(w.a.home, ".aws", "config")
	writeDiscoverFixture(t, path, duplicateRolesConfig)
	cfg, err := aws.Load(w.a.home)
	if err != nil {
		t.Fatal(err)
	}
	without, err := cfg.WithBlock(nil)
	if err != nil {
		t.Fatal(err)
	}
	writeDiscoverFixture(t, path, string(without))
	f := terminal.Frame{Context: "checkout"}
	if _, err := w.a.planHere(f); err == nil || strings.Contains(err.Error(), "coswitch discover") ||
		!strings.Contains(err.Error(), "`coswitch edit checkout`") {
		t.Fatalf("missing profile without a backup: %v", err)
	}
	writeDiscoverFixture(t, path, duplicateRolesConfig)
	if _, err := w.a.saveBackup([]write{{path, without}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	writeDiscoverFixture(t, path, string(without))
	if _, err := w.a.planHere(f); err == nil || !strings.Contains(err.Error(), "`coswitch discover`") {
		t.Fatalf("missing profile with a backup: %v", err)
	}
}

// With kubectl none, a variable that could select a cluster is refused: a saved one is removed where it is
// saved, following extends, and a typed one is in no context to edit.
func TestARepairForAVariableRefusedWithoutKubectlFitsWhereItCameFrom(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure("contexts:\n  no kube:\n    kubernetes: {context: \"\"}\n    env: {KUBERNETES_MASTER: \"https://x\"}\n  child:\n    extends: no kube\n  clean:\n    kubernetes: {context: \"\"}\n")
	saved := "remove it with `coswitch edit 'no kube'`"
	for name, c := range map[string]struct {
		frame terminal.Frame
		want  string
	}{
		"saved":     {terminal.Frame{Context: "no kube"}, saved},
		"inherited": {terminal.Frame{Context: "child"}, saved},
		"typed":     {terminal.Frame{Context: "clean", Set: map[string]string{"env.KUBERNETES_MASTER": "https://x"}}, "leave it out of what you type"},
	} {
		_, err := w.a.planHere(c.frame)
		if err == nil || !strings.Contains(err.Error(), "env.KUBERNETES_MASTER must go") || !strings.HasSuffix(err.Error(), "\n"+c.want) {
			t.Errorf("%s: %v, want the repair %q", name, err, c.want)
		}
	}
}

func TestSmallWordsTheUserReviewAskedFor(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure("contexts:\n  badpy:\n    versions: {python: \"9.9\"}\n  none:\n    env: {A: b}\n  other:\n    env: {A: c}\n  cluster:\n    kubernetes: {context: rancher-desktop}\n  tools:\n    docker: {context: colima}\n    env: {A: d}\n")

	_, err := w.a.planHere(terminal.Frame{Context: "badpy"})
	if err == nil || !strings.HasSuffix(err.Error(), "install it, or change the saved value with `coswitch edit badpy`") {
		t.Errorf("version: %v", err)
	}

	root := w.a.commands()
	root.SetArgs([]string{"reset", "foo"})
	w.a.state.Frame = terminal.Frame{Context: "none"}
	t.Setenv("COSWITCH_SHELL", "zsh")
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "`coswitch set` lists the settings") {
		t.Errorf("reset: %v", err)
	}

	// Leaving a cluster's "default" namespace for no cluster shows "default" still: it "was" nothing else.
	w.switchTo(terminal.Frame{Context: "cluster"})
	r := (&hereData{a: w.a}).reportFrame("Switched to other", terminal.Frame{Context: "other"})
	for _, l := range r.lanes {
		if l.Was != "" && l.Was == l.DisplayValue() {
			t.Errorf("%s %s was %s", l.Label, l.DisplayValue(), l.Was)
		}
	}

	// A long setting's name does not push its value out of the column.
	r = (&hereData{a: w.a}).reportFrame("Switched to tools", terminal.Frame{Context: "tools"})
	var out bytes.Buffer
	w.a.stderr = &out
	w.a.printReport(r, nil)
	columns := map[int]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		for _, value := range []string{"colima", "d  was"} {
			if i := strings.Index(line, value); i >= 0 {
				columns[i] = true
			}
		}
	}
	if len(columns) != 1 {
		t.Errorf("values start in columns %v:\n%s", columns, out.String())
	}
}
