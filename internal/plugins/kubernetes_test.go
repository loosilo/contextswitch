package plugins

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/kube"
)

func TestKubernetesOwnsNamespaceQuestion(t *testing.T) {
	questioner, ok := any(Kubernetes{}).(SetQuestioner)
	if !ok {
		t.Fatal("kubernetes does not own its set question")
	}
	for _, tt := range []struct {
		name                    string
		yes, first              bool
		want                    []string
		pin                     string
		liveContext, pinContext string
	}{
		{"no", false, false, []string{"Set kubernetes.kubectl_namespace to manual in this terminal only: kubectl stays on namespace manual."}, "manual", "dev", ""},
		{"yes first", true, true, []string{"kubectl moves too. To stop this question, set kubernetes.kubectl_namespace in the config:", "${kubernetes.namespace} to always follow, or a namespace."}, "", "dev", ""},
		{"yes again", true, false, []string{"kubectl moves too."}, "", "dev", ""},
		{"no after context moved", false, false, []string{"Set kubernetes.kubectl_namespace to manual in this terminal only: kubectl stays on context other, namespace manual.", "Set kubernetes.context to other in this terminal only, where kubectl already is."}, "manual", "other", "other"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := world(t)
			live := filepath.Join(w.Home, "live.yaml")
			data := kube.Terminal(kube.Context{Name: tt.liveContext, Cluster: "dev", User: "dev"}, "manual", nil)
			if err := os.WriteFile(live, data, 0600); err != nil {
				t.Fatal(err)
			}
			// The shared file a terminal lists after its own: it defines the cluster and user, or kubectl refuses the context.
			shared := filepath.Join(w.Home, "shared.yaml")
			if err := os.WriteFile(shared, []byte("clusters:\n- {name: dev, cluster: {server: https://127.0.0.1:6443}}\nusers:\n- {name: dev, user: {}}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			before := map[string]string{"kubernetes.context": "dev", "kubernetes.namespace": "orders"}
			after := maps.Clone(before)
			after["kubernetes.namespace"] = "payments"
			in := input(w, after)
			effect := Effect{Files: []File{{Path: (Kubernetes{}).Kubeconfig(in), Data: kube.Terminal(kube.Context{Name: "dev", Cluster: "dev", User: "dev"}, "payments", nil)}}}
			overrides := map[string]string{"kubernetes.namespace": "payments"}
			asked := false
			got := questioner.AskSet(&SetChange{Before: before, After: after, Overrides: overrides, Plan: func() (*Input, *Effect, error) { return in, &effect, nil },
				Lookup: func(string) (string, bool) { return live + string(filepath.ListSeparator) + shared, true },
				Ask: func(prompt string, def bool) bool {
					asked = true
					wantPrompt := "kubectl in this terminal uses namespace manual. Move it to namespace payments as well? [Y/n] "
					if tt.liveContext == "other" {
						wantPrompt = "kubectl in this terminal uses context other, namespace manual. Move it to context dev, namespace payments as well? [Y/n] "
					}
					if prompt != wantPrompt || !def {
						t.Fatalf("question %q default %v", prompt, def)
					}
					return tt.yes
				},
				FirstTime: func(key string) bool {
					if key != "kubectl-question" {
						t.Fatalf("tip key %q", key)
					}
					return tt.first
				},
			})
			if !asked || !reflect.DeepEqual(got, tt.want) || overrides["kubernetes.kubectl_namespace"] != tt.pin || overrides["kubernetes.context"] != tt.pinContext {
				t.Fatalf("asked=%v lines=%q overrides=%v", asked, got, overrides)
			}
		})
	}
}

// A namespace that refers to a secret is pinned as written: filled in, it would become an ordinary setting.
func TestKubernetesPinsASecretNamespaceAsWritten(t *testing.T) {
	w := world(t)
	live, shared := filepath.Join(w.Home, "live.yaml"), filepath.Join(w.Home, "shared.yaml")
	dev := kube.Context{Name: "dev", Cluster: "dev", User: "dev"}
	for path, data := range map[string][]byte{
		live:   kube.Terminal(dev, "pr-zz-token", nil),
		shared: []byte("clusters:\n- {name: dev, cluster: {server: https://127.0.0.1:6443}}\nusers:\n- {name: dev, user: {}}\n"),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := map[string]string{"kubernetes.context": "dev", "kubernetes.namespace": "pr-${env.API_TOKEN}"}
	after := map[string]string{"kubernetes.context": "dev", "kubernetes.namespace": "payments"}
	in := input(w, after)
	in.Now = input(w, map[string]string{"kubernetes.context": "dev", "kubernetes.namespace": "pr-zz-token"})
	in.Now.Secret = func(key string) bool { return key == "kubernetes.namespace" }
	effect := Effect{Files: []File{{Path: (Kubernetes{}).Kubeconfig(in), Data: kube.Terminal(dev, "payments", nil)}}}
	overrides, said := map[string]string{}, ""
	lines := (Kubernetes{}).AskSet(&SetChange{Before: before, After: after, Overrides: overrides,
		Plan:   func() (*Input, *Effect, error) { return in, &effect, nil },
		Lookup: func(string) (string, bool) { return live + string(filepath.ListSeparator) + shared, true },
		Ask:    func(prompt string, _ bool) bool { said = prompt; return false }})
	said += strings.Join(lines, "")
	if overrides["kubernetes.kubectl_namespace"] != before["kubernetes.namespace"] {
		t.Errorf("pinned %q", overrides)
	}
	if strings.Contains(said, "zz-token") || !strings.Contains(said, "namespace "+Mask) {
		t.Errorf("said %q", said)
	}
}

func TestKubernetesSkipsQuestionForExplicitChoiceOrUnchangedNamespace(t *testing.T) {
	for _, tt := range []struct{ name, key, value string }{
		{"unchanged", "kubernetes.namespace", "orders"},
		{"pinned", "kubernetes.kubectl_namespace", "orders"},
		{"disabled", "kubernetes.kubectl", "false"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := map[string]string{"kubernetes.namespace": "orders"}
			after := map[string]string{"kubernetes.namespace": "payments"}
			after[tt.key] = tt.value
			got := (Kubernetes{}).AskSet(&SetChange{Before: before, After: after,
				Plan: func() (*Input, *Effect, error) { t.Fatal("unnecessary planning"); return nil, nil, nil },
				Ask:  func(string, bool) bool { t.Fatal("unexpected question"); return false },
			})
			if len(got) != 0 {
				t.Fatalf("follow-up without question: %q", got)
			}
		})
	}
}
