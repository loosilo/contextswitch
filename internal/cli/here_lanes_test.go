package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func choiceNames(cs []ui.HereContext) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name+"|"+c.Kind)
	}
	return out
}

func find(t *testing.T, cs []ui.HereContext, name, kind string) ui.HereContext {
	t.Helper()
	for _, c := range cs {
		if c.Name == name && c.Kind == kind {
			return c
		}
	}
	t.Fatalf("no %s %q in %v", kind, name, choiceNames(cs))
	return ui.HereContext{}
}

func TestTheAWSLaneCanTakeFromContextsThatSetAWSThenFromRoles(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	got := (&hereData{a: w.a}).LaneChoices("aws")
	want := []string{"checkout-prod|", "checkout-staging|", "payments-prod/ReadOnly|role", "payments-staging/Developer|role"}
	if strings.Join(choiceNames(got), " ") != strings.Join(want, " ") {
		t.Fatalf("choices = %v, want %v", choiceNames(got), want)
	}
	if !find(t, got, "checkout-prod", "").Production || !find(t, got, "payments-prod/ReadOnly", "role").Production {
		t.Error("a production context, or a role named for production, is not marked")
	}
	if find(t, got, "checkout-staging", "").Production || find(t, got, "payments-staging/Developer", "role").Production {
		t.Error("an ordinary choice is marked production")
	}
}

func TestTheKubectlLaneListsTheSharedKubeconfigsContextsNotTheTerminalsOwn(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "ledger"}) // writes this terminal's own kubeconfig, with one context
	got := (&hereData{a: w.a}).LaneChoices("kubectl")
	for _, want := range []string{"ledger|", "checkout-staging|", "rancher-desktop|cluster", "payments-prod|cluster"} {
		if !strings.Contains(" "+strings.Join(choiceNames(got), " ")+" ", " "+want+" ") {
			t.Errorf("%s is not offered: %v", want, choiceNames(got))
		}
	}
	if !find(t, got, "payments-prod", "cluster").Production {
		t.Error("a cluster named for production is not marked")
	}
	if strings.Contains(strings.Join(choiceNames(got), " "), "docs") {
		t.Errorf("docs sets no kubectl, and is offered: %v", choiceNames(got))
	}
}

func TestAContextThatAsksWhyMakesItsOwnProfileAndClusterProductionWhateverTheyAreCalled(t *testing.T) {
	w := newHereWorld(t)
	data := `contexts:
  vault:
    confirm: true
    aws: {profile: acct-9/Admin}
    kubernetes: {context: eks-9}
`
	if err := os.WriteFile(w.a.cfg.Path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	w.a.cfg = nil
	if err := w.a.load(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		lane, value string
		want        bool
	}{
		{"aws", "acct-9/Admin", true}, {"kubectl", "eks-9", true},
		{"aws", "acct-8/Admin", false}, {"kubectl", "eks-8", false},
		{"aws", "payments-prod/Admin", true}, {"kubectl", "prod-eks", true}, {"kubectl", "eks.production", true},
		{"aws", "payments-nonprod/Admin", false}, {"kubectl", "product-eks", false},
	} {
		if got := w.a.productionValue(c.lane, c.value); got != c.want {
			t.Errorf("productionValue(%s, %q) = %v, want %v", c.lane, c.value, got, c.want)
		}
	}
}

func TestAProductionClusterTypedByHandGuardsTheMixSoSaveCannotCarryItWithoutConfirm(t *testing.T) {
	w := newHereWorld(t)
	cur := terminal.Frame{Context: "checkout-staging"}
	byHand := cur.WithLane("kubectl", config.Settings{"kubernetes.context": "payments-prod"}, w.a.savedSettings("checkout-staging"), "")
	parts := w.a.guardingLanes(byHand)
	if len(parts) != 1 || parts[0] != "kubectl is payments-prod, which looks like production" {
		t.Fatalf("guardingLanes = %q", parts)
	}
	if note := w.a.guardNote(byHand, "mix", true); note == "" {
		t.Error("saving the mix would not set confirm")
	}
	own := cur.WithLane("kubectl", config.Settings{"kubernetes.context": "ledger-dev"}, w.a.savedSettings("checkout-staging"), "")
	if parts := w.a.guardingLanes(own); len(parts) != 0 {
		t.Errorf("an ordinary cluster typed by hand guards: %q", parts)
	}
}

func TestOnlyALaneThatDiffersFromTheHeadingsContextSaysWhereItComesFrom(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	for _, l := range w.a.hereTerminal().Lanes {
		if l.Source != "" {
			t.Errorf("%s says %q while the terminal is as its context has it", l.Label, l.Source)
		}
	}
	if w.a.hereTerminal().Mix {
		t.Error("a terminal as its context has it has a mix to save")
	}
	w.switchTo(w.a.state.Frame.WithLane("kubectl", w.a.savedSettings("ledger"), w.a.savedSettings("checkout-staging"), "ledger"))
	got := w.a.hereTerminal()
	if !got.Mix {
		t.Error("a mix has nothing to save")
	}
	for label, want := range map[string]string{"AWS": "", "kubectl": "from ledger", "namespace": "", "APP_ENV": ""} {
		if l := lane(t, got.Lanes, label); l.Source != want {
			t.Errorf("%s says %q, want %q", label, l.Source, want)
		}
	}
	w.switchTo(w.a.state.Frame.WithLane("aws", config.Settings{"aws.profile": "payments-prod/ReadOnly"}, w.a.savedSettings("checkout-staging"), ""))
	if l := lane(t, w.a.hereTerminal().Lanes, "AWS"); l.Source != "by hand" {
		t.Errorf("AWS says %q, want by hand", l.Source)
	}
}

func TestChoosingAContextForALaneShowsWhatItBringsAndWhatItReplaces(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	got := (&hereData{a: w.a}).BringLane("kubectl", ui.HereContext{Name: "ledger"})
	if got.Name != "checkout-staging" || got.Production {
		t.Fatalf("terminal = %+v", got)
	}
	k, n, aws := lane(t, got.Lanes, "kubectl"), lane(t, got.Lanes, "namespace"), lane(t, got.Lanes, "AWS")
	if k.Value != "ledger-dev" || k.Was != "payments-staging" || k.Source != "from ledger" {
		t.Errorf("kubectl = %+v", k)
	}
	if n.Value != "jobs" || n.Was != "checkout" {
		t.Errorf("namespace = %+v", n)
	}
	if aws.Was != "" || aws.Source != "" {
		t.Errorf("AWS, which stays, = %+v", aws)
	}
	if folder := lane(t, got.Lanes, "folder"); folder.Was != "" {
		t.Errorf("a lane switch does not move the folder: %+v", folder)
	}
}

func TestChoosingARoleForALaneIsByHandAndAProductionOneTurnsTheBarRed(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	d := &hereData{a: w.a}
	got := d.BringLane("aws", ui.HereContext{Name: "payments-prod/ReadOnly", Kind: "role", Production: true})
	aws := lane(t, got.Lanes, "AWS")
	if aws.Value != "payments-prod" || aws.Role != "ReadOnly" || aws.Was != "payments-staging  Developer" || aws.Source != "by hand" {
		t.Errorf("AWS = %+v", aws)
	}
	if !got.Production || !got.Putback {
		t.Errorf("terminal = %+v, want production with something to put back", got)
	}
}

func TestANameThatIsAContextAlreadyCannotBeTheMix(t *testing.T) {
	w := newHereWorld(t)
	d := &hereData{a: w.a}
	if got := d.CheckName("ledger"); got != "ledger is already a context" {
		t.Errorf("CheckName(ledger) = %q", got)
	}
	if got := d.CheckName("ledger-prod"); got != "" {
		t.Errorf("CheckName(ledger-prod) = %q", got)
	}
}

func TestTakingALaneBackFromTheTerminalsOwnProductionContextDoesNotAskWhy(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-prod"})
	got := (&hereData{a: w.a}).LaneChoices("aws")
	if find(t, got, "checkout-prod", "").Production {
		t.Error("the terminal's own context asks why, but `coswitch take` does not")
	}
}

func byHand(t *testing.T, a *app, cur terminal.Frame, lane, value string) terminal.Frame {
	t.Helper()
	f, err := a.laneFrame(cur, lane, value, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// A terminal with no context can switch a lane by hand and then save the mix: nothing extends, and
// nothing is looked up under an empty name.
func TestSavingAMixInATerminalWithNoContextDoesNotLookUpAnEmptyContext(t *testing.T) {
	w := newHereWorld(t)
	ordinary := byHand(t, w.a, terminal.Frame{}, "aws", "payments-staging/Developer")
	if note := w.a.guardNote(ordinary, "solo", true); note != "" {
		t.Errorf("guardNote = %q for an ordinary profile", note)
	}
	prod := byHand(t, w.a, terminal.Frame{}, "aws", "payments-prod/ReadOnly")
	if note := w.a.guardNote(prod, "solo", true); note != "aws is payments-prod/ReadOnly, which looks like production" {
		t.Errorf("guardNote = %q for a production profile", note)
	}
}

func TestAProductionClusterThatIsAlreadyTheTerminalsDoesNotAskWhyAgain(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-prod"}) // kubectl is payments-prod
	d := &hereData{a: w.a}
	if find(t, d.LaneChoices("kubectl"), "payments-prod", "cluster").Production {
		t.Error("choosing payments-prod asks why, but `coswitch lane kubectl payments-prod` does not")
	}
	if find(t, d.LaneChoices("kubectl"), "ledger-dev", "cluster").Production {
		t.Error("an ordinary cluster is marked production")
	}
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	if !find(t, d.LaneChoices("kubectl"), "payments-prod", "cluster").Production {
		t.Error("payments-prod no longer asks why on a terminal that is not on it")
	}
}

func TestANameWithASpaceIsRefusedAndSaysWhatToUseInstead(t *testing.T) {
	w := newHereWorld(t)
	d := &hereData{a: w.a}
	if got := d.CheckName("acme mix"); got != "a name cannot have a space; try acme-mix" {
		t.Errorf("CheckName = %q", got)
	}
	if got := d.CheckName("acme\tmix"); got == "" {
		t.Error("a tab is accepted")
	}
}

func TestAnUnsetNamespaceIsDefaultInWhatSavePrintsAndIsLeftOutOfWhatItWrites(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "ledger"}) // ledger sets namespace jobs
	// kubectl switched by hand to a cluster, with no namespace: the cluster's own
	w.switchTo(byHand(t, w.a, w.a.state.Frame, "kubectl", "ledger-dev"))
	if err := w.a.save([]string{"solo"}, true, true); err != nil {
		t.Fatal(err)
	}
	out := w.a.stderr.(*bytes.Buffer).String()
	if !strings.Contains(out, "  kubernetes.namespace: default\n") {
		t.Errorf("save does not say the namespace is default:\n%s", out)
	}
	if strings.Contains(out, "(empty)") || strings.Contains(out, `""`) || strings.Contains(out, "kubectl_namespace") {
		t.Errorf("save shows an empty value or an internal key:\n%s", out)
	}
	if got := w.a.laneValue("kubectl", config.Settings{"kubernetes.context": "ledger-dev"}); got != "ledger-dev, namespace default" {
		t.Errorf("laneValue = %q", got)
	}
}

func TestWhatAnAloneSwitchLeavesUnchangedIsWordWrappedToTheTerminalNotLeftToWrapMidWord(t *testing.T) {
	w := newHereWorld(t)
	foot := "acme-payments-production-readonly's other lanes and ~/.config/coswitch/config.yaml are unchanged. Undo: coswitch back"
	for _, width := range []int{60, 80} {
		w.a.width = width
		got := w.a.fit(foot)
		for _, line := range strings.Split(got, "\n") {
			if n := ansi.StringWidth(line); n > width {
				t.Errorf("at %d columns a line is %d wide: %q", width, n, line)
			}
		}
		if strings.ReplaceAll(got, "\n", " ") != foot {
			t.Errorf("fit changed the words: %q", got)
		}
	}
	w.a.width = 0 // not a terminal: the line is left whole for the next program
	if got := w.a.fit(foot); got != foot {
		t.Errorf("fit cut a line that is not read in a terminal: %q", got)
	}
}

func TestTheNamespaceOfAClusterThatHasItsOwnIsNotDefault(t *testing.T) {
	w := newHereWorld(t)
	kubeconfig := strings.Replace(hereKube, "- {name: ledger-dev, context: {cluster: ledger-dev, user: u}}",
		"- {name: ledger-dev, context: {cluster: ledger-dev, user: u, namespace: jobs-own}}", 1)
	if err := os.WriteFile(filepath.Join(w.a.home, ".kube", "config"), []byte(kubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := w.a.laneValue("kubectl", config.Settings{"kubernetes.context": "ledger-dev"}); got != "ledger-dev, namespace jobs-own" {
		t.Errorf("laneValue = %q, want the cluster's own namespace", got)
	}
	if got := w.a.laneValue("kubectl", config.Settings{"kubernetes.context": "payments-staging"}); got != "payments-staging, namespace default" {
		t.Errorf("laneValue = %q for a cluster with none", got)
	}
}

func TestTheClusterNamespaceIsReadFromTheSameKubeconfigsKubectlSees(t *testing.T) {
	w := newHereWorld(t)
	eks := "apiVersion: v1\nkind: Config\nclusters:\n- {name: eks-1, cluster: {server: \"https://eks.example\"}}\n" +
		"contexts:\n- {name: eks-1, context: {cluster: eks-1, user: u, namespace: eks-own}}\nusers:\n- {name: u, user: {}}\n"
	if err := os.WriteFile(filepath.Join(config.Dir(w.a.home), "eks.kubeconfig"), []byte(eks), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := w.a.clusterNamespace("eks-1"); got != "eks-own" {
		t.Errorf("clusterNamespace(eks-1) = %q, want the namespace discover's kubeconfig gives it", got)
	}
}

const huntEKS = `apiVersion: v1
kind: Config
clusters:
- {name: harbor-dev/orders, cluster: {server: "https://eks-dev.example"}}
- {name: harbor-prod/orders, cluster: {server: "https://eks-prod.example"}}
contexts:
- {name: harbor-dev/orders, context: {cluster: harbor-dev/orders, user: u}}
- {name: harbor-prod/orders, context: {cluster: harbor-prod/orders, user: u}}
users:
- {name: u, user: {}}
`

func TestTheKubectlFindOffersTheClustersDiscoverFoundAndAProductionOneAsksWhy(t *testing.T) {
	w := newHereWorld(t)
	if err := os.WriteFile(filepath.Join(config.Dir(w.a.home), "eks.kubeconfig"), []byte(huntEKS), 0o600); err != nil {
		t.Fatal(err)
	}
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	got := (&hereData{a: w.a}).LaneChoices("kubectl")
	if find(t, got, "harbor-dev/orders", "cluster").Production {
		t.Error("an ordinary EKS cluster is marked production")
	}
	if !find(t, got, "harbor-prod/orders", "cluster").Production {
		t.Error("a production EKS cluster does not ask why")
	}
}

func TestAContextIsFoundForALaneByThatLanesOwnValuesNotTheOthers(t *testing.T) {
	w := newHereWorld(t)
	d := &hereData{a: w.a}
	// checkout-staging's AWS account is payments-staging; its kube context is payments-staging too, so
	// look for the AWS session name, which only the AWS fields carry
	search := func(lane, context string) string { return find(t, d.LaneChoices(lane), context, "").Search }
	if s := search("kubectl", "checkout-staging"); strings.Contains(s, "harbor") || strings.Contains(s, "Developer") || !strings.Contains(s, "payments-staging") {
		t.Errorf("the kubectl find matches by %q", s)
	}
	if s := search("aws", "checkout-staging"); !strings.Contains(s, "harbor") || !strings.Contains(s, "Developer") || strings.Contains(s, "checkout ") {
		t.Errorf("the aws find matches by %q", s)
	}
}

func TestAValueSharedWithAContextThatDoesNotAskIsNotProduction(t *testing.T) {
	w := newHereWorld(t)
	cfg, err := config.Parse("f", []byte("contexts:\n  live: {docker: shared, node: '22', confirm: true}\n  dev: {docker: shared}\n"))
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	for _, c := range []struct {
		lane, value string
		want        bool
	}{{"docker", "shared", false}, {"node", "22", true}, {"docker", "acme-prod", true}, {"docker", "colima", false}} {
		if got := w.a.productionValue(c.lane, c.value); got != c.want {
			t.Errorf("%s %s: production %v", c.lane, c.value, got)
		}
	}
}

func TestAVariableIsChangedWhereItIs(t *testing.T) {
	newHereWorld(t) // the names of the lanes are known once a plugin list is
	c, err := config.Parse("f", []byte("contexts:\n  a:\n    env:\n      A: old\n    variables:\n      B: old\n"))
	if err != nil {
		t.Fatal(err)
	}
	c.Set("a", "env.A", "one")
	c.Set("a", "env.B", "two")
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if want := "contexts:\n  a:\n    env:\n      A: one\n    variables:\n      B: two\n"; string(b) != want {
		t.Errorf("got:\n%s", b)
	}
}

func TestAValueStillBeingTypedStartsNothing(t *testing.T) {
	w := newHereWorld(t)
	ran := filepath.Join(t.TempDir(), "ran")
	tool, err := plugins.ParseTool("acme", []byte("sets: ACME\ncheck: echo \"$VALUE\" >> "+ran+"; false\n"))
	if err != nil {
		t.Fatal(err)
	}
	w.a.reg = plugins.NewRegistry([]plugins.Plugin{tool})
	d := &hereData{a: w.a}
	c, ok := d.Typed("acme", "pro")
	if !ok {
		t.Fatal("no value can be typed")
	}
	c.Typed = true
	if got := lane(t, d.BringLane("acme", c).Lanes, "acme"); got.Value != "pro" {
		t.Errorf("lane %+v", got)
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("the check ran with %q", b)
	}
}
