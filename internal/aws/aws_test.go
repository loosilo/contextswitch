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
	block, all, added, _ := c.PlanProfiles(s, accounts)
	if len(all) != 2 || all[0].Name != "dev-admin" {
		t.Fatalf("the hand-written profile was not reused: %v", names(all))
	}
	if len(block) != 1 || block[0].Name != "acme-dev/ReadOnly" || strings.Join(added, ",") != "acme-dev/ReadOnly" {
		t.Fatalf("block = %v, added = %v", names(block), added)
	}

	// Written, read back, and the account renamed: the profile keeps its name.
	if err := c.WriteBlock(block, filepath.Join(t.TempDir(), "backup")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(c.Path)
	if !strings.HasPrefix(string(b), mine) {
		t.Fatalf("the text outside the block changed:\n%s", b)
	}
	c2, _ := Load(filepath.Dir(filepath.Dir(c.Path)))
	accounts[0].Name = "Acme Development"
	_, all, added, gone := c2.PlanProfiles(s, accounts)
	if len(added) != 0 || len(gone) != 0 || all[1].Name != "acme-dev/ReadOnly" {
		t.Errorf("after a rename: all %v, added %v, gone %v", names(all), added, gone)
	}

	// An account whose roles cannot be read keeps its profiles.
	accounts[0].Unread, accounts[0].Roles = true, nil
	block, _, _, gone = c2.PlanProfiles(s, accounts)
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
