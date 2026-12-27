package cli

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/plugins"
)

func (a *app) diffCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diff CONTEXT CONTEXT",
		Short: "Show what differs between two contexts",
		Long: `Show each setting that differs between two contexts, with the value of the first
and of the second, and their folder, confirm and expires. Secret values are not
read; what differs is which keychain item each context names.`,
		Example:           "  coswitch diff acme-dev acme-staging",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: a.completeDiff,
		RunE: func(_ *cobra.Command, args []string) error {
			if err := a.load(); err != nil {
				return err
			}
			var names [2]string
			var settings [2]map[string]string
			var own [3][2]string // the context's own keys: folder, confirm and expires
			for i, arg := range args {
				name, err := a.findContext(arg)
				if err != nil {
					return err
				}
				ctx, raw, err := a.cfg.Resolve(name)
				if err != nil {
					return err
				}
				if err := a.reg.Unasked(raw); err != nil {
					return inContext(name, err)
				}
				a.learn(raw)
				names[i], settings[i], own[0][i] = name, raw, ctx.Folder
				if ctx.Confirm {
					own[1][i] = "true"
				}
				if ctx.Expires > 0 {
					own[2][i] = human(ctx.Expires)
				}
			}
			var rows [][3]string
			add := func(key, one, other string) { rows = append(rows, [3]string{key, one, other}) }
			said := func(i int, key string) string {
				if _, ok := settings[i][key]; !ok {
					return "-"
				}
				return a.word(key, a.shown(settings[i], key), settings[i])
			}
			seen := []string{}
			a.reg.EachSet(union(settings[0], settings[1]), func(_ plugins.Plugin, _ plugins.Key, key string) {
				one, has := settings[0][key]
				other, had := settings[1][key]
				if (one != other || has != had) && !slices.Contains(seen, key) {
					seen = append(seen, key)
					first := said(0, key)
					add(a.reg.Said(key), first, beside(said(1, key), first))
				}
			})
			for i, key := range []string{"folder", "confirm", "expires"} {
				if one, other := cmp.Or(own[i][0], "-"), cmp.Or(own[i][1], "-"); one != other {
					add(key, one, other)
				}
			}
			if len(rows) == 0 {
				fmt.Fprintf(a.stderr, "%s and %s set the same.\n", names[0], names[1])
				return nil
			}
			rows = slices.Insert(rows, 0, [3]string{"", names[0], names[1]})
			var w [2]int
			for _, r := range rows {
				w[0], w[1] = max(w[0], visible(r[0])), max(w[1], visible(r[1]))
			}
			for _, r := range rows {
				fmt.Fprintf(a.stdout, "%-*s  %-*s  %s\n", w[0], r[0], w[1], r[1], r[2])
			}
			return nil
		},
	}
}
