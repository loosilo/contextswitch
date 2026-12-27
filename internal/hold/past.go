package hold

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// recent is how many commits say whose a folder is.
const recent = 20

// Logged is a commit's author address and name.
type Logged struct{ Address, Author string }

// Choice is an address to commit with here, and why it is offered.
type Choice struct{ Address, Why string }

// tally counts addresses, listing each once in the order it is first met, the most met first.
func tally(addresses []string) ([]string, map[string]int) {
	count := map[string]int{}
	var order []string
	for _, a := range addresses {
		if count[a] == 0 {
			order = append(order, a)
		}
		count[a]++
	}
	slices.SortStableFunc(order, func(x, y string) int { return cmp.Compare(count[y], count[x]) })
	return order, count
}

// Outvoted is for a commit in a folder no context names: the address a context has that at least as many of
// the last commits carry as carry now's, with how many of how many. log is newest first.
func Outvoted(log []string, now string, known map[string]bool) (address string, count, of int, ok bool) {
	log = log[:min(len(log), recent)]
	order, counts := tally(log)
	for _, a := range order {
		if known[a] && a != now {
			return a, counts[a], len(log), counts[a] >= counts[now]
		}
	}
	return "", 0, 0, false
}

// Choices is what the commits of a folder leave to choose from when git would commit as me with the address
// now, most used first; nothing when no commit here speaks against that address. log is newest first. The
// person's own commits are looked at, and only when they have none here, everybody's.
func Choices(log []Logged, me, now string) []Choice {
	alike := func(a, b string) bool {
		a, b = strings.ToLower(a), strings.ToLower(b)
		return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
	}
	local := func(address string) string { l, _, _ := strings.Cut(address, "@"); return l }
	var pool []string
	for _, c := range log {
		if len(pool) < recent && (c.Address == now || alike(c.Author, me) || now != "" && local(c.Address) == local(now)) {
			pool = append(pool, c.Address)
		}
	}
	whose, author := "your", map[string]string{}
	if len(pool) == 0 {
		whose = "the"
		for _, c := range log[:min(len(log), recent)] {
			pool = append(pool, c.Address)
			if author[c.Address] == "" {
				author[c.Address] = c.Author
			}
		}
	}
	if !slices.ContainsFunc(pool, func(a string) bool { return a != now }) {
		return nil
	}
	order, count := tally(pool)
	order = slices.DeleteFunc(order, func(a string) bool { return a == now })
	order = order[:min(len(order), 3)]
	if now != "" {
		order = append(order, now)
		slices.SortStableFunc(order, func(x, y string) int { return cmp.Compare(count[y], count[x]) })
	}
	var out []Choice
	for _, address := range order {
		var why []string
		switch n := len(pool); {
		case count[address] == 0:
		case n == 1:
			why = append(why, whose+" last commit here")
		case count[address] == n:
			why = append(why, fmt.Sprintf("%s last %d commits here", whose, n))
		default:
			why = append(why, fmt.Sprintf("%d of %s last %d commits here", count[address], whose, n))
		}
		if by := author[address]; by != "" {
			why = append(why, "by "+by)
		}
		if address == now {
			why = append(why, "what git uses now")
		}
		out = append(out, Choice{address, strings.Join(why, ", ")})
	}
	return out
}
