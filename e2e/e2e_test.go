// End-to-end tests: coswitch in real zsh and bash, with the real aws CLI and kubectl, against
// Floci, a local AWS emulator whose EKS clusters are real k3s servers. Start it first:
//
//	e2e/floci/start.sh && go test ./e2e/
//
// Without Floci, the tests that need AWS are skipped.
package e2e

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var (
	world   string // the sandbox directory
	flociUp bool
)

func TestMain(m *testing.M) {
	if _, err := http.Get("http://localhost:4566/_floci/health"); err == nil {
		flociUp = true
	} else {
		fmt.Println("Floci is not running, so the tests that need AWS are skipped (start it with e2e/floci/start.sh)")
	}
	dir, err := os.MkdirTemp("", "coswitch-e2e-")
	if err != nil {
		panic(err)
	}
	world = dir
	out, err := exec.Command("./sandbox.sh", dir).CombinedOutput()
	if err != nil {
		fmt.Printf("sandbox: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	if kc := filepath.Join(dir, "coswitch.keychain-db"); fileExists(kc) {
		exec.Command("security", "delete-keychain", kc).Run()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// run runs a script in a new terminal of the given shell, with coswitch's shell function.
func run(t *testing.T, shell, script string) (string, int) {
	t.Helper()
	pre := fmt.Sprintf(". %s/env.sh\neval \"$(coswitch init %s)\"\n", world, shell)
	args := []string{"-f", "-c", pre + script}
	if shell == "bash" {
		args = []string{"--norc", "--noprofile", "-c", pre + script}
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

func must(t *testing.T, shell, script string) string {
	t.Helper()
	out, code := run(t, shell, script)
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	return out
}

func contains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func home(p string) string { return filepath.Join(world, "home", p) }

const config = `# contexts for the tests
contexts:
  acme-dev:
    description: day to day
    aws:
      profile: acme-dev/AdministratorAccess
    kubernetes:
      context: acme-dev/api
      namespace: orders   # where the team works
    versions:
      python: "3.11"
    env:
      APP_NAMESPACE: ${kubernetes.namespace}
  acme-prod:
    extends: acme-dev
    confirm: true
    aws:
      profile: acme-prod/ReadOnly
    kubernetes:
      context: acme-prod/api
  short:
    expires: 1s
    env:
      SHORT: "yes"
`

func writeConfig(t *testing.T, text string) {
	t.Helper()
	os.MkdirAll(home(".config/coswitch"), 0o700)
	if err := os.WriteFile(home(".config/coswitch/config.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

var discovered bool

// discover runs once: it signs in through Floci and writes the profiles and clusters.
func discover(t *testing.T) {
	t.Helper()
	if !flociUp {
		t.Skip("needs Floci: e2e/floci/start.sh")
	}
	if discovered {
		return
	}
	out := must(t, "zsh", "coswitch discover")
	contains(t, out, "Successfully logged into Start URL", "+ acme-dev/AdministratorAccess", "+ acme-prod/ReadOnly",
		"+ acme-staging/AdministratorAccess", "2 EKS clusters", "acme-dev/api", "acme-prod/api")
	must(t, "zsh", "coswitch use acme-dev >/dev/null 2>&1 && for ns in orders payments; do kubectl create namespace $ns --dry-run=client -o yaml | kubectl apply -f - >/dev/null; done")
	discovered = true
}

func TestDiscoverIsStable(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	before, _ := os.ReadFile(home(".aws/config"))
	out := must(t, "zsh", "coswitch discover")
	contains(t, out, "5 AWS profiles in ~/.aws/config, none new.")
	after, _ := os.ReadFile(home(".aws/config"))
	if string(before) != string(after) {
		t.Errorf("a second discover changed ~/.aws/config")
	}
	if !strings.HasPrefix(string(after), "[default]\nregion = eu-west-1\n\n[sso-session acme]") {
		t.Errorf("the person's own part of ~/.aws/config changed:\n%s", after)
	}
}

func TestSwitchChangeUndo(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			writeConfig(t, config)
			discover(t)
			kube, _ := os.ReadFile(home(".kube/config"))
			tmp := t.TempDir()
			out := must(t, shell, `cd `+tmp+`
env | sort > before.env
coswitch use acme-dev
echo "== $AWS_PROFILE $APP_NAMESPACE $(kubectl config current-context) $(python)"
kubectl get namespace orders -o name
aws sts get-caller-identity --query Arn --output text
coswitch set namespace=payments
echo "== $APP_NAMESPACE $(kubectl config view --minify -o 'jsonpath={..namespace}') $COSWITCH_PROMPT"
coswitch back
echo "== $APP_NAMESPACE $COSWITCH_PROMPT"
coswitch off
env | sort > after.env
diff before.env after.env && echo "== same"
`)
			contains(t, out,
				"Switched this terminal to acme-dev: day to day.",
				"+ AWS_PROFILE=acme-dev/AdministratorAccess",
				"aws.profile, signed in",
				"+ APP_NAMESPACE=orders",
				"env.APP_NAMESPACE = ${kubernetes.namespace}",
				"signs in as acme-dev/AdministratorAccess",
				"== acme-dev/AdministratorAccess orders acme-dev/api Python 3.11.9",
				"namespace/orders",
				"assumed-role/AWSReservedSSO_AdministratorAccess",
				"Set kubernetes.namespace to payments in this terminal only (was orders).",
				"~ APP_NAMESPACE=payments (was orders)",
				"namespace payments (was orders)",
				"Context acme-dev is unchanged in ~/.config/coswitch/config.yaml. Undo: coswitch back. Keep: coswitch save",
				"== payments payments acme-dev*",
				"Back to acme-dev (was acme-dev with changes).",
				"== orders acme-dev",
				"coswitch is off in this terminal",
				"removed, nothing needs it now",
				"== same")
			if after, _ := os.ReadFile(home(".kube/config")); string(after) != string(kube) {
				t.Error("~/.kube/config changed")
			}
		})
	}
}

func TestTerminalsAreSeparate(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	sync := t.TempDir()
	done := make(chan string)
	go func() {
		out, _ := run(t, "zsh", fmt.Sprintf(`coswitch use acme-dev 2>/dev/null; touch %[1]s/a
while [ ! -f %[1]s/b ]; do sleep 0.1; done
echo "A: $(kubectl config current-context) $AWS_PROFILE"`, sync))
		done <- out
	}()
	out := must(t, "zsh", fmt.Sprintf(`while [ ! -f %[1]s/a ]; do sleep 0.1; done
coswitch use acme-prod --reason test 2>/dev/null; echo "B: $(kubectl config current-context)"; touch %[1]s/b`, sync))
	contains(t, out, "B: acme-prod/api")
	select {
	case a := <-done:
		contains(t, a, "A: acme-dev/api acme-dev/AdministratorAccess")
	case <-time.After(60 * time.Second):
		t.Fatal("terminal A did not finish")
	}
}

func TestShowBeforeSwitching(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	out := must(t, "zsh", "coswitch use acme-dev 2>/dev/null; coswitch show acme-prod")
	contains(t, out, "acme-prod (extends acme-dev)", "confirm: asks why before switching",
		"Switching this terminal to it would change:", "~ AWS_PROFILE=acme-prod/ReadOnly (was acme-dev/AdministratorAccess)",
		"context acme-prod/api (was acme-dev/api)")
	if strings.Contains(out, "Switched") {
		t.Error("show switched the terminal")
	}
}

func TestConfirm(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	out, code := run(t, "zsh", `coswitch use acme-prod; echo "== ${AWS_PROFILE:-none}"`)
	if code != 0 || !strings.Contains(out, `acme-prod asks why before switching (confirm: true); add --reason "..."`) || !strings.Contains(out, "== none") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	out = must(t, "zsh", `coswitch use acme-prod --reason "deploy 1.4.2" 2>/dev/null; echo "== $COSWITCH_PROMPT"; coswitch history -n 1`)
	contains(t, out, "== acme-prod!", "use  acme-prod  reason: deploy 1.4.2")
}

func TestSecrets(t *testing.T) {
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("secret-tool"); err != nil {
			t.Skip("no secret-tool: secrets need a Secret Service on Linux")
		}
	}
	writeConfig(t, config)
	discover(t)
	out := must(t, "zsh", `echo 's3cr3t value' | coswitch secret set DB_PASSWORD --context acme-dev
coswitch use acme-dev
echo "== $DB_PASSWORD"
case "$COSWITCH_STATE" in *s3cr3t*) echo LEAK ;; esac
coswitch secret ls`)
	contains(t, out, "Stored acme-dev/DB_PASSWORD in the keychain", "Added secrets.DB_PASSWORD: acme-dev/DB_PASSWORD to acme-dev",
		"+ DB_PASSWORD=••••••", "== s3cr3t value", "✓ in the keychain")
	if strings.Contains(out, "LEAK") || strings.Count(out, "s3cr3t") != 1 {
		t.Errorf("the secret was shown or kept in the state:\n%s", out)
	}
	b, _ := os.ReadFile(home(".config/coswitch/config.yaml"))
	contains(t, string(b), "# contexts for the tests", "DB_PASSWORD: acme-dev/DB_PASSWORD")
	if strings.Contains(string(b), "s3cr3t") {
		t.Error("the secret's value is in the config")
	}

	// A secret the keychain does not have stops the switch before anything changes.
	writeConfig(t, config+"  broken:\n    env:\n      A: b\n    secrets:\n      TOKEN: nowhere/TOKEN\n")
	out, code := run(t, "zsh", `coswitch use broken; echo "== ${A:-unset}"`)
	if code != 0 || !strings.Contains(out, `secrets.TOKEN: keychain`) || !strings.Contains(out, "coswitch secret set TOKEN") || !strings.Contains(out, "== unset") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestOffWorksWithABrokenConfig(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	out := must(t, "zsh", fmt.Sprintf(`coswitch use acme-dev >/dev/null 2>&1
echo 'contexts: [' > %s
coswitch off; echo "== ${AWS_PROFILE:-unset} ${KUBECONFIG:-unset}"`, home(".config/coswitch/config.yaml")))
	contains(t, out, "== unset unset")
}

func TestExpiry(t *testing.T) {
	writeConfig(t, config)
	out := must(t, "zsh", `coswitch use short 2>/dev/null; echo "== $SHORT"; sleep 2; _coswitch_expire; echo "== ${SHORT:-gone}"`)
	contains(t, out, "== yes", "short expired; back to this terminal as it was before coswitch.", "== gone")
}

func TestRunLeavesTheTerminalAlone(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	out := must(t, "zsh", `coswitch use acme-dev 2>/dev/null
coswitch run acme-prod --reason check -- sh -c 'echo "in: $AWS_PROFILE $(kubectl config current-context)"'
echo "out: $AWS_PROFILE $(kubectl config current-context)"`)
	contains(t, out, "in: acme-prod/ReadOnly acme-prod/api", "out: acme-dev/AdministratorAccess acme-dev/api")
}

func TestSave(t *testing.T) {
	writeConfig(t, config)
	discover(t)
	out := must(t, "zsh", `coswitch use acme-dev 2>/dev/null; coswitch set namespace=payments 2>/dev/null; coswitch save; echo "== $COSWITCH_PROMPT"`)
	contains(t, out, "Saved to acme-dev in ~/.config/coswitch/config.yaml:", "kubernetes.namespace: orders → payments", "== acme-dev")
	b, _ := os.ReadFile(home(".config/coswitch/config.yaml"))
	contains(t, string(b), "namespace: payments # where the team works", "# contexts for the tests")
}

func TestErrorsSayWhatToRun(t *testing.T) {
	writeConfig(t, config)
	for script, want := range map[string]string{
		"coswitch use acme-dve":         `no context "acme-dve" in ~/.config/coswitch/config.yaml. Did you mean acme-dev?`,
		"coswitch use acme":             `"acme" could be acme-dev, acme-prod; say which`,
		"coswitch set namspace=x":       "namspace is not a setting. Did you mean namespace?",
		"coswitch set context=x":        "context is ambiguous: say kubernetes.context or docker.context",
		"command coswitch use acme-dev": "runs through coswitch's shell function",
	} {
		out, code := run(t, "zsh", script)
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d, want %q:\n%s", script, code, want, out)
		}
	}
}
