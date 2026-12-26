package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

const referenceConfig = `contexts:
  demo:
    env:
      API_TOKEN: zz-token
      CONN_URL: "app:zz-connpass@${env.HOSTNAME_X}/${env.API_TOKEN}"
      HOSTNAME_X: db.example
      API_BASE: "http://${env.HOSTNAME_X}"
      LINKED: "${env.API_TOKEN}"
      VIA: "zz-via@${env.CONN_URL}"
      SHELL_URL: "zz-shell@${SOME_PASSWORD}"
  stored:
    secrets: {DB_PASSWORD: stored/DB_PASSWORD}
    env: {DSN: "zz-dsn@${secrets.DB_PASSWORD}"}
`

func newReferenceWorld(t *testing.T) (*hereWorld, *bytes.Buffer) {
	t.Helper()
	w := newHereWorld(t)
	w.env["SOME_PASSWORD"] = "zz-shell-password"
	cfg, err := config.Parse(w.a.cfg.Path, []byte(referenceConfig))
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	return w, w.a.stderr.(*bytes.Buffer)
}

// A setting that refers to a secret is secret as it is written too, not only filled in.
func TestListJSONMasksTheTextBesideASecretReference(t *testing.T) {
	w, out := newReferenceWorld(t)
	cmd := w.a.listCmd()
	cmd.SetArgs([]string{"--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var list []struct{ Settings map[string]string }
	if err := json.Unmarshal(out.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"env.API_TOKEN":  mask,
		"env.CONN_URL":   mask,
		"env.VIA":        mask,
		"env.SHELL_URL":  mask,
		"env.LINKED":     "${env.API_TOKEN}",
		"env.HOSTNAME_X": "db.example",
		"env.API_BASE":   "http://${env.HOSTNAME_X}",
	} {
		if got := list[0].Settings[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if got := list[1].Settings; got["env.DSN"] != mask || got["secrets.DB_PASSWORD"] != "stored/DB_PASSWORD" {
		t.Errorf("stored = %v", got)
	}
}

func TestShowMasksTheTextBesideASecretReference(t *testing.T) {
	w, out := newReferenceWorld(t)
	for _, asJSON := range []bool{false, true} {
		if err := w.a.showContext(terminal.Frame{Context: "demo"}, asJSON); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(out.String(), "zz-") {
		t.Errorf("show printed a secret:\n%s", out)
	}
	if !strings.Contains(out.String(), "= http://${env.HOSTNAME_X}") {
		t.Errorf("show lost the reference text of an ordinary setting:\n%s", out)
	}
}

// The saved value is judged by what it refers to, not by what replaced it in this terminal.
func TestTheSavedValueStaysMaskedWhenAnOrdinaryOneReplacedIt(t *testing.T) {
	w, out := newReferenceWorld(t)
	w.switchTo(terminal.Frame{Context: "demo", Set: map[string]string{"env.CONN_URL": "plain.example"}})
	if err := w.a.showTerminal(false, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "zz-connpass") || !strings.Contains(out.String(), "changed here, saved: "+mask) {
		t.Errorf("status:\n%s", out)
	}
}

func TestHistoryKeepsNoTextBesideASecretReference(t *testing.T) {
	w, _ := newReferenceWorld(t)
	w.a.logHistory("use", terminal.Frame{Context: "demo", Set: map[string]string{
		"env.CONN_URL": "zz-typed@${env.SHELL_URL}", "env.HOSTNAME_X": "other.example"}})
	b, err := os.ReadFile(w.a.historyPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "zz-") || !strings.Contains(string(b), "other.example") {
		t.Errorf("history: %s", b)
	}
}

func TestAnEditReportsNeitherTextBesideASecretReference(t *testing.T) {
	w, out := newReferenceWorld(t)
	next, err := config.Parse(w.a.cfg.Path, []byte(strings.ReplaceAll(strings.ReplaceAll(referenceConfig, "zz-connpass", "zz-other"), "db.example", "new.example")))
	if err != nil {
		t.Fatal(err)
	}
	w.a.printConfigChanges(w.a.cfg, next, false)
	if strings.Contains(out.String(), "zz-") || !strings.Contains(out.String(), "db.example → new.example") {
		t.Errorf("edit:\n%s", out)
	}
}

// A lane whose setting refers to a secret is masked like any other setting.
func TestHereMasksALaneThatRefersToASecret(t *testing.T) {
	w := newHereWorld(t)
	w.env["CLUSTER_TOKEN"] = "payments-staging"
	w.a.cfg.Contexts["ledger"].Settings = config.Settings{
		"kubernetes.context": "${CLUSTER_TOKEN}", "kubernetes.namespace": "zz-ns-${CLUSTER_TOKEN}"}
	frame := terminal.Frame{Context: "ledger"}
	d := &hereData{a: w.a}
	check := func(when string, lanes []ui.HereLane) {
		t.Helper()
		for _, label := range []string{"kubectl", "namespace"} {
			if got := lane(t, lanes, label); got.Value != mask {
				t.Errorf("%s: %s lane = %+v", when, label, got)
			}
		}
	}
	check("preview", d.bringFrame(frame).Lanes)
	w.switchTo(frame)
	check("terminal", w.a.hereTerminal().Lanes)
}

// An ordinary value that happens to equal a secret, or to contain one, is still shown.
func TestAnOrdinaryValueLikeASecretIsShown(t *testing.T) {
	w := newHereWorld(t)
	w.a.cfg.Contexts["checkout-staging"].Settings["env.API_TOKEN"] = "staging"
	out := w.a.stderr.(*bytes.Buffer)
	if err := w.a.showContext(terminal.Frame{Context: "checkout-staging"}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "kubectl uses context payments-staging") {
		t.Errorf("show:\n%s", out)
	}
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	lanes := w.a.hereTerminal().Lanes
	for label, want := range map[string]string{"APP_ENV": "staging", "kubectl": "payments-staging", "AWS": "payments-staging", "API_TOKEN": mask} {
		if got := lane(t, lanes, label).Value; got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
}

// Text typed for production is asked about by name, never with a password in it.
func TestTheProductionQuestionMasksASecretReference(t *testing.T) {
	w := newHereWorld(t)
	f := terminal.Frame{Context: "docs", Set: map[string]string{"env.API_TOKEN": "x", "aws.profile": "prod-zz-pass-${env.API_TOKEN}"}}
	if got := strings.Join(w.a.guardingLanes(f), ""); got != "aws is "+mask+", which looks like production" {
		t.Error(got)
	}
}

func TestPlanUsesKeychainValuesInReferences(t *testing.T) {
	w, _ := newReferenceWorld(t)
	w.a.cfg.Contexts["stored"].Settings = config.Settings{
		"secrets.SEGMENT": "stored/segment",
		"env.SHORT_URL":   "postgres://orders:${SEGMENT}@db.example/orders",
		"env.LONG_URL":    "postgres://orders:${secrets.SEGMENT}@db.example/orders",
		"env.ALIAS_URL":   "${env.LONG_URL}",
	}
	w.env["SEGMENT"] = "value from the shell"
	w.a.world.Secrets = func() (plugins.SecretStore, error) {
		return templateStore{"stored/segment": "synthetic-'${keep-literal}'"}, nil
	}
	p, err := w.a.planHere(terminal.Frame{Context: "stored"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SHORT_URL", "LONG_URL", "ALIAS_URL"} {
		var got terminal.Var
		for _, v := range p.vars() {
			if v.Name == name {
				got = v
			}
		}
		if want := "postgres://orders:synthetic-'${keep-literal}'@db.example/orders"; got.Value == nil || *got.Value != want || !got.Secret {
			t.Errorf("%s did not get the secret URL and its mask", name)
		}
	}
}

func TestAKeychainReferenceKeepsALiteralTilde(t *testing.T) {
	w, _ := newReferenceWorld(t)
	w.a.cfg.Contexts["stored"].Settings["env.DSN"] = "${DB_PASSWORD}"
	w.a.world.Secrets = func() (plugins.SecretStore, error) {
		return templateStore{"stored/DB_PASSWORD": "~/literal"}, nil
	}
	p, err := w.a.planHere(terminal.Frame{Context: "stored"})
	if err != nil {
		t.Fatal(err)
	}
	if p.settings["env.DSN"] != "~/literal" {
		t.Fatal("the keychain value was changed")
	}
}

func TestPlanNamesTheSettingAndTheMissingKeychainItem(t *testing.T) {
	w, _ := newReferenceWorld(t)
	w.a.world.Secrets = func() (plugins.SecretStore, error) { return templateStore{}, nil }
	_, err := w.a.planHere(terminal.Frame{Context: "stored"})
	if err == nil || !strings.Contains(err.Error(), `env.DSN uses ${secrets.DB_PASSWORD}: secrets.DB_PASSWORD: test keychain has no item "stored/DB_PASSWORD"`) {
		t.Fatalf("plan error = %v", err)
	}
}

type templateStore map[string]string

func (templateStore) Where() string { return "test keychain" }

func (s templateStore) Get(item string) (string, error) {
	value, ok := s[item]
	if !ok {
		return "", secret.ErrNotFound
	}
	return value, nil
}
