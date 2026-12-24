package cli

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/kube"
)

// Keep a whole prefix ending at a separator, so payments and payroll never lose "pay".
// A single account (or several roles of it) has no shared prefix.
func accountPrefix(profiles []*aws.Profile) string {
	names := map[string]string{}
	for _, p := range profiles {
		names[p.AccountID] = p.Account
	}
	if len(names) < 2 {
		return ""
	}
	prefix, first := "", true
	for _, name := range names {
		if first {
			prefix, first = name, false
			continue
		}
		for !strings.HasPrefix(name, prefix) {
			_, size := utf8.DecodeLastRuneInString(prefix)
			prefix = prefix[:len(prefix)-size]
		}
	}
	i := strings.LastIndexAny(prefix, "-_ /.")
	if i < 0 {
		return ""
	}
	prefix = prefix[:i+1]
	for _, name := range names {
		if aws.Slug(strings.TrimPrefix(name, prefix)) == "" {
			return ""
		}
	}
	return prefix
}

// pair is an account and one of its roles.
type pair struct {
	session, accountID, account string
	role, profile               string
	via                         string // the person's own profile for it, if they have one
	prod, readOnly              bool
	contexts                    []string // the contexts that switch to it now
	unseen, unread              bool
	gone                        bool // AWS no longer offers the role: its contexts go
}

// production is an account whose name says so in a part of its own: "payments-prod" is,
// "payments-nonprod" and "product" are not. Its contexts ask why before switching.
func production(account string) bool {
	for _, part := range strings.FieldsFunc(strings.ToLower(account), func(r rune) bool { return strings.ContainsRune("-_. ", r) }) {
		if part == "prod" || part == "production" {
			return true
		}
	}
	return false
}

// pairs includes every offered role and existing contexts whose role is gone.
func (a *app) pairs(d *discovery) []*pair {
	sessionOf := map[string]string{}
	for _, s := range d.aws.Sessions {
		sessionOf[s.StartURL] = s.Name
	}
	byName := map[string]*aws.Profile{} // in ~/.aws/config, or one discover would write
	for _, p := range d.all {
		byName[p.Name] = p
	}
	for name, p := range d.aws.Profiles {
		byName[name] = p
	}
	contexts := map[string][]string{}
	for _, n := range a.cfg.Order {
		if p := byName[a.settingsOf(n)["aws.profile"]]; p != nil && p.AccountID != "" && p.Role != "" {
			s := p.Session
			if s == "" {
				s = sessionOf[p.StartURL]
			}
			k := s + "/" + p.AccountID + "/" + p.Role
			contexts[k] = append(contexts[k], n)
		}
	}
	var out []*pair
	for _, acc := range d.accounts {
		prefix := acc.Session + "/" + acc.ID + "/"
		roles := acc.Roles
		if acc.Unread { // what it had is kept: the roles of its profiles
			roles = nil
			for k := range d.profiles {
				if role, ok := strings.CutPrefix(k, prefix); ok {
					roles = append(roles, role)
				}
			}
		}
		seen := a.cfg.Offered[acc.ID]
		var mine []*pair
		for _, role := range roles {
			pr := d.profiles[prefix+role]
			p := &pair{session: acc.Session, accountID: acc.ID, account: acc.Name, role: role, profile: pr.Name,
				prod: production(acc.Name), readOnly: pr.ReadOnly(), contexts: contexts[prefix+role],
				unseen: !slices.Contains(seen, role), unread: acc.Unread}
			if !pr.Managed {
				p.via = pr.Name
			}
			mine = append(mine, p)
		}
		if !acc.Unread {
			for k, names := range contexts {
				role, ok := strings.CutPrefix(k, prefix)
				if ok && !slices.Contains(roles, role) {
					pr := &aws.Profile{Role: role}
					mine = append(mine, &pair{session: acc.Session, accountID: acc.ID, account: acc.Name, role: role,
						profile: a.settingsOf(names[0])["aws.profile"], prod: production(acc.Name), readOnly: pr.ReadOnly(), contexts: names, gone: true})
				}
			}
		}
		sort.SliceStable(mine, func(i, j int) bool { return mine[i].role < mine[j].role })
		out = append(out, mine...)
	}
	return out
}

// removal is a context discover deletes, and why.
type removal struct {
	name, why string
	kept      bool // its role is gone, but nobody was asked: it stays, and the plan says so
}

// contextsFor creates a context for every offered pair that has none. Existing names stay;
// the first role (read-only first, then by name) takes the account name, others add their role.
// Gone roles are removed only when the plan will be presented for acceptance.
func (a *app) contextsFor(d *discovery, pairs []*pair, pattern string, asked bool) (create []proposal, remove []removal) {
	prefix := accountPrefix(d.all)
	taken := map[string]bool{}
	for name := range a.cfg.Contexts {
		taken[name] = true
	}
	bases := map[string]bool{}
	for start := 0; start < len(pairs); {
		end := start + 1
		for end < len(pairs) && pairs[end].session == pairs[start].session && pairs[end].accountID == pairs[start].accountID {
			end++
		}
		account := pairs[start:end]
		start = end

		id, name := account[0].accountID, account[0].account
		base := aws.Slug(strings.TrimPrefix(name, prefix))
		if pattern != "" {
			base = aws.Slug(strings.ReplaceAll(pattern, "{{account}}", name))
		}
		if bases[base] {
			base += "-" + id
		}
		bases[base] = true
		var clusters []kube.Cluster
		for _, c := range d.clusters {
			if c.AccountID == id {
				clusters = append(clusters, c)
			}
		}
		var offered []*pair
		first := true // no context on this account yet: the first new one takes its name
		for _, p := range account {
			if !p.gone {
				offered = append(offered, p)
				first = first && len(p.contexts) == 0
			}
		}
		sort.SliceStable(offered, func(i, j int) bool { return offered[i].readOnly && !offered[j].readOnly })
		for _, p := range offered {
			if len(p.contexts) > 0 || !p.unseen || p.unread {
				continue
			}
			short, full := base, aws.Slug(name)
			if !first {
				short, full = short+"-"+aws.Slug(p.role), full+"-"+aws.Slug(p.role)
			}
			targets := clusters
			if len(targets) == 0 {
				targets = []kube.Cluster{{}}
			}
			for _, c := range targets {
				n, f := short, full
				if len(clusters) > 1 {
					n, f = n+"-"+aws.Slug(c.Name), f+"-"+aws.Slug(c.Name)
				}
				if taken[n] {
					n = f
				}
				if taken[n] {
					n = f + "-" + id
					for i := 2; taken[n]; i++ {
						n = fmt.Sprintf("%s-%s-%d", f, id, i)
					}
				}
				taken[n] = true
				create = append(create, proposal{name: n, account: name, session: p.session, profile: p.profile, role: p.role, kube: c.Context, cluster: c.Name,
					guarded: p.prod, extra: !first})
			}
			first = false
		}
	}

	going := map[string]string{}
	for _, p := range pairs {
		if len(p.contexts) > 0 && p.gone {
			why := "role " + p.role + " is gone from AWS"
			for _, n := range p.contexts {
				going[n] = why
			}
		}
	}
	for changed := asked; changed; { // what a context that stays extends, stays
		changed = false
		for _, n := range a.cfg.Order {
			if e := a.cfg.Contexts[n].Extends; going[n] == "" && going[e] != "" {
				delete(going, e)
				changed = true
			}
		}
	}
	for _, n := range a.cfg.Order {
		if why := going[n]; why != "" {
			remove = append(remove, removal{n, why, !asked})
		}
	}
	return create, remove
}

// printNames says how the new contexts were named.
func (a *app) printNames(create []proposal, prefix, pattern string) {
	text := "Context names: account names (no shared prefix)."
	switch {
	case pattern != "":
		text = "Context names: " + pattern + " (account names, slugged)."
	case prefix != "":
		text = fmt.Sprintf("Context names: account names without shared prefix %q.", prefix)
	}
	for _, c := range create {
		if c.extra {
			text += " Contexts you have keep their names. A new one takes its account's name when the account has no context yet and it is the first role (read-only roles first, then by name); each other adds its role: " + c.name + "."
			break
		}
	}
	a.wrapped(text)
}

// wrapped prints text in lines of at most 80 columns, or the terminal's width if it is narrower.
func (a *app) wrapped(text string) {
	width := a.width
	if width <= 0 || width > 80 {
		width = 80
	}
	fmt.Fprintln(a.stderr, strings.Join(wrapSpaces(text, width), "\n"))
}

// wrapSpaces breaks text into lines of at most width columns at spaces only, so a name like
// ledger-staging-developer stays whole.
func wrapSpaces(text string, width int) []string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case ansi.StringWidth(line)+1+ansi.StringWidth(w) <= width:
			line += " " + w
		default:
			lines, line = append(lines, line), w
		}
	}
	return append(lines, line)
}
