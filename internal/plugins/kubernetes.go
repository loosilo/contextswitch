package plugins

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/kube"
)

// Kubernetes gives the terminal a kubeconfig file of its own, first in KUBECONFIG, naming the
// context and namespace. ~/.kube/config is never written, so other terminals keep theirs.
type Kubernetes struct{}

func (Kubernetes) Name() string { return "kubernetes" }
func (Kubernetes) About() string {
	return "The cluster and namespace kubectl, helm and k9s use, in this terminal only"
}
func (Kubernetes) Part() Part {
	return Part{Name: "kubectl", Label: "kubectl", Also: []string{"k8s", "kube"}, Main: "context"}
}
func (Kubernetes) Keys() []Key {
	return []Key{
		{Name: "context", Empty: true, Ask: "Which kube context?", Then: "namespace", With: []string{"namespace", "kubectl_namespace", "kubectl"}, Help: "kube context; \"\" gives kubectl no cluster in this terminal",
			Changes: "KUBECONFIG, and this terminal's kubeconfig file", Vars: []string{"KUBECONFIG"}, Example: "acme-dev/api"},
		{Name: "namespace", Label: "namespace", Ask: "Which namespace?", Help: "the namespace kubectl uses in this terminal; also ${kubernetes.namespace}; the context's own when not set",
			Changes: "this terminal's kubeconfig file, unless kubectl_namespace is set", Vars: []string{"KUBECONFIG"}, Example: "payments"},
		{Name: "kubectl_namespace", Label: "kubectl stays in", Ask: "Which namespace does kubectl stay in?", Help: "namespace kubectl uses, when it should differ from namespace; ${kubernetes.namespace} to always follow it",
			Changes: "this terminal's kubeconfig file", Vars: []string{"KUBECONFIG"}, Example: "default"},
		{Name: "kubectl", Label: "kubectl moves", Help: "true (the default): kubectl, helm and k9s in this terminal use this context; false: coswitch leaves kubectl alone",
			Changes: "whether coswitch writes this terminal's kubeconfig and sets KUBECONFIG", Example: "true"},
	}
}

func (k Kubernetes) Apply(in *Input, out *Effect) error {
	name, ns := in.Get("kubernetes", "context"), in.Get("kubernetes", "namespace")
	switch in.Get("kubernetes", "kubectl") {
	case "", "true":
	case "false":
		if name != "" || ns != "" {
			out.Note("kubernetes.kubectl", "kubectl is left as it is in this terminal")
		}
		return nil
	default:
		return fmt.Errorf("kubernetes.kubectl is %q; it can be true or false\n%s", in.Shown("kubernetes.kubectl"), in.repair("kubernetes.kubectl", "as in `coswitch set kubectl=true`"))
	}
	if kns := in.Get("kubernetes", "kubectl_namespace"); kns != "" {
		ns = kns
	}
	if _, none := in.Settings["kubernetes.context"]; name == "" && (none || ns == "") {
		// A context that names no cluster leaves kubectl alone. One that says there is none, with
		// `context: ""`, blocks it, whatever namespace it has.
		if none {
			if _, written := in.Settings["env.KUBECONFIG"]; written {
				return nil // an explicitly configured file takes precedence over the empty default
			}
			path := k.Kubeconfig(in)
			data := []byte("# No cluster in this terminal; written by coswitch.\napiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\ncurrent-context: \"\"\n")
			describe := func([]byte) string { return "kubectl has no context" }
			out.Files = append(out.Files, File{Path: path, Data: data, From: "this terminal's kubeconfig", Describe: describe, Same: func(old []byte) bool { return kube.SameTerminal(old, data) }})
			// No shared files here: kubectl merges through an empty current-context otherwise.
			out.Set("KUBECONFIG", path, "kubernetes.context")
			// Block client-go's legacy server and in-cluster fallbacks too.
			for _, key := range []string{"KUBERNETES_MASTER", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT"} {
				out.Unset(key, "kubernetes.context")
			}
		}
		return nil
	}
	shared := k.shared(in)
	files := kube.Read(shared)
	if name == "" {
		if files.Current == "" {
			return fmt.Errorf("kubernetes.namespace needs a cluster, and no kube context is current in %s\n%s", tildeAll(shared, in.World.Home), in.repair("kubernetes.namespace", "`coswitch set kubernetes.context` lists the kube contexts to pick from"))
		}
		name = files.Current
		out.Note("kubernetes.context", "not set; the current context of "+tilde(files.Contexts[name].File, in.World.Home))
	}
	c, ok := files.Contexts[name]
	if !ok {
		hint := suggest(name, files.Order)
		if in.secret("kubernetes.context") {
			hint = "" // a near name tells most of the value
		}
		return fmt.Errorf("kubernetes.context: no kube context %q in %s%s\n%s", in.Shown("kubernetes.context"), tildeAll(shared, in.World.Home), hint, in.repair("kubernetes.context", "`coswitch set kubernetes.context` lists the kube contexts to pick from"))
	}
	if ns == "" {
		ns = c.Namespace
	}

	var user map[string]any
	if account, isEKS := kube.EKSAccount(c.User); isEKS {
		signIn := kube.Profile(files.Users[c.User])
		if prof := in.Get("aws", "profile"); prof != "" {
			if cfg, err := aws.Load(in.World.Home); err == nil && cfg.Profiles[prof] != nil && cfg.Profiles[prof].AccountID == account {
				signIn = in.Shown("aws.profile")
				user = kube.WithProfile(files.Users[c.User], prof)
			}
		}
		out.Note("kubernetes.context", "signs in as "+signIn)
	}

	path := k.Kubeconfig(in)
	data := kube.Terminal(c, ns, user)
	out.Files = append(out.Files, File{Path: path, Data: data, From: "this terminal's kubeconfig",
		Describe: func(old []byte) string { return kube.Describe(old, data, in.shownKube, in.Now.shownKube) },
		Same:     func(old []byte) bool { return kube.SameTerminal(old, data) }})
	out.Set("KUBECONFIG", strings.Join(append([]string{path}, shared...), string(filepath.ListSeparator)), "kubernetes.context")
	return nil
}

// NamespaceKey is the setting that gives kubectl its namespace, "" when the kube context's own is used.
func NamespaceKey(settings map[string]string) string {
	for _, key := range []string{"kubernetes.kubectl_namespace", "kubernetes.namespace"} {
		if settings[key] != "" {
			return key
		}
	}
	return ""
}

// shownKube is the context and namespace kubectl uses for these settings, as they may be said.
func (in *Input) shownKube(context, namespace string) (string, string) {
	if context != "" && in.secret("kubernetes.context") {
		context = Mask
	}
	if in != nil && in.secret(NamespaceKey(in.Settings)) {
		namespace = Mask
	}
	return context, namespace
}

// AskSet asks whether kubectl should follow a namespace change. A no pins exactly
// what kubectl uses now, including changes made outside coswitch.
func (k Kubernetes) AskSet(change *SetChange) []string {
	const ns, kns, kc = "kubernetes.namespace", "kubernetes.kubectl_namespace", "kubernetes.kubectl"
	if change.After[ns] == change.Before[ns] || change.After[kns] != "" || change.After[kc] == "false" {
		return nil
	}
	in, effect, err := change.Plan()
	if err != nil {
		return nil // the switch itself reports it
	}
	var wantCtx, wantNs string
	for _, f := range effect.Files {
		if f.Path == k.Kubeconfig(in) {
			wantCtx, wantNs, _ = kube.CurrentOf(f.Data)
		}
	}
	kubeconfig, _ := change.Lookup("KUBECONFIG")
	nowCtx, nowNs, ok := kube.Read(kube.Shared(kubeconfig, in.World.Home)).Using()
	if wantCtx == "" || !ok {
		return nil
	}
	if wantNs == "" {
		wantNs = "default"
	}
	if nowCtx == wantCtx && nowNs == wantNs {
		return nil
	}
	// What kubectl uses now comes from the settings before, unless it was moved outside coswitch. A
	// secret one is pinned as it is written there, so its value is not kept as an ordinary setting.
	secretly := func(key, value string) (pin, shown string) {
		if in.Now.secret(key) && in.Now.Settings[key] == value {
			return change.Before[key], Mask
		}
		return value, value
	}
	pinCtx, shownCtx := secretly("kubernetes.context", nowCtx)
	pinNs, shownNs := secretly(NamespaceKey(change.Before), nowNs)
	wantShownCtx, wantShownNs := in.shownKube(wantCtx, wantNs)
	now, want := "namespace "+shownNs, "namespace "+wantShownNs
	if nowCtx != wantCtx {
		now, want = "context "+shownCtx+", "+now, "context "+wantShownCtx+", "+want
	}
	if change.Ask(fmt.Sprintf("kubectl in this terminal uses %s. Move it to %s as well? [Y/n] ", now, want), true) {
		if !change.FirstTime("kubectl-question") {
			return []string{"kubectl moves too."}
		}
		return []string{"kubectl moves too. To stop this question, set kubernetes.kubectl_namespace in the config:",
			"${kubernetes.namespace} to always follow, or a namespace."}
	}
	lines := []string{fmt.Sprintf("Set kubernetes.kubectl_namespace to %s in this terminal only: kubectl stays on %s.", shownNs, now)}
	change.Overrides[kns] = pinNs
	if nowCtx != wantCtx {
		change.Overrides["kubernetes.context"] = pinCtx
		lines = append(lines, fmt.Sprintf("Set kubernetes.context to %s in this terminal only, where kubectl already is.", shownCtx))
	}
	return lines
}

// Kubeconfig is the terminal's own kubeconfig file, first in its KUBECONFIG.
func (Kubernetes) Kubeconfig(in *Input) string { return in.TerminalFile("kube", "yaml") }

// shared is the kubeconfig files this terminal had before coswitch, then the EKS clusters discover
// found.
func (Kubernetes) shared(in *Input) []string {
	base, _ := in.Base("KUBECONFIG")
	return SharedKubeconfigs(base, in.World)
}

// SharedKubeconfigs lists the kubeconfig files kubectl sees in a terminal that coswitch has not changed:
// its KUBECONFIG (base), or ~/.kube/config, then the EKS clusters discover found.
func SharedKubeconfigs(base string, world World) []string {
	files := kube.Shared(base, world.Home)
	if eks := filepath.Join(world.ConfDir, "eks.kubeconfig"); fileExists(eks) {
		files = append(files, eks)
	}
	return files
}

func (k Kubernetes) Choices(in *Input, key string) ([]Choice, error) {
	files := kube.Read(k.shared(in))
	if key == "context" {
		var out []Choice
		for _, name := range files.Order {
			out = append(out, Choice{name, tilde(files.Contexts[name].File, in.World.Home)})
		}
		return out, nil
	}
	name := in.Get("kubernetes", "context")
	if name == "" {
		name = files.Current
	}
	cmd := exec.Command("kubectl", "get", "namespaces", "--context", name, "--request-timeout", "5s",
		"-o", "custom-columns=NAME:.metadata.name", "--no-headers")
	cmd.Env = append(os.Environ(), "KUBECONFIG="+strings.Join(files.Paths, string(filepath.ListSeparator)))
	b, err := cmd.Output()
	if err != nil {
		why := firstLine(err)
		if shown := in.Shown("kubernetes.context"); shown == Mask {
			why, name = strings.ReplaceAll(why, name, shown), shown // kubectl repeats the name it was given
		}
		return nil, &ForeignError{Before: fmt.Sprintf("could not list the namespaces of %s: ", name), Said: why, After: "\nname one instead, as in `coswitch set namespace=default`"}
	}
	return lines(b), nil
}

func firstLine(err error) string {
	if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
		return strings.TrimSpace(strings.SplitN(string(ee.Stderr), "\n", 2)[0])
	}
	return err.Error()
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func tildeAll(paths []string, home string) string {
	var out []string
	for _, p := range paths {
		out = append(out, tilde(p, home))
	}
	return strings.Join(out, ", ")
}
