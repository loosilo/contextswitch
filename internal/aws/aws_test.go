package aws

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mine = `[default]
region = eu-west-1

# my own profile, written by hand
[profile dev-admin]
sso_session = acme
sso_account_id = 111111111111
sso_role_name = AdministratorAccess

[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-1
`

func load(t *testing.T, text string) *Config {
	t.Helper()
	t.Setenv("AWS_CONFIG_FILE", "")
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".aws"), 0o700)
	os.WriteFile(filepath.Join(home, ".aws", "config"), []byte(text), 0o600)
	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPlanReusesProfilesAndKeepsNames(t *testing.T) {
	c := load(t, mine)
	s := c.Sessions["acme"]
	accounts := []Account{{ID: "111111111111", Name: "Acme Dev", Roles: []string{"AdministratorAccess", "ReadOnly"}}}
	plan := c.PlanProfiles(s, accounts, nil)
	block, all, added := plan.Managed, plan.All, plan.Added
	if len(all) != 2 || all[0].Name != "dev-admin" {
		t.Fatalf("the hand-written profile was not reused: %v", names(all))
	}
	if len(block) != 1 || block[0].Name != "acme-dev/ReadOnly" || strings.Join(added, ",") != "acme-dev/ReadOnly" {
		t.Fatalf("block = %v, added = %v", names(block), added)
	}

	// Written, read back, and the account renamed: the profile keeps its name.
	out, err := c.WithBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.Path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(c.Path)
	if !strings.HasPrefix(string(b), mine) {
		t.Fatalf("the text outside the block changed:\n%s", b)
	}
	c2, _ := Load(filepath.Dir(filepath.Dir(c.Path)))
	accounts[0].Name = "Acme Development"
	plan = c2.PlanProfiles(s, accounts, nil)
	all, added, gone := plan.All, plan.Added, plan.Gone
	if len(added) != 0 || len(gone) != 0 || all[1].Name != "acme-dev/ReadOnly" {
		t.Errorf("after a rename: all %v, added %v, gone %v", names(all), added, gone)
	}

	// An account whose roles cannot be read keeps its profiles.
	accounts[0].Unread, accounts[0].Roles = true, nil
	plan = c2.PlanProfiles(s, accounts, nil)
	block, gone = plan.Managed, plan.Gone
	if len(gone) != 0 || len(block) != 1 {
		t.Errorf("unread account: block %v, gone %v", names(block), gone)
	}
}

func TestMergeKeepsWhatWasNotRead(t *testing.T) {
	known := []Cluster{{Name: "api", Region: "eu-west-1", AccountID: "1"}, {Name: "old", Region: "eu-west-1", AccountID: "1"},
		{Name: "data", Region: "eu-west-1", AccountID: "2"}}
	scan := Scan{Clusters: []Cluster{{Name: "api", Region: "eu-west-1", AccountID: "1"}}, Read: map[string]bool{"1/eu-west-1": true, "2/eu-west-1": false}}
	all, kept, gone := scan.Merge(known)
	if len(all) != 2 || len(kept) != 1 || kept[0].Name != "data" || len(gone) != 1 || gone[0].Name != "old" {
		t.Errorf("all %v kept %v gone %v", all, kept, gone)
	}
}

// The sign-in of a production cluster must not change from run to run: a read-only role whose
// call failed (not one AWS denied) must not hand the cluster to the admin role.
func TestClustersSignInWithTheSameRoleEachRun(t *testing.T) {
	prod := []Account{{ID: "3", Name: "acme-prod"}}
	profiles := []*Profile{ // admin first, as a hand-written config may list them
		{Name: "acme-prod/AdministratorAccess", AccountID: "3", Role: "AdministratorAccess"},
		{Name: "acme-prod/ReadOnly", AccountID: "3", Role: "ReadOnly"},
	}
	readOnly := func(fail error) Run {
		return func(args ...string) ([]byte, error) {
			if args[1] == "list-clusters" && args[3] == "acme-prod/ReadOnly" && fail != nil {
				return nil, fail
			}
			if args[1] == "list-clusters" {
				return []byte(`{"clusters": ["api"]}`), nil
			}
			return []byte(`{"cluster": {"endpoint": "https://api"}}`), nil
		}
	}
	signsIn := func(s Scan) string {
		if len(s.Clusters) != 1 {
			return ""
		}
		return s.Clusters[0].Profile
	}

	if s := Clusters(readOnly(nil), prod, profiles, []string{"eu-west-1"}); signsIn(s) != "acme-prod/ReadOnly" {
		t.Errorf("signs in as %q, want acme-prod/ReadOnly", signsIn(s))
	}

	flaky := fmt.Errorf("aws eks list-clusters: Could not connect to the endpoint URL")
	s := Clusters(readOnly(flaky), prod, profiles, []string{"eu-west-1"})
	if len(s.Clusters) != 0 || len(s.Problems) != 1 || s.Read["3/eu-west-1"] {
		t.Errorf("a failed call: clusters %v, problems %v, read %v; want none, one problem, not read", s.Clusters, s.Problems, s.Read)
	}

	twoReadOnly := append([]*Profile{{Name: "acme-prod/ReadOnlyAccess", AccountID: "3", Role: "ReadOnlyAccess"}}, profiles...)
	if s := Clusters(readOnly(nil), prod, twoReadOnly, []string{"eu-west-1"}); signsIn(s) != "acme-prod/ReadOnly" {
		t.Errorf("two read-only roles: signs in as %q, want acme-prod/ReadOnly, the first by name", signsIn(s))
	}

	deny := fmt.Errorf("aws eks list-clusters: An error occurred (AccessDeniedException) when calling the ListClusters operation")
	if s := Clusters(readOnly(deny), prod, profiles, []string{"eu-west-1"}); signsIn(s) != "acme-prod/AdministratorAccess" || len(s.Problems) != 0 {
		t.Errorf("read-only denied: signs in as %q, problems %v; want acme-prod/AdministratorAccess, none", signsIn(s), s.Problems)
	}
}

func TestSlug(t *testing.T) {
	if got := Slug("Acme Prod (EU)"); got != "acme-prod-eu" {
		t.Errorf("Slug = %q", got)
	}
}

func names(ps []*Profile) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

func TestPlanProfilesAvoidsOccupiedFallbackNames(t *testing.T) {
	c := load(t, mine+`
[profile audit/ReadOnly]
region = eu-west-1
[profile audit-222222222222/ReadOnly]
region = eu-west-1
`)
	block := c.PlanProfiles(c.Sessions["acme"], []Account{{ID: "222222222222", Name: "Audit", Roles: []string{"ReadOnly"}}}, nil).Managed
	if len(block) != 1 {
		t.Fatalf("profiles = %v", names(block))
	}
	if _, exists := c.Profiles[block[0].Name]; exists {
		t.Fatalf("planned profile %q overwrites an existing profile", block[0].Name)
	}
}

func TestPlanProfilesReservesNamesFromEarlierSessions(t *testing.T) {
	c := load(t, mine)
	accounts := []Account{{ID: "222222222222", Name: "Audit", Roles: []string{"ReadOnly"}}}
	first := c.PlanProfiles(c.Sessions["acme"], accounts, nil).Managed
	other := &Session{Name: "other", StartURL: "https://other.awsapps.com/start", Region: "eu-west-1"}
	second := c.PlanProfiles(other, accounts, first).Managed
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("profiles: first %v, second %v", names(first), names(second))
	}
	if first[0].Name == second[0].Name {
		t.Errorf("both sessions planned profile %q", first[0].Name)
	}
	for i, p := range []*Profile{first[0], second[0]} {
		if p.Session != []string{"acme", "other"}[i] || p.AccountID != accounts[0].ID || p.Role != "ReadOnly" {
			t.Errorf("profile %d lost its session, account or role: %+v", i, p)
		}
	}
}

func TestHandWrittenProfileReuseRequiresAccountAndRoleAndKeepsAccountName(t *testing.T) {
	c := load(t, mine)
	accounts := []Account{
		{ID: "111111111111", Name: "acme-payments-dev", Roles: []string{"AdministratorAccess", "ReadOnly"}},
		{ID: "222222222222", Name: "acme-orders-staging", Roles: []string{"AdministratorAccess"}},
	}
	all := c.PlanProfiles(c.Sessions["acme"], accounts, nil).All
	if len(all) != 3 || all[0].Name != "dev-admin" || all[0].Account != "acme-payments-dev" || all[1].Name == "dev-admin" || all[2].Name == "dev-admin" {
		t.Fatalf("reused profiles: %+v", all)
	}
	if c.Profiles["dev-admin"].Account != "" {
		t.Fatal("discovery mutated the person's profile")
	}
}

func TestUnreadRolesKeepTheAccountNameOnRetainedProfiles(t *testing.T) {
	c := load(t, mine)
	all := c.PlanProfiles(c.Sessions["acme"], []Account{{ID: "111111111111", Name: "acme-payments-production", Unread: true}}, nil).All
	if len(all) != 1 || all[0].Account != "acme-payments-production" {
		t.Fatalf("retained profile lost its account name: %+v", all)
	}
	if c.Profiles["dev-admin"].Account != "" {
		t.Fatal("mutated saved profile")
	}
}

// With no profile to keep and no block yet, the file stays byte for byte as it was.
func TestWithBlockAddsNoEmptyBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	raw := "[default]\nregion = eu-west-1\n"
	os.WriteFile(path, []byte(raw), 0o600)
	t.Setenv("AWS_CONFIG_FILE", path)
	c, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.WithBlock(nil); err != nil || string(out) != raw {
		t.Errorf("%q, %v", out, err)
	}
}
