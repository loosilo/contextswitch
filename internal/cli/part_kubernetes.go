package cli

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// kubePart is what coswitch knows about kubernetes beyond its settings: what the kubeconfig files say,
// and so the cluster and namespace kubectl really uses.
type kubePart struct {
	plainPart
	a *app
}

func (k kubePart) kind() string { return "cluster" }

func (k kubePart) lanes(p *plan, live bool) []ui.HereLane {
	a := k.a
	want, ns, ok := a.laneKube(p)
	if !ok || !hasSection(p.settings, "kubernetes") && !a.setsKubeconfig(p) {
		return nil
	}
	c, n := ui.HereLane{Label: "kubectl", Value: want, Empty: "none"}, ui.HereLane{Label: "namespace", Value: ns, Empty: "default"}
	if live {
		haveCtx, haveNs, _ := a.kubeNow()
		if haveNs == "" && haveCtx != "" {
			haveNs = "default"
		}
		if haveCtx != want {
			c.Off, c.Value, c.Note = true, haveCtx, p.should(cmp.Or(want, "none"), "kubernetes.context")
		}
		if haveNs != ns {
			// Another cluster brings its own namespace.
			n.Off, n.Value, n.Note = true, haveNs, p.should(ns, "kubernetes.context", "kubernetes.namespace", "kubernetes.kubectl_namespace")
		}
	}
	c = p.masked("kubernetes.context", c)
	if want == "" {
		if live && a.changedOutside(p, "kubernetes.context") {
			c.Off, c.Note = true, p.should("none", "kubernetes.context")
		}
		return []ui.HereLane{c}
	}
	return []ui.HereLane{c, p.masked(plugins.NamespaceKey(p.settings), n)}
}

func (k kubePart) now() []ui.HereLane {
	ctx, _, ok := k.a.kubeNow()
	if !ok || ctx == "" {
		return nil
	}
	return []ui.HereLane{{Key: "kubernetes.context", Label: "kubectl", Value: ctx, Empty: "none", Note: "~/.kube/config"}}
}

func (k kubePart) value(raw config.Settings) string {
	ctx, ns := raw["kubernetes.context"], raw["kubernetes.namespace"]
	if ctx == "" {
		if _, none := raw["kubernetes.context"]; none {
			return "none"
		}
		if ns != "" {
			return "namespace " + k.a.shown(raw, "kubernetes.namespace")
		}
		return "not set"
	}
	if ns == "" {
		ns = k.a.clusterNamespace(ctx)
	} else {
		ns = k.a.shown(raw, "kubernetes.namespace")
	}
	return k.a.shown(raw, "kubernetes.context") + ", namespace " + ns
}

// word is a kube context as "none" when there is none, and a namespace as the one kubectl then uses on
// that kube context ("default" unless the cluster names its own).
func (k kubePart) word(key string, raw config.Settings) string {
	switch key {
	case "kubernetes.context":
		if _, none := raw[key]; none {
			return "none"
		}
	case "kubernetes.namespace":
		if raw["kubernetes.context"] == "" {
			return "default"
		}
		return k.a.clusterNamespace(raw["kubernetes.context"])
	}
	return ""
}

// typed is a kube context, and the namespace after it. With none, the cluster's own is used.
func (k kubePart) typed(want config.Settings, value string, more []string) error {
	if len(more) > 1 {
		return fmt.Errorf("lane kubectl takes a kube context and at most a namespace\n`coswitch lane --help` says more")
	}
	if err := k.plainPart.typed(want, value, nil); err != nil {
		return err
	}
	if len(more) == 1 {
		want["kubernetes.namespace"] = more[0]
	}
	return nil
}

func (k kubePart) search(raw config.Settings) string {
	return raw["kubernetes.context"] + " " + raw["kubernetes.namespace"]
}

func (k kubePart) words(value string) string {
	return kube.Read(k.a.kubeFiles()).Contexts[value].Cluster
}

// goesTo is what kubectl has after a switch to p, which leaves it alone.
func (k kubePart) goesTo(p *plan, l *ui.HereLane) bool {
	a := k.a
	l.Value = "" // a variable's value until here: the kubeconfig files, not what they say
	ctx, ns, managed := a.laneKube(p)
	if !managed {
		ctx, ns, managed = a.kubectlAfter(p)
	}
	if a.kubeconfigRelative(p) {
		return false // what kubectl reads depends on the folder it runs in
	}
	if managed {
		switch l.Label {
		case "kubectl":
			l.Value = ctx
		case "namespace":
			if l.Value = ns; ctx != "" && ns == "" {
				l.Value = "default"
			}
		}
	}
	return true
}

// check refuses a context that gives kubectl no cluster and then a way to one.
func (k kubePart) check(p *plan) error {
	context, _, managed := p.plannedKube()
	if !managed || context != "" {
		return nil
	}
	owned := (plugins.Kubernetes{}).Kubeconfig(p.input)
	for _, v := range p.effect.Vars {
		unsafe := false
		switch v.Name {
		case "KUBECONFIG":
			unsafe = v.Value == nil || *v.Value != owned
		case "KUBERNETES_MASTER", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT":
			unsafe = v.Value != nil && *v.Value != ""
		}
		if unsafe {
			repair := "leave it out of what you type"
			if owner := k.a.owner(p.frame, v.From); owner != "" {
				repair = "remove it with `coswitch edit " + shellWord(owner) + "`"
			}
			return fmt.Errorf("kubectl is none here, so %s must go: it could select a cluster\n%s", v.From, repair)
		}
	}
	return nil
}

func (k kubePart) validate(key, value, shown string, choices func() ([]ui.Item, error)) error {
	if key != "kubernetes.context" {
		return nil
	}
	items, err := choices()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(items, func(it ui.Item) bool { return it.Value == value }) {
		return fmt.Errorf("no kube context %q; choose a listed one", shown)
	}
	return nil
}

func (k kubePart) example() string {
	files := k.a.kubeContexts()
	if len(files.Order) == 0 {
		return ""
	}
	if _, ok := files.Contexts[files.Current]; ok {
		return files.Current
	}
	return files.Order[0]
}

func hasSection(s config.Settings, plugin string) bool {
	for key := range s {
		if strings.HasPrefix(key, plugin+".") {
			return true
		}
	}
	return false
}

// setsKubeconfig says whether plan p points kubectl at a kubeconfig of the person's own.
func (a *app) setsKubeconfig(p *plan) bool {
	return slices.ContainsFunc(p.effect.Vars, func(v plugins.Var) bool { return v.Name == "KUBECONFIG" })
}

// kubeFiles is the kubeconfig files kubectl sees in this terminal before coswitch, with discover's clusters.
func (a *app) kubeFiles() []string {
	kubeconfig, _ := a.state.BaseLookup(a.lookup)("KUBECONFIG")
	return plugins.SharedKubeconfigs(kubeconfig, a.world)
}

// kubeNow is the context and namespace kubectl would use in this terminal.
func (a *app) kubeNow() (context, namespace string, ok bool) {
	kubeconfig, _ := a.lookup("KUBECONFIG")
	return kube.Read(kube.Shared(kubeconfig, a.home)).Using()
}

// laneKube is the cluster and namespace plan p's lanes name: what coswitch writes for kubectl, or,
// when the context names a kubeconfig of its own, what that file says.
func (a *app) laneKube(p *plan) (context, namespace string, ok bool) {
	owned := (plugins.Kubernetes{}).Kubeconfig(p.input)
	for i := len(p.effect.Vars) - 1; i >= 0; i-- {
		if v := p.effect.Vars[i]; v.Name == "KUBECONFIG" {
			if v.Value != nil && strings.HasPrefix(*v.Value+string(filepath.ListSeparator), owned+string(filepath.ListSeparator)) {
				break
			}
			return a.kubectlAfter(p)
		}
	}
	return p.plannedKube()
}

// kubeconfigAfter is the kubeconfig files the terminal has after a switch to p that writes none: the
// context's own KUBECONFIG, or the one from before coswitch.
func (a *app) kubeconfigAfter(p *plan) []string {
	kubeconfig, _ := a.state.BaseLookup(a.lookup)("KUBECONFIG")
	for _, v := range p.effect.Vars {
		if v.Name == "KUBECONFIG" {
			if kubeconfig = ""; v.Value != nil {
				kubeconfig = *v.Value
			}
		}
	}
	return kube.Shared(kubeconfig, a.home)
}

func (a *app) kubeconfigRelative(p *plan) bool {
	return slices.ContainsFunc(a.kubeconfigAfter(p), func(path string) bool { return !filepath.IsAbs(path) })
}

// kubectlAfter reads kubeconfigAfter as kubectl would. A relative path depends on the folder kubectl is
// run in, so nothing is claimed for one.
func (a *app) kubectlAfter(p *plan) (context, namespace string, ok bool) {
	if a.kubeconfigRelative(p) {
		return "", "", false
	}
	context, namespace, ok = kube.Read(a.kubeconfigAfter(p)).Using()
	if context != "" && namespace == "" {
		namespace = "default"
	}
	return context, namespace, ok
}

// kubeAgain is the cluster kubectl goes back to from a terminal that had none on purpose, "" otherwise. It is
// asked before the terminal's state changes.
func (a *app) kubeAgain(p *plan, files []fileChange) string {
	if !slices.ContainsFunc(files, func(f fileChange) bool { return f.blocked }) {
		return ""
	}
	context, _, _ := a.kubectlAfter(p)
	return context
}

// clusterNamespace is the namespace kubectl uses on a kube context that is given none: the context's own
// in the kubeconfig, and "default" only when it has none either.
func (a *app) clusterNamespace(context string) string {
	if ns := kube.Read(a.kubeFiles()).Contexts[context].Namespace; ns != "" {
		return ns
	}
	return "default"
}

// namespaceToWrite is the namespace a saved mix needs written when its kubectl lane was switched or taken: the
// one kubectl uses in this terminal (the lane's, else the cluster's own, else "default"), in the key the saved
// context resolves through, so that a parent's kubectl_namespace cannot override it. It is "" when what the
// context resolves to already gives that namespace, or when kubectl is not in the mix. One that refers to a
// secret is written as it was typed: filled in, the file would hold the secret.
func (a *app) namespaceToWrite(cur terminal.Frame, saved map[string]string, target string) (key, value string) {
	if kind, _ := cur.LaneSource("kubectl"); kind == "context" {
		return "", ""
	}
	p, err := a.planHere(cur)
	if err != nil {
		return "", ""
	}
	context, used, ok := p.plannedKube()
	if !ok || context == "" {
		return "", ""
	}
	child := maps.Clone(saved) // what the new context resolves to, before this is written
	if child == nil {
		child = map[string]string{}
	}
	for k, v := range cur.Set {
		if v == terminal.Absent {
			delete(child, k)
		} else if !namespaceKey(k) || v != "" {
			child[k] = v
		}
	}
	key = "kubernetes.namespace"
	if child["kubernetes.kubectl_namespace"] != "" {
		key = "kubernetes.kubectl_namespace"
	}
	filled, err := config.Expand(child, target, a.reg.Resolve, p.input.Base)
	if err != nil {
		filled = child
	}
	if filled[key] == used || filled[key] == "" && used == a.clusterNamespace(filled["kubernetes.context"]) {
		return "", ""
	}
	if from := plugins.NamespaceKey(p.settings); p.sensitive(from) {
		return key, p.raw[from]
	}
	return key, used
}

// namespaceKey says whether a setting is a namespace.
func namespaceKey(k string) bool {
	return k == "kubernetes.namespace" || k == "kubernetes.kubectl_namespace"
}

// plannedKube includes an owned empty config: it deliberately blocks shared-file fallback.
func (p *plan) plannedKube() (context, namespace string, ok bool) {
	file := (plugins.Kubernetes{}).Kubeconfig(p.input)
	for _, f := range p.effect.Files {
		if f.Path == file {
			if context, namespace, ok = kube.CurrentOf(f.Data); ok {
				if context != "" && namespace == "" {
					namespace = "default"
				}
				return context, namespace, true
			}
		}
	}
	return "", "", false
}

// kubeRestore says where kubectl goes back to when c drops this terminal's own kubeconfig from
// KUBECONFIG: ~/.kube/config, or the value the terminal had before coswitch.
func (a *app) kubeRestore(p *plan, c terminal.Change) (to string, ok bool) {
	if c.Name != "KUBECONFIG" || c.From != "" || c.Old == nil || p.input == nil {
		return "", false
	}
	own := (plugins.Kubernetes{}).Kubeconfig(p.input)
	if *c.Old != own && !strings.HasPrefix(*c.Old, own+string(os.PathListSeparator)) {
		return "", false
	}
	to = a.short(filepath.Join(a.home, ".kube", "config"))
	if c.New != nil && *c.New != "" {
		to = a.shortValue(*c.New)
	}
	return to, true
}
