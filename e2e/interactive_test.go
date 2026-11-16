package e2e

// Tests that answer coswitch's questions in a real terminal, driven by expect.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var escapes = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\r`)

// terminal runs an expect script (see demo/lib.tcl) in a new zsh of the sandbox and returns what
// the terminal received, without escapes.
func terminal(t *testing.T, script string) string {
	t.Helper()
	if _, err := exec.LookPath("expect"); err != nil {
		t.Skip("needs expect")
	}
	if !fileExists(filepath.Join(world, "bin", "kubectl")) {
		t.Skip("needs kubectl (set $KUBECTL)")
	}
	dir := t.TempDir()
	lib, _ := filepath.Abs("demo/lib.tcl")
	path := filepath.Join(dir, "t.exp")
	os.WriteFile(path, []byte("source "+lib+"\nlog_user 1\nterm a\n"+script), 0o600)
	cmd := exec.Command("sh", "-c", ". "+world+"/env.sh; exec expect "+path)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "REC=" + dir}
	if out, err := boundedOutput(cmd, 30*time.Second); err != nil {
		raw, _ := os.ReadFile(filepath.Join(dir, "a.raw"))
		t.Fatalf("expect: %v\n%s\n%s", err, out, escapes.ReplaceAllString(string(raw), ""))
	}
	b, _ := os.ReadFile(filepath.Join(dir, "a.raw"))
	return escapes.ReplaceAllString(string(b), "")
}

const (
	answer = `send -i $terms(a) "coswitch set namespace=payments\r"
wait_for a "Y/n\\\] "
`
	kubectlNs = `run a {kubectl config view --minify -o 'jsonpath={..namespace}'; echo ' <- kubectl namespace'}
`
)

func TestNoKeepsKubectlWhereItIs(t *testing.T) {
	localWorld(t)
	// kubectl itself moved to another namespace since the switch.
	out := terminal(t, `run a "coswitch use kube-local >/dev/null 2>&1"
run a "kubectl config set-context --current --namespace=manual >/dev/null"
`+answer+`send -i $terms(a) "n\r"
wait_prompt a
`+kubectlNs)
	contains(t, out, "kubectl in this terminal uses namespace manual. Move it to namespace payments as well? [Y/n]",
		"Set kubernetes.kubectl_namespace to manual in this terminal only: kubectl stays on namespace manual.",
		"~ APP_NAMESPACE=payments (was orders)", "manual <- kubectl namespace")
	if strings.Contains(out, "(was manual)") {
		t.Errorf("kubectl was moved after answering no:\n%s", out)
	}
}

func TestOmittedNamespace(t *testing.T) {
	localWorld(t)
	out := terminal(t, `run a "coswitch use kube-nons >/dev/null 2>&1"
`+answer+`send -i $terms(a) "n\r"
wait_prompt a
`+kubectlNs)
	contains(t, out, "kubectl in this terminal uses namespace default. Move it to namespace payments as well?",
		"kubectl stays on namespace default.", "default <- kubectl namespace")
}

func TestNamespaceFromAReference(t *testing.T) {
	localWorld(t)
	out := terminal(t, `run a "coswitch use kube-ref >/dev/null 2>&1"
`+answer+`send -i $terms(a) "y\r"
wait_prompt a
`+kubectlNs)
	contains(t, out, "kubectl in this terminal uses namespace kube-ref-ns. Move it to namespace payments as well?",
		"kubectl moves too.", "namespace payments (was kube-ref-ns)", "payments <- kubectl namespace")
}

func TestAlwaysFollowAsksNothing(t *testing.T) {
	localWorld(t)
	out := terminal(t, `run a "coswitch use kube-follow >/dev/null 2>&1"
run a "coswitch set namespace=payments"
`+kubectlNs)
	if strings.Contains(out, "Y/n") {
		t.Errorf("asked although kubectl_namespace says to follow:\n%s", out)
	}
	contains(t, out, "namespace payments (was orders)", "payments <- kubectl namespace")
}

// The report of a switch fits the terminal (demo/lib.tcl's is 110 columns wide) without hiding
// anything: a list of kubeconfigs shows this terminal's own and how many more (show -v has them
// all), variables one setting sets alike share a line, and the tip after the kubectl question
// shows once ever.
func TestReportFitsTheTerminal(t *testing.T) {
	localWorld(t)
	out := terminal(t, `run a "rm -rf ~/.local/state/coswitch/told; coswitch off >/dev/null 2>&1; coswitch use kube-region"
`+answer+`send -i $terms(a) "y\r"
wait_prompt a
send -i $terms(a) "coswitch set namespace=orders\r"
wait_for a "Y/n\\\] "
send -i $terms(a) "y\r"
wait_prompt a
run a "coswitch show -v"
`)
	for _, line := range strings.Split(out, "\n") {
		if len([]rune(line)) > 110 {
			t.Errorf("line wider than the terminal (%d): %q", len([]rune(line)), line)
		}
	}
	contains(t, out, "+ AWS_REGION, AWS_DEFAULT_REGION=eu-west-1", "kubectl uses namespace payments (was orders)",
		":~/.kube/config")
	if !regexp.MustCompile(`KUBECONFIG=~/.local/state/coswitch/kube/\w+\.yaml \+\d more`).MatchString(out) {
		t.Errorf("KUBECONFIG not shortened to this terminal's file:\n%s", out)
	}
	if n := strings.Count(out, "To stop this question"); n != 1 {
		t.Errorf("the tip showed %d times:\n%s", n, out)
	}
}
