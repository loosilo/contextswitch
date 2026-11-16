package e2e

// Tests that need no AWS: they run with or without Floci.

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

const local = `contexts:
  aws-local:
    aws:
      profile: local
  sensitive:
    env:
      API_TOKEN: review-dummy-token
      VISIBLE: plain-value
      LINKED: ${env.API_TOKEN}
  kube-local:
    kubernetes:
      context: rancher-desktop
      namespace: orders
    env:
      APP_NAMESPACE: ${kubernetes.namespace}
  kube-nons:
    kubernetes:
      context: rancher-desktop
  kube-ref:
    kubernetes:
      context: rancher-desktop
      namespace: ${context}-ns
  kube-region:
    aws:
      profile: local
      region: eu-west-1
    kubernetes:
      context: rancher-desktop
      namespace: orders
  kube-follow:
    kubernetes:
      context: rancher-desktop
      namespace: orders
      kubectl_namespace: ${kubernetes.namespace}
  drift-local:
    aws:
      profile: local
    versions:
      python: "3.11"
    env:
      VISIBLE: plain-value
  plain:
    env:
      A: b
`

func localWorld(t *testing.T) {
	t.Helper()
	writeConfig(t, local)
	aws, _ := os.ReadFile(home(".aws/config"))
	if !strings.Contains(string(aws), "[profile local]") {
		os.WriteFile(home(".aws/config"), append(aws, "\n[profile local]\nregion = eu-west-1\n"...), 0o600)
	}
}

const awsKeys = `export AWS_ACCESS_KEY_ID=AKIADUMMYKEYID AWS_SECRET_ACCESS_KEY=dummy-secret-key AWS_SESSION_TOKEN=dummy-session-token
`

// Every route that prints or keeps a value: change lines, off, show, show --json, a preview, the
// list of keys, a header with an override, and history.
func TestSensitiveValuesAreNeverShown(t *testing.T) {
	localWorld(t)
	for _, shell := range []string{"zsh", "bash"} {
		out := must(t, shell, awsKeys+`
coswitch use aws-local
coswitch off
coswitch use sensitive API_TOKEN=review-dummy-override
coswitch show
coswitch show -v
coswitch show --json
coswitch show sensitive
coswitch show sensitive --json
coswitch set
coswitch set API_TOKEN=another-dummy-value
coswitch set API_TOKEN=another-dummy-value
coswitch back
coswitch back
coswitch set API_TOKEN=review-dummy-token
coswitch history
cat ~/.local/state/coswitch/history.jsonl
`)
		for _, leak := range []string{"AKIADUMMYKEYID", "dummy-secret-key", "dummy-session-token", "review-dummy-token", "review-dummy-override", "another-dummy-value"} {
			if strings.Contains(out, leak) {
				t.Errorf("%s: %q was shown:\n%s", shell, leak, out)
			}
		}
		contains(t, out, "env.API_TOKEN is already •••••• in this terminal.", "- AWS_SECRET_ACCESS_KEY (was ••••••)", "+ AWS_SECRET_ACCESS_KEY=••••••", "+ API_TOKEN=••••••",
			"Set env.API_TOKEN to •••••• in this terminal only.", "+ VISIBLE=plain-value", "+ LINKED=••••••")
	}
	// The values themselves still reach the shell.
	out := must(t, "zsh", `coswitch use sensitive API_TOKEN=x-override 2>/dev/null; echo "== $API_TOKEN $LINKED"`)
	contains(t, out, "== x-override x-override")
}

func TestRunStartsFromTheOriginalEnvironment(t *testing.T) {
	localWorld(t)
	out := must(t, "zsh", awsKeys+`coswitch use aws-local 2>/dev/null
echo "here: ${AWS_SECRET_ACCESS_KEY:-unset}"
coswitch run plain -- sh -c 'echo "run: $AWS_ACCESS_KEY_ID $AWS_SECRET_ACCESS_KEY $AWS_SESSION_TOKEN ${AWS_PROFILE:-no-profile} $A"'`)
	contains(t, out, "here: unset", "run: AKIADUMMYKEYID dummy-secret-key dummy-session-token no-profile b")
}

func TestPreviewShowsWhatUseDoes(t *testing.T) {
	localWorld(t)
	out := must(t, "zsh", `coswitch use kube-local 2>/dev/null
echo "== preview"; coswitch show plain; coswitch show plain --json
echo "== use"; coswitch use plain
[ -e "${KUBECONFIG%%:*}" ] || echo "== no kubeconfig variable left"`)
	preview, use, _ := strings.Cut(strings.SplitN(out, "== preview", 2)[1], "== use")
	for _, part := range []string{preview, use} {
		contains(t, part, "~/.local/state/coswitch/kube/", "removed, nothing needs it now", "- KUBECONFIG (was", "- APP_NAMESPACE (was orders)", "+ A=b")
	}
	contains(t, preview, `"removed": true`)
}

func TestVerboseShowIncludesManagedPath(t *testing.T) {
	localWorld(t)
	out := must(t, "zsh", `coswitch use drift-local >/dev/null 2>&1
coswitch show -v`)
	contains(t, out, "PATH=~/.pyenv/versions/3.11.9/bin:", "VISIBLE=plain-value", "AWS_PROFILE=local")
}

func TestEditNeverReplacesABrokenFile(t *testing.T) {
	localWorld(t)
	broken := "contexts:\n  dev:\n    kubernetes: [\n"
	writeConfig(t, broken)
	out, _ := run(t, "zsh", "EDITOR=true coswitch edit </dev/null")
	if b, _ := os.ReadFile(home(".config/coswitch/config.yaml")); string(b) != broken {
		t.Fatalf("the broken file was replaced:\n%s\n%s", b, out)
	}
	if strings.Contains(out, "Created") {
		t.Errorf("edit said it created a file:\n%s", out)
	}
	fix := `EDITOR="sh -c 'printf \"contexts:\\n  dev:\\n    env: {A: b}\\n\" > \"\$1\"' editor" coswitch edit </dev/null`
	out = must(t, "zsh", fix)
	contains(t, out, "it reads correctly now")
	if b, _ := os.ReadFile(home(".config/coswitch/config.yaml")); !strings.Contains(string(b), "A: b") {
		t.Errorf("the fixed file was not saved:\n%s", b)
	}
}

// The panel lists a context whose values use ${...} (it used to crash on them). A real terminal
// runs it; q leaves at once.
func TestPanelOpensOnReferences(t *testing.T) {
	localWorld(t)
	pty := "script -q /dev/null coswitch"
	if runtime.GOOS == "linux" {
		pty = "script -q -c coswitch /dev/null"
	}
	out := must(t, "zsh", `coswitch use kube-local >/dev/null 2>&1; (sleep 2; printf q) | `+pty+` 2>&1 | tr -d '\033'`)
	contains(t, out, "APP_NAMESPACE", "${kubernetes.namespace}", "kube-local")
	if strings.Contains(out, "panic") {
		t.Fatal(out)
	}
}
