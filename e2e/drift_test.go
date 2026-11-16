package e2e

// What changed behind coswitch's back is reported by show, previewed by `show <context>`, and set
// right by `use` and by a `set` that changes no setting.

import (
	"path/filepath"
	"strings"
	"testing"
)

func needKubectl(t *testing.T) {
	t.Helper()
	if !fileExists(filepath.Join(world, "bin", "kubectl")) {
		t.Skip("needs kubectl (set $KUBECTL)")
	}
}

const kubeView = `kubectl config view --kubeconfig "${KUBECONFIG%%:*}" -o 'jsonpath={.contexts[0].context.cluster} {.contexts[0].context.user} {.contexts[0].context.namespace}'; echo ' <- kubectl'`

func TestKubeconfigDriftIsCorrected(t *testing.T) {
	localWorld(t)
	needKubectl(t)
	for what, change := range map[string]string{
		"cluster": "--cluster=other-cluster",
		"user":    "--user=other-user",
	} {
		t.Run(what, func(t *testing.T) {
			out := must(t, "zsh", `coswitch use kube-local >/dev/null 2>&1
kubectl config set-context --current `+change+` >/dev/null
echo "== show"; coswitch show
echo "== preview"; coswitch show kube-local
echo "== set"; coswitch set namespace=orders
`+kubeView+`
kubectl config set-context --current `+change+` >/dev/null
echo "== use"; coswitch use kube-local
`+kubeView)
			was := what + " rancher-desktop (was other-" + what + ")"
			show, rest, _ := strings.Cut(strings.SplitN(out, "== show", 2)[1], "== preview")
			preview, rest, _ := strings.Cut(rest, "== set")
			set, use, _ := strings.Cut(rest, "== use")
			contains(t, show, "was changed outside coswitch", was)
			contains(t, preview, "Switching this terminal to it would change:", "kubectl uses context rancher-desktop, "+was+", namespace orders")
			contains(t, set, "kubernetes.namespace is already orders in this terminal.", "kubectl uses context rancher-desktop, "+was+", namespace orders",
				"rancher-desktop rancher-desktop orders <- kubectl")
			contains(t, use, "kubectl uses context rancher-desktop, "+was+", namespace orders", "rancher-desktop rancher-desktop orders <- kubectl")
		})
	}
}

func TestVariableAndPathDriftIsCorrected(t *testing.T) {
	localWorld(t)
	out := must(t, "zsh", `coswitch use drift-local >/dev/null 2>&1
export AWS_PROFILE=someone-else VISIBLE=changed PATH=/opt/other/bin:$PATH
echo "== show"; coswitch show
echo "== preview"; coswitch show drift-local
echo "== use"; coswitch use drift-local
echo "== now $AWS_PROFILE $VISIBLE ${PATH%%:*}"`)
	show, rest, _ := strings.Cut(strings.SplitN(out, "== show", 2)[1], "== preview")
	preview, use, _ := strings.Cut(rest, "== use")
	contains(t, show, "✗ AWS_PROFILE was changed outside coswitch", "✗ VISIBLE was changed", "✗ PATH was changed")
	for _, part := range []string{preview, use} {
		contains(t, part, "~ AWS_PROFILE=local (was someone-else)", "~ VISIBLE=plain-value (was changed)",
			"PATH puts ~/.pyenv/versions/3.11.9/bin first again")
	}
	contains(t, out, "== now local plain-value "+filepath.Join(world, "home", ".pyenv/versions/3.11.9/bin"))
}

// The EKS sign-in lives in the terminal's own kubeconfig; a change to it is drift too.
func TestSignInDriftIsCorrected(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	out := must(t, "zsh", `coswitch use acme-dev >/dev/null 2>&1
user=$(kubectl config view --kubeconfig "${KUBECONFIG%%:*}" -o 'jsonpath={.users[0].name}')
kubectl config set-credentials "$user" --exec-env=AWS_PROFILE=acme-dev/ReadOnly >/dev/null
echo "== preview"; coswitch show acme-dev
echo "== use"; coswitch use acme-dev
kubectl config view --kubeconfig "${KUBECONFIG%%:*}" --raw -o 'jsonpath={.users[0].user.exec.env[0].value}'; echo ' <- signs in as'
kubectl get namespace orders -o name`)
	preview, use, _ := strings.Cut(strings.SplitN(out, "== preview", 2)[1], "== use")
	for _, part := range []string{preview, use} {
		contains(t, part, "kubectl uses context acme-dev/api, namespace orders, with the sign-in coswitch set up (was another)")
	}
	contains(t, use, "acme-dev/AdministratorAccess <- signs in as", "namespace/orders")
}
