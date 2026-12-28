package hold

import (
	"slices"
	"testing"
)

const (
	yoga   = "noor@yoga.example"
	haddad = "noor@haddadweb.example"
	anna   = "anna@yoga.example"
	bikes  = "noor@bikes.example"
)

var (
	y = Logged{yoga, "Noor"}
	h = Logged{haddad, "Noor"}
	a = Logged{anna, "Anna"}
)

func history(parts ...[]Logged) []Logged { return slices.Concat(parts...) }

func times(n int, c Logged) []Logged { return slices.Repeat([]Logged{c}, n) }

// The design's histories of commits: what there is to choose from, newest commit first.
func TestChoices(t *testing.T) {
	for _, c := range []struct {
		name    string
		log     []Logged
		me, now string
		want    []string // the addresses offered; none means git's stands
	}{
		{"no commits", nil, "Noor", haddad, nil},
		{"all from git's address", times(5, h), "Noor", haddad, nil},
		{"all from the other", times(6, y), "Noor", haddad, []string{yoga, haddad}},
		{"six right, the last one an accident", history(times(1, h), times(6, y)), "Noor", haddad, []string{yoga, haddad}},
		{"the accident in the middle", []Logged{y, y, h, y}, "Noor", haddad, []string{yoga, haddad}},
		{"more accidents than right ones", history(times(6, h), times(1, y)), "Noor", haddad, []string{haddad, yoga}},
		{"git is right, one old accident", history(times(6, y), times(1, h)), "Noor", yoga, []string{yoga, haddad}},
		{"the right ones older than 20 commits of a colleague", history(times(1, h), times(40, a), times(3, y)), "Noor", haddad, []string{yoga, haddad}},
		{"a colleague's commits, all of mine from git's address", []Logged{a, h, a, h}, "Noor", haddad, nil},
		{"my name was written otherwise there", history(times(1, h), times(3, Logged{yoga, "Noor Haddad"})), "Noor", haddad, []string{yoga, haddad}},
		{"another name, the same part before the @", history(times(1, h), times(3, Logged{yoga, "nh"})), "Noor", haddad, []string{yoga, haddad}},
		{"only a colleague's", times(3, a), "Noor", haddad, []string{anna, haddad}},
		{"each differing address is shown", []Logged{h, y, {bikes, "Noor"}, {"noor@museum.example", "Noor"}, {"noor@print.example", "Noor"}}, "Noor", haddad, []string{yoga, bikes, "noor@museum.example", "noor@print.example", haddad}},
		{"git has no address", times(3, y), "", "", []string{yoga}},
	} {
		var got []string
		for _, choice := range Choices(c.log, c.me, c.now) {
			got = append(got, choice.Address)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestChoicesSayWhy(t *testing.T) {
	got := Choices(history(times(1, h), times(6, y)), "Noor", haddad)
	want := []Choice{{yoga, "6 of your last 7 commits here"}, {haddad, "1 of your last 7 commits here, what git uses now"}}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	got = Choices(times(3, a), "Noor", haddad)
	want = []Choice{{anna, "the last 3 commits here, by Anna"}, {haddad, "what git uses now"}}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// The design's histories for a folder no context names: whether a commit there waits.
func TestOutvoted(t *testing.T) {
	known := map[string]bool{yoga: true, bikes: true}
	for i, c := range []struct {
		log   []string
		now   string
		waits bool
	}{
		{[]string{yoga, yoga, yoga}, bikes, true},
		{[]string{haddad, yoga}, bikes, true},
		{[]string{yoga, yoga, yoga}, haddad, true},
		{[]string{haddad, yoga, yoga, yoga, yoga, yoga, yoga}, haddad, true},
		{[]string{haddad, yoga}, haddad, true},
		{[]string{haddad, haddad, haddad, yoga}, haddad, false},
		{[]string{anna, anna, anna}, haddad, false},
		{[]string{yoga, yoga, yoga}, yoga, false},
		{nil, haddad, false},
	} {
		if _, _, _, got := Outvoted(c.log, c.now, known); got != c.waits {
			t.Errorf("history %d: waits %v, want %v", i, got, c.waits)
		}
	}
	address, count, of, _ := Outvoted([]string{haddad, yoga, yoga}, haddad, known)
	if address != yoga || count != 2 || of != 3 {
		t.Errorf("%s %d of %d", address, count, of)
	}
}
