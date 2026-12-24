package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// discoverPlan is what discover would write once accepted.
type discoverPlan struct {
	contexts        []proposal
	gone            []removal // contexts removed
	stale           []removal // contexts whose role is gone, kept since nobody was asked
	block           []*aws.Profile
	added           []string
	removed         []string          // written by an earlier discover; nothing uses them now
	goneProfiles    []string          // coswitch's profiles for roles AWS no longer offers
	why             map[string]string // what uses an added profile, unless a new context names it
	unused          int               // profiles found that no kept context or cluster uses, so not written
	clusters        []kube.Cluster
	clustersAdded   []kube.Cluster
	clustersRemoved []kube.Cluster
	clustersSkip    int
	saveSessions    []string
	offered         []config.Offered // accounts discover.offered gains, or whose roles it adds
	offeredNew      []string         // of those, what an earlier discover had not shown: "new account x"
	writes          []write          // ~/.aws/config and eks.kubeconfig, when they change
	writesConfig    bool             // the config changes too; its content is known once the contexts are added
}

// planWrites keeps, of everything found, what the contexts use: the contexts created, those already
// in the config and not removed, and the clusters they switch to. What an earlier discover wrote
// for the sessions read and nothing uses any more is removed; what was not read this time stays
// as it was.
func (a *app) planWrites(d *discovery, keep []proposal, remove []removal) (*discoverPlan, error) {
	p := &discoverPlan{contexts: keep, why: map[string]string{}}
	staleProfile := map[string]bool{} // what a context kept though its role is gone signs in with
	for _, r := range remove {
		if r.kept {
			p.stale = append(p.stale, r)
			staleProfile[a.settingsOf(r.name)["aws.profile"]] = true
		} else {
			p.gone = append(p.gone, r)
		}
	}
	usedCluster := map[string]bool{}
	usedProfile := map[string]bool{}
	for _, c := range keep {
		usedProfile[c.profile] = true
		usedCluster[c.kube] = true
	}
	removed := map[string]bool{}
	for _, r := range p.gone {
		removed[r.name] = true
	}
	for _, n := range a.cfg.Order {
		if removed[n] {
			continue
		}
		s := a.settingsOf(n)
		if pr := s["aws.profile"]; !usedProfile[pr] {
			usedProfile[pr] = true
			p.why[pr] = "context " + n + " uses it"
		}
		usedCluster[s["kubernetes.context"]] = true
	}
	key := func(c kube.Cluster) string { return c.AccountID + "/" + c.Region + "/" + c.Name }
	known, unreadCluster := map[string]bool{}, map[string]bool{}
	for _, c := range d.known {
		known[c.AccountID+"/"+c.Region+"/"+c.Name] = true
	}
	for _, c := range d.keptClusters {
		unreadCluster[c.AccountID+"/"+c.Region+"/"+c.Name] = true
	}
	for _, c := range d.clusters {
		switch {
		case usedCluster[c.Context] && !known[key(c)]:
			p.clustersAdded = append(p.clustersAdded, c)
		case usedCluster[c.Context], unreadCluster[key(c)]:
		case known[key(c)]:
			p.clustersRemoved = append(p.clustersRemoved, c)
			continue
		default:
			p.clustersSkip++
			continue
		}
		p.clusters = append(p.clusters, c)
		if !usedProfile[c.Profile] {
			usedProfile[c.Profile] = true
			p.why[c.Profile] = "cluster " + c.Name + " signs in with it"
		}
	}
	for _, pr := range d.planned {
		old := d.aws.Profiles[pr.Name]
		switch {
		case usedProfile[pr.Name] || d.unread[pr.Name]:
			p.block = append(p.block, pr)
			if d.added[pr.Name] {
				p.added = append(p.added, pr.Name)
			}
		case old != nil && old.Managed:
			p.removed = append(p.removed, pr.Name)
		default:
			p.unused++
		}
	}
	// The profile of a context kept though its role is gone stays as it is, where it is.
	kept := false
	for _, name := range d.gone {
		if staleProfile[name] {
			p.block, kept = append(p.block, d.aws.Profiles[name]), true
		} else {
			p.goneProfiles = append(p.goneProfiles, name)
		}
	}
	// A block profile for a role a profile of the person's own now covers is never planned, yet the
	// new block leaves it out: say so, so the plan is all that is written.
	listed := map[string]bool{}
	for _, pr := range p.block {
		listed[pr.Name] = true
	}
	for _, n := range append(append([]string(nil), p.removed...), p.goneProfiles...) {
		listed[n] = true
	}
	for _, n := range d.aws.Order {
		if pr := d.aws.Profiles[n]; pr.Managed && !listed[n] {
			p.removed = append(p.removed, n)
		}
	}
	if kept {
		at := map[string]int{}
		for i, name := range d.aws.Order {
			at[name] = i + 1
		}
		sort.SliceStable(p.block, func(i, j int) bool {
			ai, aj := at[p.block[i].Name], at[p.block[j].Name]
			return ai != 0 && (aj == 0 || ai < aj)
		})
	}
	if d.asked {
		p.saveSessions = d.sessions
	}
	p.offered, p.offeredNew = a.offered(d)

	awsData, err := d.aws.WithBlock(p.block)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(awsData, d.aws.Raw()) {
		p.writes = append(p.writes, write{d.aws.Path, awsData})
	}
	old, err := os.ReadFile(d.eksPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("could not read %s: %v", a.short(d.eksPath), err)
	}
	if len(p.clusters) > 0 || old != nil {
		if eks := kube.EKS(p.clusters); !bytes.Equal(eks, old) {
			p.writes = append(p.writes, write{d.eksPath, eks})
		}
	}
	p.writesConfig = len(keep)+len(p.gone) > 0 || len(p.saveSessions) > 0 || len(p.offered) > 0
	return p, nil
}

// offered is what discover.offered gains: each account read, with the roles it offers now added
// to those it offered before. An account whose roles could not be read is left for next time.
// fresh labels newly recorded accounts and roles in sessions discover has read before.
func (a *app) offered(d *discovery) (out []config.Offered, fresh []string) {
	var ids []string
	now, names := map[string][]string{}, map[string]string{}
	shown := map[string]bool{} // an id is new only in a session an earlier discover read
	for _, acc := range d.accounts {
		if _, ok := a.cfg.Offered[acc.ID]; ok {
			shown[acc.Session] = true
		}
	}
	isNew := map[string]bool{}
	for _, acc := range d.accounts {
		if acc.Unread {
			continue
		}
		if _, ok := now[acc.ID]; !ok {
			ids = append(ids, acc.ID)
		}
		names[acc.ID] = acc.Name
		now[acc.ID] = append(now[acc.ID], acc.Roles...)
		isNew[acc.ID] = isNew[acc.ID] || shown[acc.Session]
	}
	for _, id := range ids {
		before, known := a.cfg.Offered[id]
		roles := append(append([]string(nil), before...), now[id]...)
		slices.Sort(roles)
		roles = slices.Compact(roles)
		if known && before != nil && len(roles) == len(before) {
			continue
		}
		out = append(out, config.Offered{Key: id, Label: names[id], Roles: roles})
		switch {
		case !isNew[id]:
		case !known:
			fresh = append(fresh, "new account "+names[id])
		case before != nil:
			var added []string
			for _, r := range roles {
				if !slices.Contains(before, r) {
					added = append(added, r)
				}
			}
			fresh = append(fresh, plural(len(added), "new role ", "new roles ")+strings.Join(added, ", ")+" on "+names[id])
		}
	}
	return out, fresh
}

// changesFiles says whether accepting the plan would write anything.
func (p *discoverPlan) changesFiles() bool { return len(p.writes) > 0 || p.writesConfig }

// question is the one question before writing: what it would change, in a few words.
func (p *discoverPlan) question() string {
	var parts []string
	if n := len(p.contexts); n > 0 {
		parts = append(parts, "create "+count(n, "context", "contexts"))
	}
	if what := things(0, len(p.added), len(p.clustersAdded)); what != "" {
		parts = append(parts, "add "+what)
	}
	if what := things(len(p.gone), len(p.removed)+len(p.goneProfiles), len(p.clustersRemoved)); what != "" {
		parts = append(parts, "remove "+what)
	}
	if len(parts) == 0 {
		return "Write these changes? [Y/n] "
	}
	q := strings.Join(parts, ", ")
	return strings.ToUpper(q[:1]) + q[1:] + "? [Y/n] "
}

// things says "1 context, 3 profiles and 1 cluster".
func things(contexts, profiles, clusters int) string {
	var out []string
	if contexts > 0 {
		out = append(out, count(contexts, "context", "contexts"))
	}
	if profiles > 0 {
		out = append(out, count(profiles, "profile", "profiles"))
	}
	if clusters > 0 {
		out = append(out, count(clusters, "cluster", "clusters"))
	}
	if len(out) < 2 {
		return strings.Join(out, "")
	}
	return strings.Join(out[:len(out)-1], ", ") + " and " + out[len(out)-1]
}

func (a *app) printPlan(d *discovery, p *discoverPlan, dryRun bool, pattern string) {
	roles := 0
	for _, acc := range d.accounts {
		roles += len(acc.Roles)
	}
	clusters := "no EKS cluster"
	if len(d.clusters) > 0 {
		clusters = count(len(d.clusters), "EKS cluster", "EKS clusters")
	}
	fmt.Fprintf(a.stderr, "\nRead SSO %s %s: %s with %s; %s in %s.\n\n", plural(len(d.sessions), "session", "sessions"),
		strings.Join(d.sessions, ", "), count(len(uniqueAccounts(d.accounts)), "account", "accounts"), count(roles, "role", "roles"),
		clusters, strings.Join(d.regions, ", "))
	if len(p.contexts) > 0 {
		a.printNames(p.contexts, accountPrefix(d.all), pattern)
	}

	theirs := len(a.cfg.Order) - len(p.gone)
	switch {
	case len(p.contexts)+len(p.gone)+len(p.stale) > 0:
		head, kept := a.short(a.cfg.Path)+": "+contextChanges(len(p.contexts), len(p.gone), true), yours(theirs, "context", "contexts")+":"
		if ansi.StringWidth(head+kept) > 80 { // the rows below say they are contexts; one line beats the noun
			head = a.short(a.cfg.Path) + ": " + contextChanges(len(p.contexts), len(p.gone), false)
		}
		fmt.Fprintln(a.stderr, fit(head, kept))
		width := 0
		for _, c := range p.contexts {
			width = max(width, len(c.name))
		}
		for _, r := range append(p.gone[:len(p.gone):len(p.gone)], p.stale...) {
			width = max(width, len(r.name))
		}
		width = min(width, 34) // a longer name puts what it does on the line below
		row := func(mark, name, what string) {
			if len(name) > width {
				fmt.Fprintf(a.stderr, "    %s %s\n        %s\n", mark, name, what)
				return
			}
			fmt.Fprintf(a.stderr, "    %s %-*s  %s\n", mark, width, name, what)
		}
		group := ""
		for _, c := range p.contexts {
			if key := c.session + "/" + c.account; key != group {
				group = key
				mark := ""
				if c.guarded {
					mark = "! "
				}
				fmt.Fprintf(a.stderr, "  %s%s:\n", mark, c.account)
			}
			row("+", c.name, c.summary())
		}
		if len(p.gone) > 0 {
			fmt.Fprintln(a.stderr, "  Contexts to remove:")
		}
		for _, r := range p.gone {
			row("-", r.name, r.why)
		}
		if len(p.stale) > 0 {
			fmt.Fprintln(a.stderr, "  Kept, though their roles are gone from AWS:")
		}
		for _, r := range p.stale {
			row("!", r.name, r.why+"; kept")
		}
		if len(p.stale) > 0 {
			fmt.Fprintf(a.stderr, "  Run coswitch discover in a terminal to remove %s.\n", plural(len(p.stale), "it", "them"))
		}
	case p.writesConfig:
		fmt.Fprintln(a.stderr, fit(a.short(a.cfg.Path)+": no context to create", yours(theirs, "context", "contexts")+":"))
	default:
		fmt.Fprintf(a.stderr, "%s: unchanged, no new context.\n", a.short(a.cfg.Path))
	}
	if len(p.saveSessions)+len(p.offered) > 0 {
		fmt.Fprintln(a.stderr, "  Discover settings:")
	}
	if len(p.saveSessions) > 0 {
		fmt.Fprintf(a.stderr, "    + discover.sessions: [%s]  the next discover reads %s without asking\n", strings.Join(p.saveSessions, ", "), strings.Join(p.saveSessions, ", "))
	}
	switch {
	case len(p.offeredNew) > 0: // name the new records before they keep deleted contexts absent
		lines := wrapSpaces("discover.offered: "+strings.Join(p.offeredNew, "; "), 74)
		fmt.Fprintf(a.stderr, "    + %s\n", strings.Join(lines, "\n      "))
	case len(p.offered) > 0:
		fmt.Fprintf(a.stderr, "    + discover.offered: %s; deleted contexts stay absent\n", count(len(p.offered), "account", "accounts"))
	}

	hand := d.aws.UnmanagedProfileCount()
	if len(p.added)+len(p.goneProfiles)+len(p.removed) == 0 {
		fmt.Fprintln(a.stderr, fit(a.short(d.aws.Path)+": unchanged, "+count(len(p.block), "profile", "profiles")+" in coswitch's block", yours(hand, "profile", "profiles")+"."))
	} else {
		fmt.Fprintln(a.stderr, fit(a.short(d.aws.Path)+": "+changes(len(p.added), len(p.goneProfiles)+len(p.removed), "profile", "profiles")+" in coswitch's block", yours(hand, "profile", "profiles")+":"))
		named, width := 0, 0
		for _, n := range p.added {
			if p.why[n] == "" {
				named++
			} else {
				width = max(width, len(n))
			}
		}
		for _, n := range append(append([]string(nil), p.goneProfiles...), p.removed...) {
			width = max(width, len(n))
		}
		if named > 0 {
			fmt.Fprintf(a.stderr, "  + %d named by the contexts above\n", named)
		}
		for _, n := range p.added {
			if why := p.why[n]; why != "" {
				fmt.Fprintf(a.stderr, "  + %-*s  %s\n", width, n, why)
			}
		}
		for _, n := range p.removed {
			fmt.Fprintf(a.stderr, "  - %-*s  no context uses it\n", width, n)
		}
		for _, n := range p.goneProfiles {
			fmt.Fprintf(a.stderr, "  - %-*s  no longer offered by AWS SSO\n", width, n)
		}
	}

	switch {
	case len(p.clusters)+len(d.goneClusters)+len(p.clustersRemoved) == 0:
		fmt.Fprintln(a.stderr, fit(a.short(d.eksPath)+": no cluster", "; ~/.kube/config untouched."))
	case len(p.clustersAdded)+len(d.goneClusters)+len(d.keptClusters)+len(p.clustersRemoved) == 0:
		fmt.Fprintln(a.stderr, fit(a.short(d.eksPath)+": unchanged, "+count(len(p.clusters), "cluster", "clusters"), "; ~/.kube/config untouched."))
	default:
		fmt.Fprintln(a.stderr, fit(a.short(d.eksPath)+": "+changes(len(p.clustersAdded), len(d.goneClusters)+len(p.clustersRemoved), "cluster", "clusters"), "; ~/.kube/config untouched:"))
		for _, c := range p.clustersAdded {
			fmt.Fprintf(a.stderr, "  + %s  signs in as %s\n", c.Context, strings.TrimPrefix(c.Profile, accountOf(c.Context)+"/"))
		}
		for _, c := range p.clustersRemoved {
			fmt.Fprintf(a.stderr, "  - %s  no context uses it\n", c.Context)
		}
		for _, c := range d.goneClusters {
			fmt.Fprintf(a.stderr, "  - %s/%s  (gone)\n", aws.Slug(c.Account), c.Name)
		}
		for _, c := range d.keptClusters {
			fmt.Fprintf(a.stderr, "  ? %s/%s  kept as it was: could not be read this time\n", aws.Slug(c.Account), c.Name)
		}
	}

	if p.unused+p.clustersSkip > 0 {
		fmt.Fprintf(a.stderr, "Not written: %s that no context uses.\n", things(0, p.unused, p.clustersSkip))
	}
	if p.changesFiles() && !dryRun {
		fmt.Fprintf(a.stderr, "Copies go to %s first.\n\n", a.short(a.backups()))
	}
}

// contextChanges says "2 contexts to create, 1 to remove", or without the noun "2 to create, 1 to
// remove".
func contextChanges(create, remove int, noun bool) string {
	what := func(n int) string {
		if noun {
			return count(n, "context", "contexts")
		}
		return fmt.Sprint(n)
	}
	switch {
	case create+remove == 0:
		return "no context to add or remove"
	case remove == 0:
		return what(create) + " to create"
	case create == 0:
		return what(remove) + " to remove"
	}
	return what(create) + " to create, " + fmt.Sprint(remove) + " to remove"
}

// writePlan copies the files it changes, then writes them: ~/.aws/config first, since the
// contexts and clusters name its profiles. It returns the backup's folder.
func (a *app) writePlan(p *discoverPlan, d *discovery) (string, error) {
	var oldContexts map[string]*config.Context
	writes := p.writes
	keep := p.contexts
	if p.writesConfig {
		oldContexts = maps.Clone(a.cfg.Contexts)
		for _, r := range p.gone {
			a.cfg.RemoveContext(r.name)
		}
		for _, c := range keep {
			a.cfg.Set(c.name, "aws.profile", c.profile)
			if c.kube != "" {
				a.cfg.Set(c.name, "kubernetes.context", c.kube)
			}
			if c.guarded {
				a.cfg.SetContextKey(c.name, "confirm", "true")
			}
		}
		if len(p.saveSessions) > 0 {
			a.cfg.SetDiscoverSessions(p.saveSessions)
		}
		if len(p.offered) > 0 {
			a.cfg.AddDiscoverOffered(p.offered)
		}
		data, err := a.cfg.Bytes()
		if err != nil {
			return "", err
		}
		writes = append(writes[:len(writes):len(writes)], write{a.cfg.Path, data})
	}
	dir, err := a.saveBackup(writes, time.Now())
	if err != nil {
		return "", fmt.Errorf("could not copy the files before writing them, so nothing was written: %v", err)
	}
	for i, w := range writes {
		if err := safefile.Write(w.path, w.data, 0o600); err != nil {
			if i == 0 {
				return "", fmt.Errorf("could not write %s, so nothing was written: %v", a.short(w.path), err)
			}
			return "", fmt.Errorf("could not write %s: %v. `coswitch discover --undo` puts back the files written before it", a.short(w.path), err)
		}
		switch w.path {
		case d.aws.Path:
			fmt.Fprintf(a.stderr, "Wrote %s: %s in coswitch's block.\n", a.short(w.path), changes(len(p.added), len(p.goneProfiles)+len(p.removed), "profile", "profiles"))
		case d.eksPath:
			fmt.Fprintf(a.stderr, "Wrote %s: %s.\n", a.short(w.path), changes(len(p.clustersAdded), len(d.goneClusters)+len(p.clustersRemoved), "cluster", "clusters"))
		default:
			what := []string{}
			if len(keep) > 0 {
				what = append(what, count(len(keep), "new context", "new contexts"))
			}
			if len(p.gone) > 0 {
				what = append(what, fmt.Sprintf("%d removed", len(p.gone)))
			}
			if len(p.saveSessions)+len(p.offered) > 0 {
				what = append(what, "discover settings")
			}
			a.wrapped(fmt.Sprintf("Wrote %s: %s.", a.short(w.path), strings.Join(what, ", ")))
		}
	}
	fmt.Fprintf(a.stderr, "Backup: %s\nUndo: coswitch discover --undo\n", a.short(dir))
	if len(keep) > 0 {
		fmt.Fprintf(a.stderr, "Switch: coswitch use %s\n", terminal.Quote(keep[0].name))
	}
	if p.writesConfig && a.pruneRemovedSecrets(oldContexts, a.cfg.Contexts) > 0 {
		fmt.Fprintln(a.stderr, "Undo restores files only; deleted secrets are not restored.")
	}
	return dir, nil
}

// changes says "2 profiles added, 1 removed", or "no change".
func changes(added, removed int, one, many string) string {
	var parts []string
	if added > 0 {
		parts = append(parts, count(added, one, many)+" added")
	}
	if removed > 0 {
		parts = append(parts, count(removed, one, many)+" removed")
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, ", ")
}

func count(n int, one, many string) string { return fmt.Sprintf("%d %s", n, plural(n, one, many)) }

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// fit joins a header's head and tail, or, when that would pass the 80 columns of a default terminal,
// puts the tail on its own indented line after its punctuation, so the terminal never cuts a word in two.
func fit(head, tail string) string {
	rest := strings.TrimLeft(tail, "; ")
	if rest == tail || ansi.StringWidth(head+tail) <= 80 {
		return head + tail
	}
	return head + strings.TrimSpace(tail[:len(tail)-len(rest)]) + "\n  " + rest
}

// yours says that the person's own things stay: " (3 of yours kept)".
func yours(n int, one, many string) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d of yours kept)", n)
}
