package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHereNumbersAgreeWhenTwoTerminalsOpenDuringAConfigEdit(t *testing.T) {
	first := newHereWorld(t).a
	changed := *first.cfg
	changed.Order = slices.Clone(first.cfg.Order)
	slices.Reverse(changed.Order)
	second := &app{cfg: &changed, world: first.world}

	type result struct {
		numbers map[string]int
		err     error
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for _, a := range []*app{first, second} {
		go func() {
			<-start
			numbers, _, err := a.hereNumbers()
			done <- result{numbers, err}
		}()
	}
	close(start)
	x, y := <-done, <-done
	if x.err != nil || y.err != nil {
		t.Fatalf("opening Here: %v, %v", x.err, y.err)
	}
	if len(x.numbers) != len(first.cfg.Order) || !maps.Equal(x.numbers, y.numbers) {
		t.Fatalf("two terminals got different numbers: %v and %v", x.numbers, y.numbers)
	}
}

func TestHereKeepsFindAvailableWhenNumbersCannotBeSaved(t *testing.T) {
	a := newHereWorld(t).a
	if err := os.MkdirAll(a.world.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.world.StateDir, "here-numbers"), []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, all, unavailable := (&hereData{a: a}).Contexts()
	if !unavailable || len(all) != len(a.cfg.Order) {
		t.Fatalf("unable to save numbers: unavailable = %t, find = %v", unavailable, all)
	}
	for _, c := range all {
		if c.Number != 0 {
			t.Errorf("%s got an unsaved number: %d", c.Name, c.Number)
		}
	}
}

// numbered opens the numbers over these contexts, in this order, in the same file.
func numbered(t *testing.T, a *app, names ...string) (map[string]int, map[int]string) {
	t.Helper()
	a.cfg.Order = names
	numbers, was, err := a.hereNumbers()
	if err != nil {
		t.Fatal(err)
	}
	return numbers, was
}

func used(t *testing.T, a *app, names ...string) {
	t.Helper()
	var history strings.Builder
	for _, name := range names {
		fmt.Fprintf(&history, `{"command":"use","context":%q}`+"\n", name)
	}
	if err := os.MkdirAll(a.world.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.historyPath(), []byte(history.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWithMoreContextsThanKeysTheNumbersGoToTheOnesUsedMost(t *testing.T) {
	a := newHereWorld(t).a
	all := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	used(t, a, "h", "h", "h", "g", "g", "c")
	numbers, _ := numbered(t, a, all...)
	if want := map[string]int{"h": 1, "g": 2, "c": 3}; !maps.Equal(numbers, want) {
		t.Fatalf("numbers = %v, want %v: the most used first, and none for one never used", numbers, want)
	}
	// Habits change and the numbers stay: only a key no context has is given out.
	used(t, a, "b", "b", "b", "b", "a", "h")
	numbers, _ = numbered(t, a, all...)
	if want := map[string]int{"h": 1, "g": 2, "c": 3, "b": 4, "a": 5}; !maps.Equal(numbers, want) {
		t.Fatalf("numbers = %v, want %v", numbers, want)
	}
}

func TestTheNumberOfAContextThatIsGoneRemembersItUntilThePersonHasBeenTold(t *testing.T) {
	a := newHereWorld(t).a
	numbered(t, a, "bikes", "bakery", "estuary")

	// Adding one gives it the next key, and moves none.
	numbers, was := numbered(t, a, "allotment", "bikes", "bakery", "estuary")
	if want := map[string]int{"bikes": 1, "bakery": 2, "estuary": 3, "allotment": 4}; !maps.Equal(numbers, want) || len(was) != 0 {
		t.Fatalf("after adding one: %v, was %v", numbers, was)
	}
	// Renamed by hand: the key goes with the new name, and says who had it.
	for range 2 {
		numbers, was = numbered(t, a, "allotment", "bike-shop", "bakery", "estuary")
		if numbers["bike-shop"] != 1 || was[1] != "bikes" {
			t.Fatalf("after a rename: %v, was %v", numbers, was)
		}
	}
	// Renamed again before anyone pressed it: the name the person knows is still the one said.
	if numbers, was = numbered(t, a, "allotment", "cycles", "bakery", "estuary"); numbers["cycles"] != 1 || was[1] != "bikes" {
		t.Fatalf("after two renames: %v, was %v", numbers, was)
	}
	if err := a.keepHereNumber(1); err != nil {
		t.Fatal(err)
	}
	if numbers, was = numbered(t, a, "allotment", "cycles", "bakery", "estuary"); numbers["cycles"] != 1 || len(was) != 0 {
		t.Fatalf("after being told: %v, was %v", numbers, was)
	}
	// A context that was away and came back before its key was needed has it as before.
	numbered(t, a, "allotment", "cycles", "estuary")
	if numbers, was = numbered(t, a, "allotment", "cycles", "bakery", "estuary"); numbers["bakery"] != 2 || len(was) != 0 {
		t.Fatalf("after coming back: %v, was %v", numbers, was)
	}
}

func TestHereLeavesANumbersFileItCannotReadAndSaysWhichItIs(t *testing.T) {
	a := newHereWorld(t).a
	numbered(t, a, "bikes")
	files, err := filepath.Glob(filepath.Join(a.world.StateDir, "here-numbers", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("numbers files: %v, %v", files, err)
	}
	if err := os.WriteFile(files[0], []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = a.hereNumbers()
	if err == nil || !strings.Contains(err.Error(), "here-numbers") || !strings.Contains(err.Error(), "delete it") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(files[0]); string(b) != "not json" {
		t.Errorf("the file was rewritten: %q", b)
	}
}
