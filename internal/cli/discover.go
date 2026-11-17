package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func (a *app) discoverCmd() *cobra.Command {
	var regions []string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Find your AWS SSO accounts, roles and EKS clusters, and offer contexts for them",
		Long: `Find the accounts and roles of each [sso-session] in ~/.aws/config, signing in only when the
token has expired, and the EKS clusters of each account. It writes:

  ~/.aws/config                       one profile per account and role, in a block marked as
                                      coswitch's; profiles outside it are reused, never copied
  ~/.config/coswitch/eks.kubeconfig   the clusters; ~/.kube/config is not touched

and prints what appeared and what is gone. Each cluster signs in with the first of its
account's roles that may list clusters: read-only ones (named like ReadOnly) first, then the
rest, in name order. A role is passed over only when AWS denies it. Something it cannot read
(a network error, a failed sign-in) is kept as it was, and the exit status is 1. In a
terminal, it then offers contexts for what it found.`,
		Example: "  coswitch discover\n  coswitch discover --region eu-west-1 --region us-east-1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			if len(regions) == 0 {
				regions = a.cfg.Regions
			}
			return a.discover(regions, asJSON)
		},
	}
	cmd.Flags().StringSliceVar(&regions, "region", nil, "where to look for EKS clusters (default: discover.regions in the config, or each session's region)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print what was found as JSON on stdout")
	return cmd
}

type found struct {
	Profiles []string       `json:"profiles"`
	Added    []string       `json:"profiles_added"`
	Gone     []string       `json:"profiles_gone"`
	Clusters []kube.Cluster `json:"clusters"`
	Problems []string       `json:"problems"`
}

func (a *app) discover(regions []string, asJSON bool) error {
	if _, err := exec.LookPath("aws"); err != nil {
		return fmt.Errorf("discover needs the AWS CLI v2: https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html")
	}
	cfg, err := aws.Load(a.home)
	if err != nil {
		return err
	}
	if len(cfg.Sessions) == 0 {
		return fmt.Errorf("%s has no [sso-session]. Add one with `aws configure sso-session`, then run discover again", a.short(cfg.Path))
	}
	var res found
	var block, all []*aws.Profile
	var accounts []aws.Account
	sessionRegions := map[string]bool{}
	for _, name := range sortedKeys(cfg.Sessions) {
		s := cfg.Sessions[name]
		sessionRegions[s.Region] = true
		token := aws.ReadToken(a.home, s.Name)
		if !token.Valid() {
			fmt.Fprintf(a.stderr, "Signing in to AWS SSO %s (%s):\n", s.Name, s.StartURL)
			login := exec.Command("aws", "sso", "login", "--sso-session", s.Name)
			login.Stdin, login.Stdout, login.Stderr = os.Stdin, os.Stderr, os.Stderr
			if err := login.Run(); err != nil {
				res.Problems = append(res.Problems, fmt.Sprintf("sign-in to %s failed: %v", s.Name, err))
				block = append(block, kept(cfg, s.Name)...)
				continue
			}
			token = aws.ReadToken(a.home, s.Name)
		}
		accs, problems, err := aws.Accounts(aws.CLI, s, token.AccessToken)
		res.Problems = append(res.Problems, problems...)
		if err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("accounts of %s: %v", s.Name, err))
			block = append(block, kept(cfg, s.Name)...)
			continue
		}
		b, al, added, gone := cfg.PlanProfiles(s, accs)
		block, all, accounts = append(block, b...), append(all, al...), append(accounts, accs...)
		res.Added, res.Gone = append(res.Added, added...), append(res.Gone, gone...)
	}
	for _, p := range all {
		res.Profiles = append(res.Profiles, p.Name)
	}
	backup := filepath.Join(a.world.StateDir, "backups", "aws-config-"+time.Now().Format("20060102-150405"))
	if err := cfg.WriteBlock(block, backup); err != nil {
		return fmt.Errorf("could not write %s: %v", a.short(cfg.Path), err)
	}

	if len(regions) == 0 {
		regions = sortedKeys(sessionRegions)
	}
	// aws processes started together race to create their credential cache, and the loser fails
	// with "File exists"
	_ = os.MkdirAll(filepath.Join(a.home, ".aws", "cli", "cache"), 0o700)
	scan := aws.Clusters(aws.CLI, accounts, all, regions)
	res.Problems = append(res.Problems, scan.Problems...)
	eksPath := filepath.Join(a.world.ConfDir, "eks.kubeconfig")
	var known []aws.Cluster
	for _, c := range kube.ReadEKS(eksPath) {
		known = append(known, aws.Cluster{Name: c.Name, Region: c.Region, AccountID: c.AccountID, Account: accountOf(c.Context), Profile: c.Profile, Endpoint: c.Endpoint, CA: c.CA})
	}
	merged, keptClusters, goneClusters := scan.Merge(known)
	for _, c := range merged {
		res.Clusters = append(res.Clusters, kube.Cluster{Context: aws.Slug(c.Account) + "/" + c.Name, AccountID: c.AccountID,
			Region: c.Region, Name: c.Name, Endpoint: c.Endpoint, CA: c.CA, Profile: c.Profile})
	}
	if err := safefile.Write(eksPath, kube.EKS(res.Clusters), 0o600); err != nil {
		return fmt.Errorf("could not write %s: %v", a.short(eksPath), err)
	}

	if asJSON {
		if err := a.json(res); err != nil {
			return err
		}
	} else {
		a.printFound(cfg.Path, eksPath, res, known, keptClusters, goneClusters, regions)
		if isTerminal() {
			if err := a.offerContexts(all, res.Clusters); err != nil {
				return err
			}
		}
	}
	if len(res.Problems) > 0 {
		return exitError(1)
	}
	return nil
}

// kept is a session's profiles as they were, when the session could not be read.
func kept(cfg *aws.Config, session string) []*aws.Profile {
	var out []*aws.Profile
	for _, name := range cfg.Order {
		if p := cfg.Profiles[name]; p.Managed && p.Session == session {
			out = append(out, p)
		}
	}
	return out
}

func accountOf(context string) string {
	account, _, _ := strings.Cut(context, "/")
	return account
}

func (a *app) printFound(awsPath, eksPath string, res found, known, keptClusters, goneClusters []aws.Cluster, regions []string) {
	fmt.Fprintf(a.stderr, "%d AWS profiles in %s", len(res.Profiles), a.short(awsPath))
	if len(res.Added)+len(res.Gone) == 0 {
		fmt.Fprintln(a.stderr, ", none new.")
	} else {
		fmt.Fprintln(a.stderr, ":")
	}
	for _, p := range res.Added {
		fmt.Fprintln(a.stderr, "  + "+p)
	}
	for _, p := range res.Gone {
		fmt.Fprintln(a.stderr, "  - "+p+"  (no longer offered by AWS SSO)")
	}
	before := map[string]bool{}
	for _, c := range known {
		before[c.AccountID+"/"+c.Region+"/"+c.Name] = true
	}
	fmt.Fprintf(a.stderr, "%d EKS clusters in %s (%s):\n", len(res.Clusters), a.short(eksPath), strings.Join(regions, ", "))
	for _, c := range res.Clusters {
		mark := " "
		if !before[c.AccountID+"/"+c.Region+"/"+c.Name] {
			mark = "+"
		}
		fmt.Fprintf(a.stderr, "  %s %-28s signs in as %s\n", mark, c.Context, c.Profile)
	}
	for _, c := range goneClusters {
		fmt.Fprintf(a.stderr, "  - %s/%s  (gone)\n", aws.Slug(c.Account), c.Name)
	}
	for _, c := range keptClusters {
		fmt.Fprintf(a.stderr, "  ? %s/%s  kept as it was: could not be read this time\n", aws.Slug(c.Account), c.Name)
	}
	for _, p := range res.Problems {
		fmt.Fprintln(a.stderr, "✗ "+p)
	}
	a.warnGone(res)
}

// warnGone names the contexts that use a profile or cluster that is gone.
func (a *app) warnGone(res found) {
	gone := map[string]bool{}
	for _, p := range res.Gone {
		gone[p] = true
	}
	for _, name := range a.cfg.Order {
		if p := a.settingsOf(name)["aws.profile"]; gone[p] {
			fmt.Fprintf(a.stderr, "Context %s uses aws.profile %s, which is gone. `coswitch edit %s` to change it.\n", name, p, terminal.Quote(name))
		}
	}
}

// settingsOf is a context's settings as `use` applies them: with what it extends, and ${...}
// filled in.
func (a *app) settingsOf(name string) config.Settings {
	s := a.savedSettings(name)
	if e, err := config.Expand(s, name, a.reg.Resolve, a.state.BaseLookup(a.lookup)); err == nil {
		return e
	}
	return s
}

type proposal struct {
	name, profile, kube string
	guarded             bool
}

// proposals is a context for each cluster, and for each account without one, leaving out names
// already taken and what an existing context already switches to.
func (a *app) proposals(profiles []*aws.Profile, clusters []kube.Cluster) []proposal {
	used := map[string]bool{}
	for _, n := range a.cfg.Order {
		s := a.settingsOf(n)
		used[s["aws.profile"]+"|"+s["kubernetes.context"]] = true
	}
	byAccount := map[string][]*aws.Profile{}
	var order []string
	for _, p := range profiles {
		if len(byAccount[p.AccountID]) == 0 {
			order = append(order, p.AccountID)
		}
		byAccount[p.AccountID] = append(byAccount[p.AccountID], p)
	}
	var props []proposal
	for _, id := range order {
		ps := byAccount[id]
		account := ps[0].Account
		if account == "" {
			account = accountOf(ps[0].Name)
		}
		prod := strings.Contains(strings.ToLower(account), "prod")
		prof := pickRole(ps, prod)
		var mine []kube.Cluster
		for _, c := range clusters {
			if c.AccountID == id {
				mine = append(mine, c)
			}
		}
		if len(mine) == 0 {
			props = append(props, proposal{aws.Slug(account), prof, "", prod})
		}
		for _, c := range mine {
			name := aws.Slug(account)
			if len(mine) > 1 {
				name += "-" + aws.Slug(c.Name)
			}
			props = append(props, proposal{name, prof, c.Context, prod})
		}
	}
	var out []proposal
	for _, p := range props {
		if a.cfg.Contexts[p.name] == nil && !used[p.profile+"|"+p.kube] {
			out = append(out, p)
		}
	}
	return out
}

// offerContexts asks which of the proposals to create.
func (a *app) offerContexts(profiles []*aws.Profile, clusters []kube.Cluster) error {
	var items []ui.Item
	var ticked []bool
	shown := a.proposals(profiles, clusters)
	for _, p := range shown {
		note := "aws.profile " + p.profile
		if p.kube != "" {
			note += " · kubernetes.context " + p.kube
		}
		if p.guarded {
			note += " · confirm: true"
		}
		items = append(items, ui.Item{Value: p.name, Note: note})
		ticked = append(ticked, !p.guarded)
	}
	if len(items) == 0 {
		return nil
	}
	fmt.Fprintln(a.stderr)
	picked, err := ui.PickMany("Create contexts for what was found? Production-like ones ask why before switching.", items, ticked)
	if err != nil || len(picked) == 0 {
		return err
	}
	for _, i := range picked {
		p := shown[i]
		a.cfg.Set(p.name, "aws.profile", p.profile)
		if p.kube != "" {
			a.cfg.Set(p.name, "kubernetes.context", p.kube)
		}
		if p.guarded {
			a.cfg.SetContextKey(p.name, "confirm", "true")
		}
	}
	if err := a.cfg.Save(); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "Created %d contexts in %s:\n", len(picked), a.short(a.cfg.Path))
	for _, i := range picked {
		fmt.Fprintf(a.stderr, "  + %-24s %s\n", shown[i].name, items[i].Note)
	}
	fmt.Fprintf(a.stderr, "Switch to one with `coswitch use %s`.\n", terminal.Quote(shown[picked[0]].name))
	return nil
}

// pickRole prefers a read-only role for production-like accounts, and an admin one elsewhere.
func pickRole(ps []*aws.Profile, prod bool) string {
	best := ps[0].Name
	for _, p := range ps {
		if prod && p.ReadOnly() {
			return p.Name
		}
		if !prod && strings.Contains(strings.ToLower(p.Role), "admin") {
			best = p.Name
		}
	}
	return best
}
