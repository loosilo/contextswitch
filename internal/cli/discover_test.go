package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// web takes its profile from acme, so it uses acme-dev/Admin as much as acme does.
func inheritingApp(t *testing.T, stderr *bytes.Buffer) *app {
	cfg, err := config.Parse("contexts.yaml", []byte(`contexts:
  acme:
    aws:
      profile: acme-dev/Admin
  web:
    extends: acme
    kubernetes:
      context: acme-dev/web
`))
	if err != nil {
		t.Fatal(err)
	}
	return &app{cfg: cfg, reg: plugins.NewRegistry(nil), state: &terminal.State{}, stderr: stderr,
		lookup: func(string) (string, bool) { return "", false }}
}

// emptyApp has no context yet, and a home of its own.
func emptyApp(t *testing.T, out *bytes.Buffer, home string) *app {
	t.Helper()
	a := inheritingApp(t, out)
	var err error
	a.cfg, err = config.Parse("contexts.yaml", nil)
	if err != nil {
		t.Fatal(err)
	}
	a.home = home
	a.world = plugins.World{Home: home, ConfDir: filepath.Join(home, ".config", "coswitch"), StateDir: filepath.Join(home, ".local", "state", "coswitch")}
	a.cfg.Path = filepath.Join(home, ".config", "coswitch", "config.yaml")
	return a
}

// addContext gives a the context name with these settings.
func addContext(a *app, name string, settings config.Settings, extends string) {
	a.cfg.Contexts[name] = &config.Context{Name: name, Settings: settings, Extends: extends}
	a.cfg.Order = append(a.cfg.Order, name)
}

func TestDiscoverWarnsAboutAnInheritedProfile(t *testing.T) {
	var out bytes.Buffer
	inheritingApp(t, &out).warnGone(found{Gone: []string{"acme-dev/Admin"}})
	if !strings.Contains(out.String(), "Context web uses aws.profile acme-dev/Admin, which is gone") {
		t.Errorf("no warning for web:\n%s", out.String())
	}
}

func TestDiscoverQuotesContextInEditHint(t *testing.T) {
	var out bytes.Buffer
	a := inheritingApp(t, &out)
	a.cfg.Contexts["first user's"] = a.cfg.Contexts["web"]
	delete(a.cfg.Contexts, "web")
	a.cfg.Order[1] = "first user's"
	a.warnGone(found{Gone: []string{"acme-dev/Admin"}})
	if !strings.Contains(out.String(), "`coswitch edit "+terminal.Quote("first user's")+"`") {
		t.Fatalf("unquoted edit hint: %s", out.String())
	}
}

// awsConfig writes text as ~/.aws/config of a new home and reads it.
func awsConfig(t *testing.T, text string) (string, *aws.Config) {
	t.Helper()
	t.Setenv("AWS_CONFIG_FILE", "")
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".aws"), 0o700)
	os.WriteFile(filepath.Join(home, ".aws", "config"), []byte(text), 0o600)
	cfg, err := aws.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	return home, cfg
}

// discovered is what discover would have found reading session's accounts, with nothing unread.
func discovered(t *testing.T, a *app, cfg *aws.Config, session string, accounts []aws.Account) *discovery {
	t.Helper()
	d := &discovery{aws: cfg, eksPath: filepath.Join(a.world.ConfDir, "eks.kubeconfig"), sessions: []string{session},
		added: map[string]bool{}, unread: map[string]bool{}, profiles: map[string]*aws.Profile{}, regions: []string{"eu-west-1"}}
	d.read(cfg.Sessions[session], accounts)
	return d
}

const twoSessions = `[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-1

[sso-session other]
sso_start_url = https://other.awsapps.com/start
sso_region = eu-west-1

# BEGIN coswitch
[profile audit/ReadOnly]
sso_session = other
sso_account_id = 333333333333
sso_role_name = ReadOnly
# END coswitch
`

// northwind is a session with four of the person's own profiles. Two are on production: pay-prod
// with a role that changes things, ledger-ro with a read-only one.
const northwind = `[sso-session northwind]
sso_start_url = https://northwind.awsapps.com/start
sso_region = eu-west-1

[profile pay]
sso_session = northwind
sso_account_id = 111111111111
sso_role_name = Engineer

[profile pay-prod]
sso_session = northwind
sso_account_id = 333333333333
sso_role_name = OnCall

[profile ledger-ro]
sso_start_url = https://northwind.awsapps.com/start
sso_account_id = 555555555555
sso_role_name = ReadOnly

[profile gone-account]
sso_session = northwind
sso_account_id = 999999999999
sso_role_name = Engineer
`

var northwindAccounts = []aws.Account{
	{ID: "111111111111", Name: "payments-dev", Roles: []string{"Engineer", "Operator", "ReadOnly"}},
	{ID: "333333333333", Name: "payments-production", Roles: []string{"Admin", "Engineer", "OnCall", "ReadOnly"}},
	{ID: "444444444444", Name: "ledger-staging", Roles: []string{"Engineer", "Operator", "ReadOnly"}},
	{ID: "555555555555", Name: "ledger-production", Roles: []string{"Admin", "ReadOnly"}},
	{ID: "777777777777", Name: "network", Roles: []string{"Operator", "ReadOnly"}},
}

// summary is each pair as "account/role via", in order.
func summary(pairs []*pair) string {
	var out []string
	for _, p := range pairs {
		line := p.account + "/" + p.role
		if p.via != "" {
			line += " via " + p.via
		}
		if p.gone {
			line += " gone"
		}
		if len(p.contexts) > 0 {
			line += " context " + strings.Join(p.contexts, ",")
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestDiscoverNamesEveryRoleOfAnAccount(t *testing.T) {
	home, cfg := awsConfig(t, northwind)
	a := emptyApp(t, &bytes.Buffer{}, home)
	// A context of the person's own already has the name the Engineer role would take.
	addContext(a, "ledger-staging-engineer", config.Settings{"aws.profile": "local"}, "")
	d := discovered(t, a, cfg, "northwind", northwindAccounts[2:3])
	d.read(cfg.Sessions["northwind"], northwindAccounts[4:])
	pairs := a.pairs(d)
	d.clusters = []kube.Cluster{
		{Context: "network/edge", AccountID: "777777777777", Name: "edge", Region: "eu-west-1"},
		{Context: "network/core", AccountID: "777777777777", Name: "core", Region: "eu-west-1"},
	}
	create, _ := a.contextsFor(d, pairs, "", true)
	var got []string
	for _, c := range create {
		got = append(got, c.name+" "+c.role+" "+c.kube)
	}
	// Read-only first, then by name: ReadOnly takes the account's name.
	want := []string{
		"ledger-staging ReadOnly ",
		"ledger-staging-engineer-444444444444 Engineer ",
		"ledger-staging-operator Operator ",
		"network-edge ReadOnly network/edge",
		"network-core ReadOnly network/core",
		"network-operator-edge Operator network/edge",
		"network-operator-core Operator network/core",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("names:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestDiscoverRerunAddsOnlyNewPairsAndKeepsExistingNames(t *testing.T) {
	home, cfg := awsConfig(t, northwind+`
[profile search]
sso_session = northwind
sso_account_id = 888888888888
sso_role_name = Engineer

[profile old-pay]
sso_session = northwind
sso_account_id = 111111111111
sso_role_name = ReadOnly
`)
	a := emptyApp(t, &bytes.Buffer{}, home)
	a.cfg.Offered = map[string][]string{"111111111111": {"Engineer", "ReadOnly"}, "333333333333": nil}
	addContext(a, "payments-dev", config.Settings{"aws.profile": "pay"}, "")
	accounts := []aws.Account{
		{ID: "111111111111", Name: "payments-dev", Roles: []string{"Engineer", "Operator", "ReadOnly"}},
		{ID: "333333333333", Name: "payments-production", Roles: []string{"OnCall", "ReadOnly"}},
		{ID: "888888888888", Name: "search-dev", Roles: []string{"Engineer"}},
	}
	d := discovered(t, a, cfg, "northwind", accounts)
	// Recorded pairs without contexts stay absent; newly offered roles and accounts are imported.
	want := `payments-dev/Engineer via pay context payments-dev
payments-dev/Operator
payments-dev/ReadOnly via old-pay
payments-production/OnCall via pay-prod
payments-production/ReadOnly
search-dev/Engineer via search`
	pairs := a.pairs(d)
	if got := summary(pairs); got != want {
		t.Fatalf("pairs:\n%s\nwant:\n%s", got, want)
	}
	create, remove := a.contextsFor(d, pairs, "", true)
	if len(create) != 4 || create[0].name != "payments-dev-operator" || create[1].name != "payments-production" || create[2].name != "payments-production-oncall" || create[3].name != "search-dev" || len(remove) != 0 {
		t.Errorf("created %+v, removed %+v", create, remove)
	}
}

func TestDiscoverRemovesAContextWhoseRoleIsGoneAndNeverSwapsIt(t *testing.T) {
	home, cfg := awsConfig(t, northwind+`
# BEGIN coswitch
[profile ledger-staging/Operator]
sso_session = northwind
sso_account_id = 444444444444
sso_role_name = Operator
# END coswitch
`)
	a := emptyApp(t, &bytes.Buffer{}, home)
	a.cfg.Offered = map[string][]string{"444444444444": {"Engineer", "Operator", "ReadOnly"}}
	addContext(a, "ledger-ops", config.Settings{"aws.profile": "ledger-staging/Operator"}, "")
	accounts := []aws.Account{{ID: "444444444444", Name: "ledger-staging", Roles: []string{"Engineer", "ReadOnly"}}}
	d := discovered(t, a, cfg, "northwind", accounts)
	pairs := a.pairs(d)
	want := `ledger-staging/Engineer
ledger-staging/Operator gone context ledger-ops
ledger-staging/ReadOnly`
	if got := summary(pairs); got != want {
		t.Fatalf("pairs:\n%s\nwant:\n%s", got, want)
	}
	create, remove := a.contextsFor(d, pairs, "", true)
	if len(create) != 0 || len(remove) != 1 || remove[0].name != "ledger-ops" || remove[0].why != "role Operator is gone from AWS" {
		t.Fatalf("created %+v, removed %+v", create, remove)
	}
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.gone, ",") != "ledger-staging/Operator" || len(p.block) != 0 {
		t.Errorf("gone %v, block %v", d.gone, names(p.block))
	}
	if q := p.question(); q != "Remove 1 context and 1 profile? [Y/n] " {
		t.Errorf("question %q", q)
	}
}

// A context written before its profile exists (by hand, or from a backup) names the profile
// discover would write for the pair: it is that pair's context.
func TestDiscoverKnowsAContextByTheProfileItWillWrite(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := emptyApp(t, &bytes.Buffer{}, home)
	addContext(a, "dev", config.Settings{"aws.profile": "acme-dev/Admin"}, "")
	d := discovered(t, a, cfg, "acme", []aws.Account{{ID: "111111111111", Name: "acme-dev", Roles: []string{"Admin", "ReadOnly"}}})
	if got := summary(a.pairs(d)); got != "acme-dev/Admin context dev\nacme-dev/ReadOnly" {
		t.Errorf("pairs:\n%s", got)
	}
}

// A run that asks nobody (--yes, --json, no terminal) keeps a context whose role is gone, even one
// the person wrote by hand with settings of their own, and the plan says so.
func TestDiscoverKeepsAContextWhoseRoleIsGoneWhenNobodyIsAsked(t *testing.T) {
	home, cfg := awsConfig(t, northwind)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	a.cfg.Offered = map[string][]string{"111111111111": {"Engineer", "Operator", "ReadOnly"}}
	addContext(a, "my-pay", config.Settings{"aws.profile": "pay", "kubernetes.namespace": "orders"}, "")
	d := discovered(t, a, cfg, "northwind", []aws.Account{{ID: "111111111111", Name: "payments-dev", Roles: []string{"Operator", "ReadOnly"}}})
	pairs := a.pairs(d)

	for _, asked := range []bool{false, true} {
		create, remove := a.contextsFor(d, pairs, "", asked)
		if len(create) != 0 || len(remove) != 1 || remove[0].name != "my-pay" || remove[0].kept == asked {
			t.Fatalf("asked %v: created %+v, removed %+v", asked, create, remove)
		}
	}
	_, remove := a.contextsFor(d, pairs, "", false)
	p, err := a.planWrites(d, nil, remove)
	if err != nil {
		t.Fatal(err)
	}
	if p.writesConfig || len(p.gone) != 0 {
		t.Errorf("a run nobody was asked in would change the config: gone %+v", p.gone)
	}
	a.printPlan(d, p, false, "")
	flat := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"~/.config/coswitch/config.yaml: no context to add or remove (1 of yours kept):",
		"! my-pay role Engineer is gone from AWS; kept",
		"Run coswitch discover in a terminal to remove it.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("%d columns: %s", n, line)
		}
	}
}

func TestDiscoverWritesAProfileOnlyForWhatAKeptContextUses(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := inheritingApp(t, &bytes.Buffer{})
	a.home, a.world = home, plugins.World{Home: home, ConfDir: filepath.Join(home, "conf"), StateDir: filepath.Join(home, "state")}
	accounts := []aws.Account{
		{ID: "111111111111", Name: "acme-dev", Roles: []string{"Admin", "ReadOnly"}},
		{ID: "222222222222", Name: "acme-payments", Roles: []string{"Admin", "Developer", "ReadOnly"}},
	}
	d := discovered(t, a, cfg, "acme", accounts)
	d.keepUnread(kept(cfg, "other")) // not read this time
	d.clusters = []kube.Cluster{
		{Context: "acme-payments/api", AccountID: "222222222222", Name: "api", Profile: "acme-payments/ReadOnly"},
		{Context: "acme-dev/api", AccountID: "111111111111", Name: "api", Profile: "acme-dev/ReadOnly"},
	}
	keep := []proposal{{name: "payments", profile: "acme-payments/Developer", kube: "acme-payments/api"}}

	p, err := a.planWrites(d, keep, nil)
	if err != nil {
		t.Fatal(err)
	}
	// acme-dev/Admin is what the existing context acme uses; the Developer role is the kept
	// context's, and ReadOnly is the one its cluster signs in with. audit/ReadOnly belongs to a
	// session not read this time, so it stays as it was.
	if got := strings.Join(names(p.block), " "); got != "acme-dev/Admin acme-payments/Developer acme-payments/ReadOnly audit/ReadOnly" {
		t.Errorf("block = %s", got)
	}
	if p.unused != 2 || p.clustersSkip != 1 || len(p.clustersAdded) != 1 {
		t.Errorf("unused %d profiles and %d clusters, added %v", p.unused, p.clustersSkip, p.clustersAdded)
	}
	if q := p.question(); q != "Create 1 context, add 3 profiles and 1 cluster? [Y/n] " {
		t.Errorf("question %q", q)
	}
}

func TestDiscoverRecordsTheRolesEachAccountShowed(t *testing.T) {
	home, cfg := awsConfig(t, northwind)
	a := emptyApp(t, &bytes.Buffer{}, home)
	a.cfg.Offered = map[string][]string{"111111111111": {"Admin"}, "000000000000": {"ReadOnly"}}
	d := discovered(t, a, cfg, "northwind", []aws.Account{
		{ID: "111111111111", Name: "payments-dev", Roles: []string{"Engineer"}},
		{ID: "222222222222", Name: "payments-staging", Unread: true},
	})
	p, err := a.planWrites(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range p.offered {
		got = append(got, fmt.Sprintf("%s %v %s", o.Key, o.Roles, o.Label))
	}
	// A role seen once stays seen; an account whose roles could not be read is left for next time.
	if strings.Join(got, ", ") != "111111111111 [Admin Engineer] payments-dev" || !p.writesConfig {
		t.Errorf("recorded %v", got)
	}
}

func TestDiscoverChoosesSessionsByFlagThenConfigAndOtherwiseAsks(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	var out bytes.Buffer
	a := inheritingApp(t, &out)
	a.home = home
	if _, _, err := a.sessionsToRead(cfg, []string{"acne"}, false); err == nil || !strings.Contains(err.Error(), "has no [sso-session acne]; it has acme, other") {
		t.Errorf("unknown --session: %v", err)
	}
	if _, _, err := a.sessionsToRead(cfg, nil, false); err == nil ||
		err.Error() != "~/.aws/config has 2 SSO sessions (acme, other); choose which to read with `coswitch discover --session 'acme'`, or run discover in a terminal to be asked" {
		t.Errorf("two sessions in a script: %v", err)
	}
	a.cfg.Sessions = []string{"other"}
	if got, asked, err := a.sessionsToRead(cfg, nil, false); err != nil || asked || strings.Join(got, ",") != "other" {
		t.Errorf("from discover.sessions: %v %v %v", got, asked, err)
	}
	if got, _, _ := a.sessionsToRead(cfg, []string{"acme"}, false); strings.Join(got, ",") != "acme" {
		t.Errorf("--session should win over discover.sessions: %v", got)
	}
	if got, _, _ := a.sessionsToRead(cfg, []string{"acme", "other", "acme"}, false); strings.Join(got, ",") != "acme,other" {
		t.Errorf("a session named twice is read once: %v", got)
	}
	a.cfg.Sessions = []string{"gone"}
	if _, _, err := a.sessionsToRead(cfg, nil, false); err == nil || !strings.Contains(out.String(), "discover.sessions in contexts.yaml names gone, which ~/.aws/config does not have.") {
		t.Errorf("a session no longer in ~/.aws/config: %v\n%s", err, out.String())
	}
}

func names(ps []*aws.Profile) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

func TestDiscoverRemovesWhatAnEarlierRunWroteThatNothingUses(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := inheritingApp(t, &bytes.Buffer{})
	a.home, a.world = home, plugins.World{Home: home, ConfDir: filepath.Join(home, "conf"), StateDir: filepath.Join(home, "state")}
	// The earlier run wrote audit/ReadOnly and a cluster it signs in with; no context uses either.
	d := discovered(t, a, cfg, "other", []aws.Account{{ID: "333333333333", Name: "audit", Roles: []string{"ReadOnly"}}})
	d.known = []aws.Cluster{{Name: "logs", Region: "eu-west-1", AccountID: "333333333333", Account: "audit", Profile: "audit/ReadOnly"}}
	d.clusters = []kube.Cluster{{Context: "audit/logs", AccountID: "333333333333", Region: "eu-west-1", Name: "logs", Profile: "audit/ReadOnly"}}

	p, err := a.planWrites(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.block) != 0 || strings.Join(p.removed, ",") != "audit/ReadOnly" {
		t.Errorf("block %v, removed %v", names(p.block), p.removed)
	}
	if len(p.clusters) != 0 || len(p.clustersRemoved) != 1 {
		t.Errorf("clusters %v, removed %v", p.clusters, p.clustersRemoved)
	}
	if q := p.question(); q != "Remove 1 profile and 1 cluster? [Y/n] " {
		t.Errorf("question %q", q)
	}

	// Not read this time (a failed sign-in, an unread account): kept as it was.
	d.unread["audit/ReadOnly"] = true
	d.keptClusters = d.known
	if p, _ = a.planWrites(d, nil, nil); len(p.block) != 1 || len(p.removed) != 0 || len(p.clusters) != 1 {
		t.Errorf("unread: block %v, removed %v, clusters %v", names(p.block), p.removed, p.clusters)
	}
}

// The first run is read on macOS Terminal's default 80 columns: every line of the plan and of
// what was written fits, with account names as long as real ones.
func TestDiscoverPlanAndWriteFit80Columns(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	addContext(a, "acme-notifications-staging-operator", config.Settings{"aws.profile": "acme-notifications-staging/Operator"}, "")
	d := discovered(t, a, cfg, "acme", []aws.Account{
		{ID: "111111111111", Name: "acme-notifications-production", Roles: []string{"AdministratorAccess", "ReadOnly"}},
		{ID: "222222222222", Name: "acme-notifications-staging", Roles: []string{"NonProdAdmin", "ReadOnly"}},
		{ID: "333333333333", Name: "acme-search", Roles: []string{"ReadOnly"}},
	})
	d.asked = true
	d.gone = append(d.gone, "acme-retired-production/AdministratorAccess")
	d.clusters = []kube.Cluster{
		{Context: "acme-notifications-production/api", AccountID: "111111111111", Region: "eu-west-1", Name: "api", Profile: "acme-notifications-production/ReadOnly"},
		{Context: "acme-notifications-staging/api", AccountID: "222222222222", Region: "eu-west-1", Name: "api", Profile: "acme-notifications-staging/ReadOnly"},
	}
	pairs := a.pairs(d)
	create, remove := a.contextsFor(d, pairs, "", true)
	remove = append(remove, removal{name: "acme-notifications-staging-operator", why: "role Operator is gone from AWS"})
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		t.Fatal(err)
	}
	a.printPlan(d, p, false, "")
	if _, err := a.writePlan(p, d); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, line := range strings.Split(text, "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("%d columns: %s", n, line)
		}
	}
	flat := strings.Join(strings.Fields(text), " ")
	for _, want := range []string{
		"+ notifications-staging ReadOnly · cluster api",
		"+ notifications-staging-nonprodadmin NonProdAdmin · cluster api",
		"+ notifications-production-administratoraccess ! confirm · AdministratorAccess · cluster api",
		"- acme-notifications-staging-operator role Operator is gone from AWS",
		"each other adds its role: notifications-production-administratoraccess",
		"Wrote ~/.config/coswitch/config.yaml: 5 new contexts, 1 removed, discover settings.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
}

// A rerun beside many contexts of the person's own (other sessions, contexts without AWS) has the
// longest header: it still fits on one 80-column line, and longer lines break between words.
func TestDiscoverRerunPlanFits80ColumnsBesideManyContexts(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	for i := range 89 {
		addContext(a, fmt.Sprintf("tool-%02d", i), config.Settings{"env.TOOL": fmt.Sprint(i)}, "")
	}
	addContext(a, "payments-dev-developer", config.Settings{"aws.profile": "acme-payments-dev/Developer"}, "")
	d := discovered(t, a, cfg, "acme", []aws.Account{
		{ID: "111111111111", Name: "acme-payments-dev", Roles: []string{"NonProdAdmin"}},
	})
	d.asked = true
	d.clusters = []kube.Cluster{{Context: "acme-payments-dev/api", AccountID: "111111111111", Region: "eu-west-1", Name: "api", Profile: "acme-payments-dev/NonProdAdmin"}}
	d.goneClusters = []aws.Cluster{{Account: "acme-payments-dev", Name: "batch"}}
	create, remove := a.contextsFor(d, a.pairs(d), "", true)
	remove = append(remove, removal{name: "payments-dev-developer", why: "role Developer is gone from AWS"})
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		t.Fatal(err)
	}
	a.printPlan(d, p, false, "")
	text := out.String()
	for _, line := range strings.Split(text, "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("%d columns: %s", n, line)
		}
	}
	if want := "\n~/.config/coswitch/config.yaml: 1 to create, 1 to remove (89 of yours kept):\n"; !strings.Contains(text, want) {
		t.Errorf("no line %q in:\n%s", strings.TrimSpace(want), text)
	}
	flat := strings.Join(strings.Fields(text), " ")
	for _, want := range []string{
		"~/.config/coswitch/eks.kubeconfig: 1 cluster added, 1 cluster removed; ~/.kube/config untouched:",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
}

// "prod" inside a word ("nonprod", "product") does not make an account production; a name part
// that is "prod" or "production" does.
func TestProductionIsANamePart(t *testing.T) {
	for name, want := range map[string]bool{
		"payments-nonprod": false,
		"nonprod-admin":    false,
		"product-catalog":  false,
		"prod":             true,
		"payments-prod":    true,
		"production":       true,
		"Payments_Prod":    true,
		"acme.production":  true,
		"payments prod eu": true,
	} {
		if got := production(name); got != want {
			t.Errorf("production(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestDiscoverConfirmsOnlyProductionAccounts(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := emptyApp(t, &bytes.Buffer{}, home)
	d := discovered(t, a, cfg, "acme", []aws.Account{
		{ID: "111111111111", Name: "acme-payments-nonprod", Roles: []string{"NonProdAdmin"}},
		{ID: "222222222222", Name: "acme-payments-prod", Roles: []string{"AdministratorAccess"}},
	})
	create, _ := a.contextsFor(d, a.pairs(d), "", true)
	guarded := map[string]bool{}
	for _, c := range create {
		guarded[c.account] = c.guarded
	}
	if len(guarded) != 2 || guarded["acme-payments-nonprod"] || !guarded["acme-payments-prod"] {
		t.Fatalf("confirm by account: %v", guarded)
	}
}

func TestDiscoverSharedPrefixKeepsWholeWords(t *testing.T) {
	for _, tt := range []struct {
		names []string
		want  string
	}{
		{[]string{"acme-payments-dev", "acme-payroll-prod"}, "acme-"},
		{[]string{"acme-payments-dev"}, ""},
		{[]string{"dev", "prod"}, ""},
		{[]string{"équipe-dev", "équipe-prod"}, "équipe-"},
		{[]string{"acme-", "acme-dev"}, ""},
	} {
		var ps []*aws.Profile
		for i, n := range tt.names {
			ps = append(ps, &aws.Profile{AccountID: fmt.Sprint(i), Account: n})
		}
		if got := accountPrefix(ps); got != tt.want {
			t.Errorf("%v: %q, want %q", tt.names, got, tt.want)
		}
	}
}

func TestDiscoverPrefixDoesNotLeaveAnEmptyContextName(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := emptyApp(t, &bytes.Buffer{}, home)
	d := discovered(t, a, cfg, "acme", []aws.Account{
		{ID: "1", Name: "acme-.", Roles: []string{"ReadOnly"}},
		{ID: "2", Name: "acme-_", Roles: []string{"ReadOnly"}},
	})
	pairs := a.pairs(d)
	create, _ := a.contextsFor(d, pairs, "", true)
	if len(create) != 2 || create[0].name == "" || create[1].name == "" || create[0].name == create[1].name || strings.HasPrefix(create[1].name, "-") {
		t.Fatalf("invalid context names: %+v", create)
	}
}

func TestDiscoverKeepsOfferingAccountsWhoseNamesClashWithOwnContexts(t *testing.T) {
	for _, tt := range []struct {
		name     string
		existing []string
		want     string
	}{
		{"short name", []string{"dev"}, "acme-dev"},
		{"full name", []string{"dev", "acme-dev"}, "acme-dev-111111111111"},
		{"account suffix", []string{"dev", "acme-dev", "acme-dev-111111111111"}, "acme-dev-111111111111-2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, cfg := awsConfig(t, twoSessions)
			a := emptyApp(t, &bytes.Buffer{}, home)
			for _, n := range tt.existing {
				addContext(a, n, config.Settings{"aws.profile": "personal"}, "")
			}
			d := discovered(t, a, cfg, "acme", []aws.Account{
				{ID: "111111111111", Name: "acme-dev", Roles: []string{"Admin"}},
				{ID: "222222222222", Name: "acme-staging", Roles: []string{"Admin"}},
			})
			pairs := a.pairs(d)
			create, _ := a.contextsFor(d, pairs, "", true)
			if len(create) != 2 || create[0].name != tt.want {
				t.Fatalf("created: %+v", create)
			}
			for _, n := range tt.existing {
				if a.cfg.Contexts[n].Settings["aws.profile"] != "personal" {
					t.Fatalf("changed own context %s", n)
				}
			}
		})
	}
}

// The naming rule in the plan says what happens beside a context the person has: it keeps its
// name, and the new one adds its role.
func TestDiscoverNamingRuleSaysContextsYouHaveKeepTheirNames(t *testing.T) {
	var out bytes.Buffer
	a := inheritingApp(t, &out)
	a.printNames([]proposal{{name: "payments-dev-readonly", extra: true}}, "", "")
	flat := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(flat, "Contexts you have keep their names.") || !strings.Contains(flat, "payments-dev-readonly") {
		t.Errorf("rule:\n%s", out.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("%d columns: %s", len([]rune(line)), line)
		}
	}
}

// A run that asks nobody keeps a context whose role is gone, and with it the profile it signs in
// with; the plan gives one thing to do about it.
func TestDiscoverKeepsTheProfileOfAContextItKeeps(t *testing.T) {
	home, cfg := awsConfig(t, northwind+`
# BEGIN coswitch
# Written by `+"`coswitch discover`"+`, which replaces this block each time it runs.

[profile ledger-staging/Operator]
sso_session = northwind
sso_account_id = 444444444444
sso_role_name = Operator
# END coswitch
`)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	a.cfg.Offered = map[string][]string{"444444444444": {"Engineer", "Operator", "ReadOnly"}}
	addContext(a, "ledger-ops", config.Settings{"aws.profile": "ledger-staging/Operator"}, "")
	d := discovered(t, a, cfg, "northwind", []aws.Account{{ID: "444444444444", Name: "ledger-staging", Roles: []string{"Engineer", "ReadOnly"}}})
	_, remove := a.contextsFor(d, a.pairs(d), "", false)
	p, err := a.planWrites(d, nil, remove)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names(p.block), " ") != "ledger-staging/Operator" || len(p.goneProfiles) != 0 || p.changesFiles() {
		t.Errorf("block %v, gone %v, writes %v", names(p.block), p.goneProfiles, p.changesFiles())
	}
	a.printPlan(d, p, false, "")
	a.warnGone(found{Gone: p.goneProfiles})
	if text := out.String(); strings.Contains(text, "coswitch edit") || strings.Count(text, "ledger-staging/Operator") != 0 ||
		!strings.Contains(text, "Run coswitch discover in a terminal to remove it.") {
		t.Errorf("plan:\n%s", text)
	}
}

// A second run with nothing to change still names every file in one 80-column line each.
func TestDiscoverUnchangedPlanFits80Columns(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	d := discovered(t, a, cfg, "acme", []aws.Account{{ID: "111111111111", Name: "acme-payments-dev", Roles: []string{"NonProdAdmin"}}})
	create, _ := a.contextsFor(d, a.pairs(d), "", true)
	addContext(a, "payments-dev", config.Settings{"aws.profile": create[0].profile, "kubernetes.context": "acme-payments-dev/api"}, "")
	d.clusters = []kube.Cluster{{Context: "acme-payments-dev/api", AccountID: "111111111111", Region: "eu-west-1", Name: "api", Profile: create[0].profile}}
	d.known = []aws.Cluster{{AccountID: "111111111111", Region: "eu-west-1", Name: "api"}}
	p, err := a.planWrites(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.printPlan(d, p, false, "")
	text := out.String()
	for _, line := range strings.Split(text, "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("%d columns: %s", n, line)
		}
	}
	if want := "~/.config/coswitch/eks.kubeconfig: unchanged, 1 cluster; ~/.kube/config untouched."; !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
		t.Errorf("no %q in:\n%s", want, text)
	}
}

// A config kept from an earlier build: coswitch's block has a profile for a role that a profile of
// the person's own now covers. Taking it out of the block is in the plan, not done silently.
func TestDiscoverListsTheBlockProfileYourOwnProfileReplaces(t *testing.T) {
	home, cfg := awsConfig(t, northwind+`
[profile ledger-ops]
sso_session = northwind
sso_account_id = 444444444444
sso_role_name = Operator

# BEGIN coswitch
# Written by `+"`coswitch discover`"+`, which replaces this block each time it runs.

[profile ledger-staging/Operator]
sso_session = northwind
sso_account_id = 444444444444
sso_role_name = Operator
# END coswitch
`)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	addContext(a, "ledger-staging", config.Settings{"aws.profile": "ledger-ops"}, "")
	d := discovered(t, a, cfg, "northwind", []aws.Account{{ID: "444444444444", Name: "ledger-staging", Roles: []string{"Operator"}}})
	create, remove := a.contextsFor(d, a.pairs(d), "", true)
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		t.Fatal(err)
	}
	a.printPlan(d, p, false, "")
	text := out.String()
	if !p.changesFiles() || !strings.Contains(text, "- ledger-staging/Operator  no context uses it") ||
		strings.Contains(text, "~/.aws/config: unchanged") {
		t.Fatalf("writes %v, plan:\n%s", p.changesFiles(), text)
	}
	if q := p.question(); !strings.Contains(q, "remove 1 profile") && !strings.Contains(q, "Remove 1 profile") {
		t.Errorf("question %q", q)
	}
}

// A run that asks nobody names the accounts and roles it records as shown, since the next run
// will not mark them new.
func TestDiscoverPlanNamesTheAccountsAndRolesItRecordsAsShown(t *testing.T) {
	home, cfg := awsConfig(t, northwind)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	a.cfg.Offered = map[string][]string{"111111111111": {"Engineer", "Operator"}}
	d := discovered(t, a, cfg, "northwind", []aws.Account{
		{ID: "888888888888", Name: "billing-dev", Roles: []string{"Engineer"}},
		{ID: "111111111111", Name: "payments-dev", Roles: []string{"Engineer", "Operator", "ReadOnly"}},
	})
	p, err := a.planWrites(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.printPlan(d, p, false, "")
	flat := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(flat, "+ discover.offered: new account billing-dev; new role ReadOnly on payments-dev") {
		t.Errorf("plan:\n%s", out.String())
	}
}

func TestDiscoverImportsEveryOfferedPair(t *testing.T) {
	home, cfg := awsConfig(t, northwind)
	a := emptyApp(t, &bytes.Buffer{}, home)
	d := discovered(t, a, cfg, "northwind", northwindAccounts)
	create, remove := a.contextsFor(d, a.pairs(d), "", false)
	if len(create) != 14 || len(remove) != 0 {
		t.Fatalf("created %d of 14 offered pairs, removed %v", len(create), remove)
	}
	for _, c := range create {
		if strings.HasPrefix(c.name, "payments-production") && c.role != "ReadOnly" && !c.guarded {
			t.Errorf("production role %s has no confirmation", c.role)
		}
	}
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.writePlan(p, d); err != nil {
		t.Fatal(err)
	}
	saved, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Order) != 14 {
		t.Fatalf("wrote %d contexts, want 14", len(saved.Order))
	}
	for _, c := range create {
		got := saved.Contexts[c.name]
		if got.Settings["aws.profile"] != c.profile || got.Confirm != c.guarded {
			t.Errorf("saved %s: profile %q confirm %v", c.name, got.Settings["aws.profile"], got.Confirm)
		}
	}
	if saved.Contexts["payments-production-oncall"].Settings["aws.profile"] != "pay-prod" {
		t.Fatal("production pair did not reuse the hand-made profile")
	}

}

func TestDiscoverPlanGroupsPairsByAccount(t *testing.T) {
	home, cfg := awsConfig(t, northwind)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	d := discovered(t, a, cfg, "northwind", northwindAccounts)
	create, remove := a.contextsFor(d, a.pairs(d), "", true)
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		t.Fatal(err)
	}
	a.printPlan(d, p, false, "")
	want := `  payments-dev:
    + payments-dev                  ReadOnly
    + payments-dev-engineer         Engineer via pay
    + payments-dev-operator         Operator
  ! payments-production:
    + payments-production           ! confirm · ReadOnly
    + payments-production-admin     ! confirm · Admin
    + payments-production-engineer  ! confirm · Engineer
    + payments-production-oncall    ! confirm · OnCall via pay-prod
  ledger-staging:
`
	if !strings.Contains(out.String(), want) {
		t.Fatalf("account pairs are not grouped correctly:\n%s", out.String())
	}
}

func TestDiscoverKeepsAGoneRoleContextThatAnotherContextExtends(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions+`
[profile acme-dev/Admin]
sso_session = acme
sso_account_id = 111111111111
sso_role_name = Admin
`)
	a := inheritingApp(t, &bytes.Buffer{})
	a.home, a.world = home, plugins.World{Home: home, ConfDir: filepath.Join(home, "conf"), StateDir: filepath.Join(home, "state")}
	addContext(a, "ci", config.Settings{"aws.profile": "local"}, "acme")
	d := discovered(t, a, cfg, "acme", []aws.Account{{ID: "111111111111", Name: "acme-dev", Roles: []string{"ReadOnly"}}})
	_, remove := a.contextsFor(d, a.pairs(d), "", true)
	if len(remove) != 1 || remove[0].name != "web" {
		t.Fatalf("removed %+v; acme must stay because ci extends it", remove)
	}
}

func TestDiscoverDoesNotRecreateADeletedOfferedPair(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := emptyApp(t, &bytes.Buffer{}, home)
	a.cfg.Offered = map[string][]string{"111111111111": {"Admin"}}
	d := discovered(t, a, cfg, "acme", []aws.Account{{ID: "111111111111", Name: "acme-dev", Roles: []string{"Admin", "ReadOnly"}}})
	for _, asked := range []bool{false, true} {
		create, _ := a.contextsFor(d, a.pairs(d), "", asked)
		if len(create) != 1 || create[0].role != "ReadOnly" {
			t.Fatalf("asked %v: created %+v; only the new role should be imported", asked, create)
		}
	}
}

func TestDiscoverDoesNotCreateContextsForUnreadRoles(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	a := emptyApp(t, &bytes.Buffer{}, home)
	d := discovered(t, a, cfg, "other", []aws.Account{{ID: "333333333333", Name: "audit", Unread: true}})
	create, _ := a.contextsFor(d, a.pairs(d), "", false)
	if len(create) != 0 {
		t.Fatalf("created from unread roles: %+v", create)
	}
}

func TestDiscoverImportsRolesFromLegacyAccountOnlyRecords(t *testing.T) {
	for _, record := range []string{`["111111111111"]`, `["111111111111/api"]`} {
		for _, asked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/asked=%v", record, asked), func(t *testing.T) {
				home, cfg := awsConfig(t, twoSessions)
				var out bytes.Buffer
				a := emptyApp(t, &out, home)
				var err error
				a.cfg, err = config.Parse(filepath.Join(home, "config.yaml"), []byte("discover:\n  offered: "+record+"\n"))
				if err != nil {
					t.Fatal(err)
				}
				d := discovered(t, a, cfg, "acme", []aws.Account{{ID: "111111111111", Name: "acme-dev", Roles: []string{"Admin", "ReadOnly"}}})
				create, remove := a.contextsFor(d, a.pairs(d), "", asked)
				if len(create) != 2 || create[0].role != "ReadOnly" || create[1].role != "Admin" || len(remove) != 0 {
					t.Fatalf("legacy record suppressed offered roles: created %+v, removed %+v", create, remove)
				}
				p, err := a.planWrites(d, create, remove)
				if err != nil {
					t.Fatal(err)
				}
				a.printPlan(d, p, false, "")
				if !strings.Contains(out.String(), "2 contexts to create") {
					t.Fatal(out.String())
				}
				if _, err := a.writePlan(p, d); err != nil {
					t.Fatal(err)
				}
				saved, err := config.Load(a.cfg.Path)
				if err != nil {
					t.Fatal(err)
				}
				if len(saved.Order) != 2 || strings.Join(saved.Offered["111111111111"], ",") != "Admin,ReadOnly" {
					t.Fatalf("saved legacy import: %+v", saved)
				}
			})
		}
	}
}

func TestDiscoverRemovalSucceedsWhenSecretStoreIsUnavailable(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Setenv("PATH", t.TempDir()) // secret-tool is unavailable
	}
	home, cfg := awsConfig(t, twoSessions)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	a.cfg.Set("retired", "secrets.TOKEN", "retired/TOKEN")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COSWITCH_KEYCHAIN", filepath.Join(home, "absent.keychain-db"))
	d := &discovery{aws: cfg}
	p := &discoverPlan{writesConfig: true, gone: []removal{{name: "retired"}}}
	if _, err := a.writePlan(p, d); err != nil {
		t.Fatal(err)
	}
	saved, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Contexts["retired"] != nil {
		t.Fatal("removed context remains on disk")
	}
	if strings.Contains(out.String(), "deleted secrets are not restored") {
		t.Fatalf("nothing was deleted: %s", &out)
	}
	if !strings.Contains(out.String(), "Could not clean secrets retired/TOKEN:") || !strings.Contains(out.String(), "; create a context, then run `coswitch secret prune`\n") {
		t.Fatalf("missing cleanup warning: %s", &out)
	}
}

func TestDiscoverDeletesOnlyExclusiveSecretsAfterWriting(t *testing.T) {
	home, cfg := awsConfig(t, twoSessions)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	a.cfg.Set("retired", "secrets.OWN", "retired/OWN")
	a.cfg.Set("retired", "secrets.SHARED", "retired/SHARED")
	a.cfg.Set("kept", "secrets.OTHER", "retired/SHARED")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	store := memorySecrets{"retired/OWN": "own", "retired/SHARED": "shared", "orphan": "unrelated"}
	a.openSecrets = func() (secret.Store, error) { return store, nil }
	d := &discovery{aws: cfg}
	p := &discoverPlan{writesConfig: true, gone: []removal{{name: "retired"}}}
	if _, err := a.writePlan(p, d); err != nil {
		t.Fatal(err)
	}
	saved, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Contexts["retired"] != nil || saved.Contexts["kept"].Settings["secrets.OTHER"] != "retired/SHARED" {
		t.Fatalf("saved contexts: %+v", saved.Contexts)
	}
	if _, ok := store["retired/OWN"]; ok {
		t.Fatal("exclusive secret remains")
	}
	if store["retired/SHARED"] != "shared" || store["orphan"] != "unrelated" {
		t.Fatalf("unrelated or shared secret lost: %v", store)
	}
	deletion := "Deleted retired/OWN from the test store.\n"
	warning := "Undo restores files only; deleted secrets are not restored.\n"
	if !strings.Contains(out.String(), deletion+warning) {
		t.Fatalf("missing deletion then undo caveat: %s", &out)
	}
	out.Reset()
	if _, err := a.writePlan(p, d); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Deleted") || strings.Contains(out.String(), warning) {
		t.Fatalf("second run: %s", &out)
	}
}
