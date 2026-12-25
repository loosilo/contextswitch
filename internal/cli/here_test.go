package cli

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

const hereConfig = `contexts:
  checkout-staging:
    folder: ~/code/checkout
    aws: {profile: payments-staging/Developer}
    kubernetes: {context: payments-staging, namespace: checkout}
    env: {APP_ENV: staging}
  checkout-prod:
    confirm: true
    folder: ~/code/checkout
    aws: {profile: payments-prod/ReadOnly}
    kubernetes: {context: payments-prod, namespace: checkout}
    env: {APP_ENV: prod}
  ledger:
    kubernetes: {context: ledger-dev, namespace: jobs}
  docs:
    env: {NODE_ENV: development}
`

const hereAWS = `[sso-session harbor]
sso_start_url = https://harbor.awsapps.com/start
sso_region = eu-west-1

[profile payments-staging/Developer]
# account: payments-staging
sso_session = harbor
sso_account_id = 111122220000
sso_role_name = Developer

[profile payments-prod/ReadOnly]
# account: payments-prod
sso_session = harbor
sso_account_id = 111122220001
sso_role_name = ReadOnly
`

const hereKube = `apiVersion: v1
kind: Config
current-context: rancher-desktop
clusters:
- {name: payments-staging, cluster: {server: "https://127.0.0.1:6441"}}
- {name: payments-prod, cluster: {server: "https://127.0.0.1:6442"}}
- {name: ledger-dev, cluster: {server: "https://127.0.0.1:6443"}}
- {name: rancher-desktop, cluster: {server: "https://127.0.0.1:6444"}}
contexts:
- {name: payments-staging, context: {cluster: payments-staging, user: u}}
- {name: payments-prod, context: {cluster: payments-prod, user: u}}
- {name: ledger-dev, context: {cluster: ledger-dev, user: u}}
- {name: rancher-desktop, context: {cluster: rancher-desktop, user: u}}
users:
- {name: u, user: {}}
`

// hereWorld is a terminal in a made-up home: AWS profiles with a sign-in that has 7h41m left, four kube
// contexts, and four coswitch contexts. env is this terminal's environment.
type hereWorld struct {
	a   *app
	env map[string]string
	t   *testing.T
}

func newHereWorld(t *testing.T) *hereWorld {
	t.Helper()
	home := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("COSWITCH_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "") // CI sets it, and the config would then be read from outside the made-up home
	t.Setenv("AWS_CONFIG_FILE", "")
	t.Setenv("COSWITCH_PID", "4242")
	write(".config/coswitch/config.yaml", hereConfig)
	write(".aws/config", hereAWS)
	write(".kube/config", hereKube)
	sum := sha1.Sum([]byte("harbor"))
	expires := time.Now().Add(7*time.Hour + 41*time.Minute + 30*time.Second).UTC().Format(time.RFC3339)
	write(".aws/sso/cache/"+hex.EncodeToString(sum[:])+".json", fmt.Sprintf(`{"accessToken":"made-up","expiresAt":%q}`, expires))
	if err := os.MkdirAll(filepath.Join(home, "code", "checkout"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(home, "code", "checkout"))

	w := &hereWorld{env: map[string]string{}, t: t}
	cfg, err := config.Load(config.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	w.a = &app{home: home, cfg: cfg, reg: plugins.NewRegistry(nil), state: &terminal.State{}, stderr: out, stdout: out,
		world:  plugins.World{Home: home, ConfDir: config.Dir(home), StateDir: filepath.Join(home, ".local", "state", "coswitch")},
		lookup: func(k string) (string, bool) { v, ok := w.env[k]; return v, ok }}
	return w
}

// switchTo moves the terminal to a context as `coswitch use` does: its kubeconfig is written, and the
// variables it sets are in the environment.
func (w *hereWorld) switchTo(frame terminal.Frame) {
	w.t.Helper()
	p, err := w.a.planHere(frame)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.a.applyFiles(w.a.fileChanges(terminalID(), p.effect.Files)); err != nil {
		w.t.Fatal(err)
	}
	p.frame.Guarded = p.context != nil && p.context.Confirm
	w.a.state.Frame = p.frame
	for _, c := range w.a.state.Apply(p.vars(), p.dirs(), w.a.lookup) {
		if c.New == nil {
			delete(w.env, c.Name)
		} else {
			w.env[c.Name] = *c.New
		}
	}
}

// plain is a lane without what the form and an empty value need, which every lane of its key has alike.
func plain(l ui.HereLane) ui.HereLane {
	l.Key, l.Empty = "", ""
	return l
}

func lane(t *testing.T, lanes []ui.HereLane, label string) ui.HereLane {
	t.Helper()
	for _, l := range lanes {
		if l.Label == label {
			return plain(l)
		}
	}
	t.Fatalf("no %s lane in %+v", label, lanes)
	return ui.HereLane{}
}

func TestHereChecksEveryLaneOfATerminalAsItWasSwitched(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	got := w.a.hereTerminal()
	if got.Name != "checkout-staging" || got.Production || got.Putback || got.Problem != "" {
		t.Fatalf("terminal = %+v", got)
	}
	want := []ui.HereLane{
		{Label: "AWS", Value: "payments-staging", Role: "Developer", Check: true, Note: "7h41m left"},
		{Label: "kubectl", Value: "payments-staging", Check: true},
		{Label: "namespace", Value: "checkout", Check: true},
		{Label: "APP_ENV", Value: "staging", Check: true},
		{Label: "folder", Value: "~/code/checkout", Check: true},
	}
	if len(got.Lanes) != len(want) {
		t.Fatalf("lanes = %+v", got.Lanes)
	}
	for i, l := range want {
		if !reflect.DeepEqual(plain(got.Lanes[i]), l) {
			t.Errorf("lane %d = %+v, want %+v", i, got.Lanes[i], l)
		}
	}
}

func TestHereShowsWhatIsReallyThereAndWhatItShouldBeWhenSomethingChangedOutsideCoswitch(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	w.env["AWS_PROFILE"] = "payments-prod/ReadOnly"
	w.env["APP_ENV"] = "oops"
	// kubectl config set-context --current --namespace=payments writes into the terminal's own file
	kubeFile := (plugins.Kubernetes{}).Kubeconfig(&plugins.Input{World: w.a.world, Terminal: terminalID()})
	data, err := os.ReadFile(kubeFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kubeFile, bytes.ReplaceAll(data, []byte("checkout"), []byte("payments")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(w.a.home)

	got := w.a.hereTerminal()
	if !got.Putback {
		t.Error("a terminal with changed lanes offers nothing to put back")
	}
	for label, want := range map[string]ui.HereLane{
		"AWS":       {Label: "AWS", Value: "payments-prod", Role: "ReadOnly", Off: true, Note: "should be payments-staging  Developer"},
		"APP_ENV":   {Label: "APP_ENV", Value: "oops", Off: true, Note: "should be staging"},
		"namespace": {Label: "namespace", Value: "payments", Off: true, Note: "should be checkout"},
		"folder":    {Label: "folder", Value: "~", Off: true, Note: "should be ~/code/checkout"},
		"kubectl":   {Label: "kubectl", Value: "payments-staging", Check: true},
	} {
		if l := lane(t, got.Lanes, label); !reflect.DeepEqual(l, want) {
			t.Errorf("%s = %+v, want %+v", label, l, want)
		}
	}
}

func TestHereTellsAFolderThatIsInsideTheContextsFolderIsStillThere(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	sub := filepath.Join(w.a.home, "code", "checkout", "api")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	if l := lane(t, w.a.hereTerminal().Lanes, "folder"); !l.Check || l.Off {
		t.Errorf("a subfolder of the context's folder = %+v", l)
	}
}

func TestHereOffersToPutBackAMixOfLanes(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	next := w.a.state.Frame.WithLane("kubectl", w.a.savedSettings("ledger"), w.a.savedSettings("checkout-staging"), "ledger")
	w.switchTo(next)
	got := w.a.hereTerminal()
	if !got.Putback {
		t.Error("a mix has nothing to put back")
	}
	if l := lane(t, got.Lanes, "kubectl"); l.Value != "ledger-dev" || !l.Check {
		t.Errorf("kubectl = %+v", l)
	}
}

func TestHereKnowsAProductionTerminal(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-prod"})
	if got := w.a.hereTerminal(); !got.Production || got.Name != "checkout-prod" {
		t.Fatalf("terminal = %+v", got)
	}
}

func TestHereExplainsAContextThatCannotBeWorkedOutInsteadOfShowingNothing(t *testing.T) {
	w := newHereWorld(t)
	w.a.state.Frame = terminal.Frame{Context: "gone"}
	got := w.a.hereTerminal()
	if got.Name != "gone" || !strings.Contains(got.Problem, "gone") || len(got.Lanes) != 0 {
		t.Fatalf("terminal = %+v", got)
	}
}

func TestHereOfATerminalWithNoContextShowsWhatItHasAndChecksNothing(t *testing.T) {
	w := newHereWorld(t)
	w.env["AWS_PROFILE"] = "payments-prod/ReadOnly"
	got := w.a.hereTerminal()
	if got.Name != "" || got.Putback {
		t.Fatalf("terminal = %+v", got)
	}
	if l := lane(t, got.Lanes, "AWS"); l.Value != "payments-prod" || l.Role != "ReadOnly" || l.Check {
		t.Errorf("AWS = %+v", l)
	}
	if l := lane(t, got.Lanes, "kubectl"); l.Value != "rancher-desktop" || l.Note != "~/.kube/config" {
		t.Errorf("kubectl = %+v", l)
	}
}

func TestHereBringsWhatSwitchingWouldDoAndWhatItReplaces(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	d := &hereData{a: w.a}
	got := d.Bring("ledger")
	if got.Name != "ledger" || got.Production {
		t.Fatalf("bring = %+v", got)
	}
	for label, want := range map[string]ui.HereLane{
		"kubectl":   {Label: "kubectl", Value: "ledger-dev", Was: "payments-staging"},
		"namespace": {Label: "namespace", Value: "jobs", Was: "checkout"},
		// ledger sets no profile, so switching would unset it: the lane is listed with what goes
		"AWS":     {Label: "AWS", Was: "payments-staging  Developer"},
		"APP_ENV": {Label: "APP_ENV", Was: "staging"},
	} {
		if l := lane(t, got.Lanes, label); !reflect.DeepEqual(l, want) {
			t.Errorf("%s = %+v, want %+v", label, l, want)
		}
	}
	for _, l := range got.Lanes {
		if l.Label == "folder" {
			t.Errorf("ledger has no folder, but Here lists %+v", l)
		}
	}
	prod := d.Bring("checkout-prod")
	if !prod.Production {
		t.Error("checkout-prod is not shown as production")
	}
	if l := lane(t, prod.Lanes, "AWS"); l.Value != "payments-prod" || l.Was != "payments-staging  Developer" || l.Note != "7h41m left" {
		t.Errorf("AWS of checkout-prod = %+v", l)
	}
	if l := lane(t, prod.Lanes, "namespace"); l.Was != "" {
		t.Errorf("a namespace that stays the same has a was: %+v", l)
	}
}

func TestHereSaysAnAWSSignInIsNeededBeforeSwitching(t *testing.T) {
	w := newHereWorld(t)
	sum := sha1.Sum([]byte("harbor"))
	if err := os.Remove(filepath.Join(w.a.home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json")); err != nil {
		t.Fatal(err)
	}
	got := (&hereData{a: w.a}).Bring("checkout-staging")
	if l := lane(t, got.Lanes, "AWS"); l.Note != "signs in first" {
		t.Errorf("AWS = %+v", l)
	}
}

func TestHereListsTheContextsUsedLastThenEveryOtherOneAndMarksProduction(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "docs"})
	history := ""
	for _, name := range []string{"ledger", "checkout-prod", "docs", "ledger", "gone"} {
		history += fmt.Sprintf(`{"at":"2026-12-06T10:00:00Z","command":"use","context":%q,"terminal":"1"}`+"\n", name)
	}
	history += `{"at":"2026-12-06T10:00:00Z","command":"set","context":"checkout-staging","terminal":"1"}` + "\n"
	if err := os.MkdirAll(w.a.world.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.a.historyPath(), []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	recent, all := (&hereData{a: w.a}).Contexts()
	names := func(list []ui.HereContext) string {
		var out []string
		for _, c := range list {
			out = append(out, c.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(recent); got != "ledger checkout-prod checkout-staging" {
		t.Errorf("recent = %q: last used first, each once, never this terminal's own context or one that is gone, and the few others after them", got)
	}
	if got := names(all); got != "ledger checkout-prod checkout-staging docs" {
		t.Errorf("all = %q", got)
	}
	if !all[1].Production || all[0].Production {
		t.Errorf("production = %+v", all)
	}
	if !strings.Contains(all[1].Search, "payments-prod") || !strings.Contains(all[1].Search, "ReadOnly") {
		t.Errorf("checkout-prod is found by %q", all[1].Search)
	}
}

func TestHereShowsKubectlOnAnotherClusterAsChanged(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	// kubectl config use-context ledger-dev changes the current context of the terminal's own file
	kubeFile := (plugins.Kubernetes{}).Kubeconfig(&plugins.Input{World: w.a.world, Terminal: terminalID()})
	data, err := os.ReadFile(kubeFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kubeFile, bytes.Replace(data, []byte("current-context: payments-staging"), []byte("current-context: ledger-dev"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	got := w.a.hereTerminal()
	if l := lane(t, got.Lanes, "kubectl"); !reflect.DeepEqual(l, (ui.HereLane{Label: "kubectl", Value: "ledger-dev", Off: true, Note: "should be payments-staging"})) {
		t.Errorf("kubectl = %+v", l)
	}
	if !got.Putback {
		t.Error("nothing to put back")
	}
}

// Switching to a context that does not set a lane puts back what the terminal had before coswitch
// changed it, so that is what Here shows, not "not set".
func TestHereBringsBackWhatTheTerminalHadBeforeForALaneTheContextDoesNotSet(t *testing.T) {
	w := newHereWorld(t)
	w.env["AWS_PROFILE"] = "my-own-profile"
	w.env["APP_ENV"] = "mine"
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	if w.env["APP_ENV"] != "staging" {
		t.Fatalf("setup: APP_ENV = %q", w.env["APP_ENV"])
	}
	got := (&hereData{a: w.a}).Bring("ledger")
	for label, want := range map[string]ui.HereLane{
		"AWS":     {Label: "AWS", Value: "my-own-profile", Was: "payments-staging  Developer"},
		"APP_ENV": {Label: "APP_ENV", Value: "mine", Was: "staging"},
	} {
		if l := lane(t, got.Lanes, label); !reflect.DeepEqual(l, want) {
			t.Errorf("%s = %+v, want %+v", label, l, want)
		}
	}
	// the preview is what the switch then does
	w.switchTo(terminal.Frame{Context: "ledger"})
	if w.env["AWS_PROFILE"] != "my-own-profile" || w.env["APP_ENV"] != "mine" {
		t.Errorf("after the switch AWS_PROFILE=%q APP_ENV=%q", w.env["AWS_PROFILE"], w.env["APP_ENV"])
	}
}

func TestHerePreviewsNoContextInsteadOfTheSharedNamespace(t *testing.T) {
	w := noCluster(t, newHereWorld(t))
	shared := filepath.Join(w.a.home, ".kube", "config")
	data, err := os.ReadFile(shared)
	if err != nil {
		t.Fatal(err)
	}
	personal := bytes.Replace(data, []byte("{name: rancher-desktop, context: {cluster: rancher-desktop, user: u}}"),
		[]byte("{name: rancher-desktop, context: {cluster: rancher-desktop, user: u, namespace: personal}}"), 1)
	if err := os.WriteFile(shared, personal, 0o600); err != nil {
		t.Fatal(err)
	}
	w.switchTo(terminal.Frame{Context: "checkout-staging"})

	got := (&hereData{a: w.a}).Bring("docs") // docs sets no cluster: its owned empty file blocks the shared context
	k, n := lane(t, got.Lanes, "kubectl"), lane(t, got.Lanes, "namespace")
	if k.Value != "" || k.Was != "payments-staging" || n.Value != "" || n.Was != "checkout" {
		t.Errorf("kubectl = %+v, namespace = %+v", k, n)
	}
	// the preview is what the switch then does
	w.switchTo(terminal.Frame{Context: "docs"})
	if ctx, ns, _ := w.a.kubeNow(); ctx != k.Value || ns != n.Value {
		t.Errorf("after the switch kubectl is on %s, namespace %s", ctx, ns)
	}
}

func TestWhatASwitchFromHereSaysIsTheScreensLanesAndNeverWrapsAt60Columns(t *testing.T) {
	w := newHereWorld(t)
	w.a.width = 60
	r := &hereReport{title: "Switched to a-context-with-a-rather-long-name", production: true, lanes: []ui.HereLane{
		{Label: "AWS", Value: "acme-payments-production-eu-west-1", Role: "AdministratorAccess", Was: "payments-staging  Developer"},
		{Label: "kubectl", Value: "payments-prod", Was: "rancher-desktop"},
		{Label: "namespace", Value: "checkout"},
		{Label: "AWS_SESSION_EXPIRATION", Value: "2026-12-06T17:30:00Z", Was: "2026-12-05T17:30:00Z"},
		{Label: "NODE_ENV", Was: "development"},
		{Label: "folder", Value: "~/code/a-rather-long-folder-name/with/several/parts", Was: "~/code/checkout"},
	}}
	w.a.printReport(r, []string{"two versions of python, the first is used"})
	out := w.a.stderr.(*bytes.Buffer).String()
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if n := ansi.StringWidth(line); n > 60 {
			t.Errorf("a line is %d wide: %q", n, line)
		}
	}
	for _, want := range []string{
		"Switched to a-context-with-a-rather-long-name  production\n",
		"  kubectl    payments-prod  was rancher-desktop\n",
		"  namespace  checkout\n",
		"  NODE_ENV   not set  was development\n",
		"             was payments-staging  Developer\n", // too long for the line above: under it
		"  note: two versions of python, the first is used\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	for _, internal := range []string{"aws.profile", "env.", "kubeconfig", ".yaml", "as before coswitch"} {
		if strings.Contains(out, internal) {
			t.Errorf("the report shows an internal, %q:\n%s", internal, out)
		}
	}
}

func TestPuttingBackFromHereSaysWhatChangedAndWhatItWas(t *testing.T) {
	w := newHereWorld(t)
	w.a.width = 60
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	w.env["APP_ENV"] = "oops"
	r := (&hereData{a: w.a}).report("Put back checkout-staging", "checkout-staging")
	if r == nil {
		t.Fatal("no report")
	}
	w.a.printReport(r, nil)
	got := w.a.stderr.(*bytes.Buffer).String()
	for _, want := range []string{"Put back checkout-staging\n", "  APP_ENV    staging  was oops\n", "  kubectl    payments-staging\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("put back lacks %q:\n%s", want, got)
		}
	}
}

// noCluster makes docs a context that sets the kube context to nothing, which is how one asks for no
// cluster at all.
func noCluster(t *testing.T, w *hereWorld) *hereWorld {
	t.Helper()
	w.a.cfg.Set("docs", "kubernetes.context", "")
	if err := w.a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(w.a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	return w
}

func TestAContextTouchesOnlyWhatItNames(t *testing.T) {
	w := newHereWorld(t)
	w.env["KUBERNETES_MASTER"] = "mine"
	for _, l := range (&hereData{a: w.a}).Bring("docs").Lanes {
		if l.Label == "kubectl" || l.Label == "AWS" {
			t.Errorf("switching to docs says it changes %+v", l)
		}
	}
	w.switchTo(terminal.Frame{Context: "docs"}) // says nothing about kubectl or AWS
	for _, name := range []string{"KUBECONFIG", "AWS_PROFILE", "AWS_REGION"} {
		if value, ok := w.env[name]; ok {
			t.Errorf("%s = %q", name, value)
		}
	}
	if ctx, _, _ := w.a.kubeNow(); ctx != "rancher-desktop" || w.env["KUBERNETES_MASTER"] != "mine" {
		t.Errorf("kubectl is on %q", ctx)
	}
}

func TestNoClusterUsesOnlyAnOwnedEmptyConfig(t *testing.T) {
	w := noCluster(t, newHereWorld(t))
	global := filepath.Join(w.a.home, ".kube", "config")
	original, err := os.ReadFile(global)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.a.planHere(terminal.Frame{Context: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	owned := (plugins.Kubernetes{}).Kubeconfig(p.input)
	if _, err := os.Stat(owned); !os.IsNotExist(err) {
		t.Fatalf("planning wrote the file: %v", err)
	}
	w.switchTo(terminal.Frame{Context: "docs"})
	if w.env["KUBECONFIG"] != owned {
		t.Fatalf("none exposes shared kubeconfigs: %q, want only %q", w.env["KUBECONFIG"], owned)
	}
	if ctx, _, _ := w.a.kubeNow(); ctx != "" {
		t.Fatalf("none fell back to %s", ctx)
	}
	info, err := os.Stat(owned)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("owned config mode %v", info.Mode())
	}
	after, err := os.ReadFile(global)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("none changed global kubeconfig")
	}
	w.switchTo(terminal.Frame{})
	if _, ok := w.env["KUBECONFIG"]; ok {
		t.Fatal("leaving none did not restore unset KUBECONFIG")
	}
	if ctx, _, _ := w.a.kubeNow(); ctx != "rancher-desktop" {
		t.Fatalf("leaving none did not restore baseline: %s", ctx)
	}
	if _, err := os.Stat(owned); !os.IsNotExist(err) {
		t.Fatalf("owned file retained after leaving: %v", err)
	}
}

func TestNoClusterRejectsASecretKubeconfigOverride(t *testing.T) {
	w := noCluster(t, newHereWorld(t))
	w.a.cfg.Set("docs", "secrets.KUBECONFIG", "docs/KUBECONFIG")
	if err := w.a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(w.a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	w.a.world.Secrets = func() (plugins.SecretStore, error) {
		return memorySecrets{"docs/KUBECONFIG": filepath.Join(w.a.home, ".kube", "config")}, nil
	}
	if _, err := w.a.planHere(terminal.Frame{Context: "docs"}); err == nil || !strings.Contains(err.Error(), "secrets.KUBECONFIG") {
		t.Fatalf("secret override defeated the empty config: %v", err)
	}
}

func TestNoClusterClearsAndRestoresServerOverrides(t *testing.T) {
	for _, key := range []string{"KUBERNETES_MASTER", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT"} {
		t.Run(key, func(t *testing.T) {
			w := noCluster(t, newHereWorld(t))
			w.env[key] = "saved-value"
			w.switchTo(terminal.Frame{Context: "docs"})
			if value := w.env[key]; value != "" {
				t.Fatalf("none retained %s override %q", key, value)
			}
			w.switchTo(terminal.Frame{})
			if value := w.env[key]; value != "saved-value" {
				t.Fatalf("undo lost %s override: %q", key, value)
			}
		})
	}
}

func TestNoClusterRejectsSavedServerOverrides(t *testing.T) {
	for _, key := range []string{"KUBERNETES_MASTER", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT"} {
		t.Run(key, func(t *testing.T) {
			w := noCluster(t, newHereWorld(t))
			w.a.cfg.Set("docs", "env."+key, "saved-value")
			if err := w.a.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(w.a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			w.a.cfg = cfg
			if _, err := w.a.planHere(terminal.Frame{Context: "docs"}); err == nil || !strings.Contains(err.Error(), "env."+key) {
				t.Fatalf("unsafe none override accepted: %v", err)
			}
		})
	}
}

func TestHereShowsAClusterIntroducedOutsideNone(t *testing.T) {
	w := noCluster(t, newHereWorld(t))
	w.switchTo(terminal.Frame{Context: "docs"})
	if got := w.a.hereTerminal(); got.Putback {
		t.Fatal("unchanged none needs put-back")
	}
	w.env["KUBECONFIG"] = filepath.Join(w.a.home, ".kube", "config")
	got := w.a.hereTerminal()
	if !got.Putback {
		t.Fatal("a cluster exposed outside none offers no put-back")
	}
	k := lane(t, got.Lanes, "kubectl")
	if !k.Off || k.Value != "rancher-desktop" || k.Note != "should be none" {
		t.Fatalf("none drift = %+v", k)
	}
}

func TestHandWrittenKubeconfigWinsWithoutAKubectlLane(t *testing.T) {
	for _, cleared := range []bool{false, true} {
		t.Run(fmt.Sprint(cleared), func(t *testing.T) {
			w := newHereWorld(t)
			custom := filepath.Join(w.a.home, ".kube", "client-a.yaml")
			if err := os.WriteFile(custom, []byte(hereKube), 0600); err != nil {
				t.Fatal(err)
			}
			w.a.cfg.Set("client-a", "env.KUBECONFIG", custom)
			if cleared {
				w.a.cfg.Clear("client-a", "kubernetes.context")
			}
			if err := w.a.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(w.a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			w.a.cfg = cfg
			p, err := w.a.planHere(terminal.Frame{Context: "client-a"})
			if err != nil {
				t.Fatalf("manual KUBECONFIG refused: %v", err)
			}
			if len(p.effect.Files) != 0 {
				t.Fatal("manual config also planned an unused owned file")
			}
			w.switchTo(terminal.Frame{Context: "client-a"})
			if w.env["KUBECONFIG"] != custom {
				t.Fatalf("manual config lost: %q", w.env["KUBECONFIG"])
			}
		})
	}
}

func TestHereReportCallsEmptyKubectlNone(t *testing.T) {
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), stderr: &out}
	a.printReport(&hereReport{title: "Saved desk", lanes: []ui.HereLane{{Label: "kubectl", Empty: "none"}}}, nil)
	if !strings.Contains(out.String(), "kubectl    none") {
		t.Fatal(out.String())
	}
}

func TestProductionReportShowsTheWholeRoleAndProductionAt60Columns(t *testing.T) {
	w := newHereWorld(t)
	w.a.width = 60
	w.a.printReport(&hereReport{
		title: "Switched to payments-production-administratoraccess", production: true,
		lanes: []ui.HereLane{
			{Label: "AWS", Value: "acme-payments-production", Role: "AdministratorAccess", Note: "7h41m left"},
			{Label: "AWS_SESSION_EXPIRATION", Value: "2026-12-24T18:00:00Z"},
		},
	}, nil)
	out := w.a.stderr.(*bytes.Buffer).String()
	for _, want := range []string{
		"Switched to payments-production-administratoraccess\n  production\n",
		"acme-payments-production",
		"AdministratorAccess",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if width := ansi.StringWidth(line); width > 60 {
			t.Errorf("line width %d: %q", width, line)
		}
	}
}
