package cli

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

type discoverOpts struct {
	regions, sessions         []string
	name                      string
	dryRun, yes, undo, asJSON bool
}

func (a *app) discoverCmd() *cobra.Command {
	var o discoverOpts
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "AWS: make a context for every SSO role, with its EKS clusters",
		Long: `Find the accounts and roles of your AWS SSO sessions and the EKS clusters of
each account, and make a context for every role in every account. Nothing is
written before you have seen the plan.

With more than one [sso-session] in ~/.aws/config, discover asks which to read
and keeps the answer as discover.sessions in the config; --session reads others
for one run. It signs in only to those, and only when the token has expired.

Every role the chosen sessions offer on an account becomes a context. The plan
groups them by account and marks production (an account with "prod" or
"production" as a part of its name, between - _ . or spaces: payments-prod is,
payments-nonprod is not). A role your own profile already signs in to reuses it
("via pay"). Production contexts get confirm: true, so switching asks why.

On later runs new roles are added and existing context names stay. A role
recorded in discover.offered whose context you deleted stays absent; remove its
record to import it again. A context whose role AWS no longer offers is removed
only after you accept the reason in the plan, never moved to another role. A
context that another context extends is kept. discover.offered records the roles
each account offered and the plan names newly recorded accounts and roles.

--yes, --dry-run, --json and runs without a terminal do not ask. They import the
same roles, but keep contexts whose roles are gone, with their profiles (marked
! in the plan).

Context names are account names without the prefix all accounts share; --name
'{{account}}' keeps full names. Contexts you have keep their names. A new one
takes its account's name when the account has no context yet and it is the first
role (read-only roles first, then by name); each other adds its role:
ledger-staging-engineer. A name already taken gets the full account name, then
the account ID. An account with several clusters gets a context for each, named
with the cluster.

Then it prints the plan and asks once before writing:

  ~/.config/coswitch/config.yaml     the contexts you keep, add or remove
  ~/.aws/config                      a profile for each role those contexts and
                                     their clusters use, in a block marked as
                                     coswitch's; profiles outside it are reused,
                                     never changed
  ~/.config/coswitch/eks.kubeconfig  the clusters those contexts use;
                                     ~/.kube/config is not touched

In the sessions it reads, profiles and clusters an earlier discover wrote that
no context uses any more are removed, and the plan lists them; those of other
sessions stay as they are. Each file is copied to
~/.local/state/coswitch/backups first. --undo puts back the copies of the last
discover if the files still match and the profiles it removes are unused.

When a session's accounts cannot be listed, discover stops before the plan:
nothing is written. Failed sign-in or refused listing exits 4; a successful
empty listing exits 1.

Each cluster signs in with the first of its account's roles that may list
clusters: read-only ones (named like ReadOnly) first, then the rest, in name
order. A role is passed over only when AWS denies it. An account's roles or
clusters it cannot read (a network error) are kept as they were, and the exit
status is 1. Answering no to the plan writes nothing and exits 0. Choosing no
SSO session, or Ctrl-C while clusters are read, exits 2.`,
		Example: "  coswitch discover --dry-run    # print the plan and write nothing",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			if o.undo {
				return a.undoDiscover()
			}
			if len(o.regions) == 0 {
				o.regions = a.cfg.Regions
			}
			return a.discover(o)
		},
	}
	cmd.Flags().StringVar(&o.name, "name", "", "name pattern; {{account}} keeps full names")
	cmd.Flags().StringSliceVar(&o.regions, "region", nil, "where to look for EKS clusters (default:\ndiscover.regions, or each session's own)")
	cmd.Flags().StringSliceVar(&o.sessions, "session", nil, "the [sso-session] to read, for this run\n(default: discover.sessions, or ask)")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "print the plan and write nothing")
	cmd.Flags().BoolVar(&o.yes, "yes", false, "import every role offered without asking;\nkeep contexts whose roles are gone")
	cmd.Flags().BoolVar(&o.undo, "undo", false, "put back the files from before the last\ndiscover that wrote any")
	cmd.Flags().BoolVar(&o.asJSON, "json", false, "print what was found as JSON, and ask nothing")
	cmd.MarkFlagsMutuallyExclusive("undo", "dry-run")
	return cmd
}

type found struct {
	Sessions         []string       `json:"sessions"`
	Contexts         []string       `json:"contexts_added"`
	ContextsRemoved  []string       `json:"contexts_removed"`
	ContextsRoleGone []string       `json:"contexts_role_gone"` // kept: nobody was asked
	Profiles         []string       `json:"profiles"`
	Added            []string       `json:"profiles_added"`
	Gone             []string       `json:"profiles_gone"`
	Removed          []string       `json:"profiles_removed"`
	Clusters         []kube.Cluster `json:"clusters"`
	Problems         []string       `json:"problems"`
	Written          bool           `json:"written"`
	Backup           string         `json:"backup,omitempty"`
}

// discovery is what one run found, and what it would write.
type discovery struct {
	aws          *aws.Config
	eksPath      string
	sessions     []string // read this time
	asked        bool     // the person chose the sessions just now, so they are remembered
	accounts     []aws.Account
	all          []*aws.Profile          // a profile for every role found, written or not
	profiles     map[string]*aws.Profile // all, by "<session>/<account id>/<role>"
	planned      []*aws.Profile          // coswitch's block if it held every role
	added        map[string]bool
	unread       map[string]bool // profiles of what was not read this time, kept as they were
	gone         []string
	clusters     []kube.Cluster // what eks.kubeconfig would hold if every cluster were kept
	known        []aws.Cluster  // what it holds now
	keptClusters []aws.Cluster  // could not be read, so kept as they were
	goneClusters []aws.Cluster
	regions      []string
	problems     []string
}

func (a *app) discover(o discoverOpts) error {
	if o.name != "" && (!strings.Contains(o.name, "{{account}}") || strings.ContainsAny(strings.ReplaceAll(o.name, "{{account}}", ""), "{}")) {
		return fmt.Errorf("name pattern must contain {{account}} and no other placeholders")
	}
	if _, err := exec.LookPath("aws"); err != nil {
		return fmt.Errorf("discover needs the AWS CLI v2; `coswitch doctor` prints the command that installs it")
	}
	cfg, err := aws.Load(a.home)
	if err != nil {
		return err
	}
	if len(cfg.Sessions) == 0 {
		return fmt.Errorf("%s has no [sso-session]; add one with `aws configure sso-session`, then run `coswitch discover`", a.short(cfg.Path))
	}
	interactive := isTerminal() && !o.asJSON
	d := &discovery{aws: cfg, eksPath: filepath.Join(a.world.ConfDir, "eks.kubeconfig"), added: map[string]bool{}, unread: map[string]bool{}, profiles: map[string]*aws.Profile{}}
	if d.sessions, d.asked, err = a.sessionsToRead(cfg, o.sessions, interactive); err != nil {
		return err
	}
	if err := a.readSessions(d); err != nil {
		return err
	}
	d.regions = o.regions
	if err := a.readClusters(d); err != nil {
		return err
	}

	configs, err := a.discoverConfigs()
	if err != nil {
		return err
	}
	if err := a.restoreProfiles(d, configs); err != nil {
		return err
	}
	pairs := a.pairs(d)
	asked := interactive && !o.yes && !o.dryRun && len(pairs) > 0
	create, remove := a.contextsFor(d, pairs, o.name, asked)
	p, err := a.planWrites(d, create, remove)
	if err != nil {
		return err
	}
	res := found{Sessions: d.sessions, Problems: d.problems, Gone: p.goneProfiles, Clusters: p.clusters}
	for _, c := range create {
		res.Contexts = append(res.Contexts, c.name)
	}
	for _, r := range p.gone {
		res.ContextsRemoved = append(res.ContextsRemoved, r.name)
	}
	for _, r := range p.stale {
		res.ContextsRoleGone = append(res.ContextsRoleGone, r.name)
	}
	for _, pr := range p.block {
		res.Profiles = append(res.Profiles, pr.Name)
	}
	res.Added, res.Removed = p.added, p.removed
	if !o.asJSON {
		a.printPlan(d, p, o.dryRun, o.name)
		for _, pr := range d.problems { // before the question: what could not be read is kept as it was
			fmt.Fprintln(a.stderr, "✗ "+pr)
		}
	}

	switch {
	case !p.changesFiles():
		if !o.asJSON {
			fmt.Fprintln(a.stderr, "Nothing to write: each file already holds what discover found.")
		}
	case o.dryRun:
		if !o.asJSON {
			fmt.Fprintln(a.stderr, "Nothing was written (--dry-run).")
		}
	case interactive && !o.yes && !ask(p.question(), true):
		// "no" is an answer, not a failure: scripts that check $? see the run succeed
		fmt.Fprintln(a.stderr, "Nothing was written.")
		return nil
	default:
		if res.Backup, err = a.writePlan(p, d); err != nil {
			return err
		}
		res.Written = true
	}
	if o.asJSON {
		if err := a.json(res); err != nil {
			return err
		}
	} else {
		a.warnGone(res)
	}
	if len(d.problems) > 0 {
		return exitError(1)
	}
	return nil
}

// sessionsToRead is the SSO sessions this run reads, and whether the person chose them just now.
func (a *app) sessionsToRead(cfg *aws.Config, flag []string, interactive bool) ([]string, bool, error) {
	all := sortedKeys(cfg.Sessions)
	if len(flag) > 0 {
		var names []string
		for _, n := range flag {
			if cfg.Sessions[n] == nil {
				return nil, false, fmt.Errorf("%s has no [sso-session %s]; it has %s\nto read the first: coswitch discover --session %s", a.short(cfg.Path), n, strings.Join(all, ", "), shellWord(all[0]))
			}
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		return names, false, nil
	}
	if len(all) == 1 {
		return all, false, nil
	}
	var saved, missing []string
	for _, n := range a.cfg.Sessions {
		if cfg.Sessions[n] != nil {
			saved = append(saved, n)
		} else {
			missing = append(missing, n)
		}
	}
	if len(saved) > 0 && len(missing) == 0 {
		fmt.Fprintf(a.stderr, "Reading SSO %s %s (discover.sessions in %s).\n",
			plural(len(saved), "session", "sessions"), strings.Join(saved, ", "), a.short(a.cfg.Path))
		return saved, false, nil
	}
	if len(missing) > 0 {
		fmt.Fprintf(a.stderr, "discover.sessions in %s names %s, which %s does not have.\n", a.short(a.cfg.Path), strings.Join(missing, ", "), a.short(cfg.Path))
	}
	if !interactive {
		return nil, false, fmt.Errorf("%s has %d SSO sessions (%s); choose which to read with `coswitch discover --session %s`, or run discover in a terminal to be asked",
			a.short(cfg.Path), len(all), strings.Join(all, ", "), terminal.Quote(all[0]))
	}
	var items []ui.Item
	for _, n := range all {
		note := cfg.Sessions[n].StartURL
		if t := aws.ReadToken(a.home, n); t.Valid() {
			note += " · signed in, " + plugins.Hours(time.Until(t.Expiry())) + " left"
		} else {
			note += " · signs in when read"
		}
		items = append(items, ui.Item{Value: n, Note: note})
	}
	picked, err := ui.PickMany("Which SSO sessions should discover read? It signs in only to those.", items, make([]bool, len(items)))
	if err != nil {
		return nil, false, err
	}
	if len(picked) == 0 {
		fmt.Fprintln(a.stderr, "No SSO session chosen; nothing was read or written.")
		return nil, false, exitError(2)
	}
	var names []string
	for _, i := range picked {
		names = append(names, all[i])
	}
	return names, true, nil
}

// keepUnread keeps profiles of what was not read this time as they are.
func (d *discovery) keepUnread(ps []*aws.Profile) {
	for _, p := range ps {
		d.unread[p.Name] = true
	}
	d.planned = append(d.planned, ps...)
}

// readSessions signs in to each session to read when its token has expired, and lists its
// accounts and roles. The profiles of the other sessions stay as they are. A session whose
// accounts cannot be listed stops discover before any plan: a plan without them would show
// every account as gone.
func (a *app) readSessions(d *discovery) error {
	read := map[string]bool{}
	for _, name := range d.sessions {
		read[name] = true
		s := d.aws.Sessions[name]
		token := aws.ReadToken(a.home, s.Name)
		if !token.Valid() {
			fmt.Fprintf(a.stderr, "Signing in to AWS SSO %s (%s):\n", s.Name, s.StartURL)
			login := exec.Command("aws", "sso", "login", "--sso-session", s.Name)
			login.Stdin, login.Stdout, login.Stderr = os.Stdin, os.Stderr, os.Stderr
			if err := login.Run(); err != nil {
				fmt.Fprintf(a.stderr, "coswitch: couldn't sign in to AWS SSO %s; nothing was changed\nsign in with `aws sso login --sso-session %s`, then run `coswitch discover`\n", s.Name, shellWord(s.Name))
				return exitError(4)
			}
			token = aws.ReadToken(a.home, s.Name)
			if token == nil || token.AccessToken == "" {
				fmt.Fprintf(a.stderr, "coswitch: `aws sso login` succeeded but left no token for AWS SSO %s in %s; nothing was changed\nsign in with `aws sso login --sso-session %s`, then run `coswitch discover`\n",
					s.Name, a.short(filepath.Join(a.home, ".aws", "sso", "cache")), shellWord(s.Name))
				return exitError(4)
			}
		}
		accs, problems, err := aws.Accounts(aws.CLI, s, token.AccessToken)
		if err != nil {
			fmt.Fprintf(a.stderr, "coswitch: couldn't list %s's accounts: %s.\nNothing was changed. `aws sso login --sso-session %s` signs in again; then run discover again\n",
				s.Name, strings.TrimSuffix(err.Error(), "."), shellWord(s.Name))
			return exitError(4)
		}
		if len(accs) == 0 {
			return fmt.Errorf("AWS SSO %s lists no accounts for this sign-in; nothing was changed", s.Name)
		}
		d.problems = append(d.problems, problems...)
		d.read(s, accs)
	}
	for _, name := range sortedKeys(d.aws.Sessions) {
		if !read[name] {
			d.keepUnread(kept(d.aws, name))
		}
	}
	return nil
}

// read takes in what a session's listing found: its accounts, a profile for each of their roles
// (the person's own where one matches, else one of coswitch's), and coswitch's that are gone.
func (d *discovery) read(s *aws.Session, accounts []aws.Account) {
	accs := make([]aws.Account, len(accounts))
	for i, acc := range accounts {
		acc.Session = s.Name
		accs[i] = acc
	}
	profiles := d.aws.PlanProfiles(s, accs, d.planned)
	d.planned, d.all, d.accounts = append(d.planned, profiles.Managed...), append(d.all, profiles.All...), append(d.accounts, accs...)
	d.gone = append(d.gone, profiles.Gone...)
	for _, n := range profiles.Added {
		d.added[n] = true
	}
	for _, p := range profiles.All {
		d.profiles[s.Name+"/"+p.AccountID+"/"+p.Role] = p
	}
	for _, acc := range accs {
		if acc.Unread { // its roles could not be listed: its profiles stay as they are
			for _, p := range profiles.Managed {
				if p.AccountID == acc.ID {
					d.unread[p.Name] = true
				}
			}
		}
	}
}

// readClusters lists the EKS clusters of the accounts read. It signs in with every role found,
// as the rule for a cluster's sign-in needs, from a copy of ~/.aws/config that has a profile for
// each: the file itself changes only once the plan is accepted.
func (a *app) readClusters(d *discovery) error {
	regions := d.regions
	if len(regions) == 0 {
		seen := map[string]bool{}
		for _, n := range d.sessions {
			if r := d.aws.Sessions[n].Region; !seen[r] {
				seen[r] = true
				regions = append(regions, r)
			}
		}
	}
	d.regions = regions
	for _, c := range kube.ReadEKS(d.eksPath) {
		d.known = append(d.known, aws.Cluster{Name: c.Name, Region: c.Region, AccountID: c.AccountID, Account: accountOf(c.Context), Profile: c.Profile, Endpoint: c.Endpoint, CA: c.CA})
	}
	scan := aws.Scan{Read: map[string]bool{}}
	if accounts := uniqueAccounts(d.accounts); len(accounts) > 0 {
		// A user's profile may sign in through one of ours, even if a different
		// profile was selected for that role in this run.
		profiles := append([]*aws.Profile(nil), d.planned...)
		planned := map[string]bool{}
		for _, p := range profiles {
			planned[p.Name] = true
		}
		for _, name := range d.aws.Order {
			if p := d.aws.Profiles[name]; p.Managed && !planned[name] {
				profiles = append(profiles, p)
			}
		}
		full, err := d.aws.WithBlock(profiles)
		if err != nil {
			return err
		}
		// Ctrl-C also stops the aws processes, so the listing ends at once; catching it here lets
		// the copy be removed rather than left behind with the run.
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(stop)
		copyPath, err := a.scratch("aws-config", full)
		if err != nil {
			return fmt.Errorf("could not copy %s to read clusters: %v", a.short(d.aws.Path), err)
		}
		defer os.Remove(copyPath)
		// aws processes started together race to create their credential cache, and the loser
		// fails with "File exists"
		_ = os.MkdirAll(filepath.Join(a.home, ".aws", "cli", "cache"), 0o700)
		scan = aws.Clusters(aws.CLIWith(copyPath), accounts, d.all, regions)
		select {
		case <-stop:
			fmt.Fprintln(a.stderr, "\nCancelled; nothing was written.")
			return exitError(2)
		default:
		}
		for i, pr := range scan.Problems { // the copy is this run's own: name the file it copies
			scan.Problems[i] = strings.ReplaceAll(pr, copyPath, a.short(d.aws.Path))
		}
	}
	d.problems = append(d.problems, scan.Problems...)
	merged, keptClusters, goneClusters := scan.Merge(d.known)
	d.keptClusters, d.goneClusters = keptClusters, goneClusters
	for _, c := range merged {
		d.clusters = append(d.clusters, kube.Cluster{Context: aws.Slug(c.Account) + "/" + c.Name, AccountID: c.AccountID,
			Region: c.Region, Name: c.Name, Endpoint: c.Endpoint, CA: c.CA, Profile: c.Profile})
	}
	return nil
}

// scratch writes data to a file of coswitch's own state that only this run uses.
func (a *app) scratch(name string, data []byte) (string, error) {
	if err := os.MkdirAll(a.world.StateDir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(a.world.StateDir, "."+name+"-*")
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// uniqueAccounts lists an account once even when two sessions reach it.
func uniqueAccounts(accounts []aws.Account) []aws.Account {
	seen := map[string]bool{}
	var out []aws.Account
	for _, acc := range accounts {
		if !seen[acc.ID] {
			seen[acc.ID] = true
			out = append(out, acc)
		}
	}
	return out
}

// kept is a session's profiles as they were, when the session is not read this time.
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

// warnGone names the contexts that use a profile or cluster that is gone.
func (a *app) warnGone(res found) {
	gone := map[string]bool{}
	for _, p := range res.Gone {
		gone[p] = true
	}
	for _, name := range a.cfg.Order {
		if p := a.settingsOf(name)["aws.profile"]; gone[p] {
			if a.sensitive(a.savedSettings(name), "aws.profile") {
				p = mask
			}
			fmt.Fprintf(a.stderr, "Context %s uses aws.profile %s, which is gone. `coswitch edit %s` to change it.\n", name, p, terminal.Quote(name))
		}
	}
}

// settingsOf is a context's settings as `use` applies them: with what it extends, and ${...}
// filled in.
func (a *app) settingsOf(name string) config.Settings {
	return a.settingsIn(a.cfg, name)
}

func (a *app) settingsIn(cfg *config.Config, name string) config.Settings {
	_, s, _ := cfg.Resolve(name) // the config has already checked inheritance
	if e, err := config.Expand(s, name, a.reg.Resolve, a.state.BaseLookup(a.lookup)); err == nil {
		return e
	}
	return s
}

// proposal is a context discover would create.
type proposal struct {
	name, profile, kube string
	account, session    string
	role, cluster       string // the profile's role, and the cluster's own name
	guarded             bool   // production: confirm: true
	extra               bool   // a further role on its account: its name ends with the role
}

// summary is the proposal in a few words, what matters most first: the production mark, the role
// and the person's own profile it signs in with, and the cluster.
func (p proposal) summary() string {
	var parts []string
	if p.guarded {
		parts = append(parts, "! confirm")
	}
	if strings.HasSuffix(p.profile, "/"+p.role) { // coswitch's profile: its name says no more
		parts = append(parts, p.role)
	} else {
		parts = append(parts, p.role+" via "+p.profile)
	}
	if p.cluster != "" {
		parts = append(parts, "cluster "+p.cluster)
	}
	return strings.Join(parts, " · ")
}
