package aws

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Run calls the aws CLI and returns its JSON output.
type Run func(args ...string) ([]byte, error)

// CLI runs the real aws command.
func CLI(args ...string) ([]byte, error) { return cli(nil, args) }

// CLIWith runs the real aws command with configFile in place of ~/.aws/config.
func CLIWith(configFile string) Run {
	return func(args ...string) ([]byte, error) {
		return cli([]string{"AWS_CONFIG_FILE=" + configFile}, args)
	}
}

func cli(env, args []string) ([]byte, error) {
	cmd := exec.Command("aws", append(args, "--output", "json")...)
	// --output does not cover errors: a cli_error_format of json or table would replace the text read below.
	cmd.Env = append(append(os.Environ(), env...), "AWS_CLI_ERROR_FORMAT=enhanced")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("aws %s %s: %s", args[0], args[1], errorLine(msg))
	}
	return out, nil
}

// errorLine picks the line of the CLI's error output that names the cause. AWS's own answer can be
// followed by "Additional error details"; anything else ends with its cause.
func errorLine(msg string) string {
	lines := strings.Split(msg, "\n")
	line := lines[len(lines)-1]
	for _, l := range lines {
		if strings.Contains(l, "An error occurred (") {
			line = l
			break
		}
	}
	return strings.TrimPrefix(strings.TrimSpace(line), "aws: [ERROR]: ")
}

type Account struct {
	ID, Name string
	Session  string // the SSO session that lists it
	Roles    []string
	Unread   bool // its roles could not be listed this time
}

// Accounts lists the accounts and roles a sign-in can reach. An account whose roles cannot be read
// is returned with Unread set, and the reason is in problems.
func Accounts(run Run, s *Session, token string) (accounts []Account, problems []string, err error) {
	out, err := run("sso", "list-accounts", "--access-token", token, "--region", s.Region)
	if err != nil {
		return nil, nil, err
	}
	var list struct {
		AccountList []struct{ AccountID, AccountName string } `json:"accountList"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, nil, fmt.Errorf("aws sso list-accounts: %v", err)
	}
	accounts = make([]Account, len(list.AccountList))
	var mu sync.Mutex
	parallel(len(accounts), func(i int) {
		a := list.AccountList[i]
		accounts[i] = Account{ID: a.AccountID, Name: a.AccountName, Session: s.Name}
		out, err := run("sso", "list-account-roles", "--access-token", token, "--region", s.Region, "--account-id", a.AccountID)
		var roles struct {
			RoleList []struct{ RoleName string } `json:"roleList"`
		}
		if err == nil {
			err = json.Unmarshal(out, &roles)
		}
		if err != nil {
			accounts[i].Unread = true
			mu.Lock()
			problems = append(problems, fmt.Sprintf("roles of %s: %v", a.AccountName, err))
			mu.Unlock()
			return
		}
		for _, r := range roles.RoleList {
			accounts[i].Roles = append(accounts[i].Roles, r.RoleName)
		}
		sort.Strings(accounts[i].Roles)
	})
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Name < accounts[j].Name })
	return accounts, problems, nil
}

// ProfilePlan describes a session's profiles and which managed names changed.
type ProfilePlan struct {
	Managed []*Profile // profiles that belong in coswitch's block for the session
	All     []*Profile // every profile of the session, including unmanaged profiles
	Added   []string
	Gone    []string
}

// PlanProfiles names one profile per account and role of a session. A role that already has a profile
// keeps it, so names stay stable when an account is renamed and profiles written by hand are not
// duplicated. Names in planned are reserved by earlier sessions in this discovery.
func (c *Config) PlanProfiles(s *Session, accounts []Account, planned []*Profile) ProfilePlan {
	var result ProfilePlan
	byRole := map[string]*Profile{}
	for _, name := range c.Order {
		p := c.Profiles[name]
		if p.AccountID == "" || p.Role == "" || (p.Session != s.Name && p.StartURL != s.StartURL) {
			continue
		}
		key := p.AccountID + "/" + p.Role
		if old, ok := byRole[key]; !ok || (old.Managed && !p.Managed) {
			byRole[key] = p
		}
	}
	used := map[string]bool{}
	for n := range c.Profiles {
		used[n] = true
	}
	for _, p := range planned {
		used[p.Name] = true
	}
	seen := map[string]bool{}
	for _, a := range accounts {
		if a.Unread { // keep what this account had: nothing of it is known to be gone
			for _, name := range c.Order {
				if p := c.Profiles[name]; p.AccountID == a.ID && p.Session == s.Name {
					seen[p.AccountID+"/"+p.Role] = true
					if p.Managed {
						result.Managed = append(result.Managed, p)
					}
					profile := *p
					profile.Account = a.Name
					result.All = append(result.All, &profile)
				}
			}
			continue
		}
		for _, role := range a.Roles {
			key := a.ID + "/" + role
			seen[key] = true
			if p, ok := byRole[key]; ok {
				if p.Managed {
					saved := *p
					saved.Session, saved.Region, saved.Account = s.Name, or(p.Region, s.Region), a.Name
					p = &saved
					result.Managed = append(result.Managed, p)
				}
				// Discovery metadata comes from the account, never the saved profile name.
				profile := *p
				profile.Account = a.Name
				result.All = append(result.All, &profile)
				continue
			}
			name := Slug(a.Name) + "/" + role
			if used[name] {
				name = Slug(a.Name) + "-" + a.ID + "/" + role
			}
			for i := 2; used[name]; i++ {
				name = fmt.Sprintf("%s-%s-%d/%s", Slug(a.Name), a.ID, i, role)
			}
			used[name] = true
			p := &Profile{Name: name, Session: s.Name, AccountID: a.ID, Role: role, Region: s.Region, Account: a.Name, Managed: true}
			result.Managed = append(result.Managed, p)
			result.All = append(result.All, p)
			result.Added = append(result.Added, name)
		}
	}
	for _, name := range c.Order {
		if p := c.Profiles[name]; p.Managed && p.Session == s.Name && !seen[p.AccountID+"/"+p.Role] {
			result.Gone = append(result.Gone, name)
		}
	}
	return result
}

// Cluster is an EKS cluster and the profile that found it.
type Cluster struct {
	Name, Region, AccountID, Account, Profile, Endpoint, CA string
}

// Scan is what one look for EKS clusters found, and what it could not read.
type Scan struct {
	Clusters []Cluster
	Read     map[string]bool // "<account id>/<region>" listed
	Problems []string
}

// Clusters lists each account's EKS clusters in the regions, and names the profile each one signs
// in with. That is the account's first profile that may list clusters: read-only roles first, then
// the others, each in name order. It moves to the next profile only when AWS denies one; any other
// failure (the network, the sign-in) is a problem, and what that account had stays as it was, so
// the sign-in never depends on which call happened to fail.
func Clusters(run Run, accounts []Account, profiles []*Profile, regions []string) Scan {
	type job struct {
		a        Account
		profiles []string
		region   string
	}
	var jobs []job
	for _, a := range accounts {
		var ro, rest []string
		for _, p := range profiles {
			if p.AccountID != a.ID {
				continue
			}
			if p.ReadOnly() {
				ro = append(ro, p.Name)
			} else {
				rest = append(rest, p.Name)
			}
		}
		sort.Strings(ro)
		sort.Strings(rest)
		for _, r := range regions {
			if len(ro)+len(rest) > 0 {
				jobs = append(jobs, job{a, append(ro, rest...), r})
			}
		}
	}
	scan := Scan{Read: map[string]bool{}}
	var mu sync.Mutex
	parallel(len(jobs), func(i int) {
		j := jobs[i]
		var names []string
		var profile string
		var lastErr error
		for _, prof := range j.profiles {
			out, err := run("eks", "list-clusters", "--profile", prof, "--region", j.region)
			var list struct{ Clusters []string }
			if err == nil {
				err = json.Unmarshal(out, &list)
			}
			if err == nil {
				names, profile, lastErr = list.Clusters, prof, nil
				break
			}
			lastErr = err
			if !denied(err) {
				break
			}
		}
		if lastErr != nil {
			mu.Lock()
			scan.Problems = append(scan.Problems, fmt.Sprintf("clusters of %s in %s: %v", j.a.Name, j.region, lastErr))
			mu.Unlock()
			return
		}
		var found []Cluster
		read := true
		for _, name := range names {
			out, err := run("eks", "describe-cluster", "--name", name, "--profile", profile, "--region", j.region)
			var d struct {
				Cluster struct {
					Endpoint             string
					CertificateAuthority struct{ Data string }
				}
			}
			if err == nil {
				err = json.Unmarshal(out, &d)
			}
			if err != nil {
				read = false
				mu.Lock()
				scan.Problems = append(scan.Problems, fmt.Sprintf("cluster %s of %s: %v", name, j.a.Name, err))
				mu.Unlock()
				continue
			}
			found = append(found, Cluster{name, j.region, j.a.ID, j.a.Name, profile, d.Cluster.Endpoint, d.Cluster.CertificateAuthority.Data})
		}
		mu.Lock()
		scan.Clusters = append(scan.Clusters, found...)
		scan.Read[j.a.ID+"/"+j.region] = read
		mu.Unlock()
	})
	sortClusters(scan.Clusters)
	sort.Strings(scan.Problems)
	return scan
}

// Merge puts a scan over the clusters known before. A cluster is dropped only when its account
// and region were read in full; otherwise it is kept as it was.
func (s Scan) Merge(known []Cluster) (all, kept, gone []Cluster) {
	have := map[string]bool{}
	for _, c := range s.Clusters {
		have[c.AccountID+"/"+c.Region+"/"+c.Name] = true
	}
	all = append(all, s.Clusters...)
	for _, c := range known {
		switch {
		case have[c.AccountID+"/"+c.Region+"/"+c.Name]:
		case !s.Read[c.AccountID+"/"+c.Region]:
			all, kept = append(all, c), append(kept, c)
		default:
			gone = append(gone, c)
		}
	}
	sortClusters(all)
	return all, kept, gone
}

func sortClusters(cs []Cluster) {
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].Account != cs[j].Account {
			return cs[i].Account < cs[j].Account
		}
		return cs[i].Name < cs[j].Name
	})
}

// denied is AWS refusing a role, as opposed to a call that failed.
func denied(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "AccessDenied") || strings.Contains(msg, "ForbiddenException")
}

func parallel(n int, f func(int)) {
	sem := make(chan struct{}, 6) // the SSO API throttles large organizations
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer func() { <-sem; wg.Done() }()
			f(i)
		}(i)
	}
	wg.Wait()
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns a name into lower-case words joined by dashes.
func Slug(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
