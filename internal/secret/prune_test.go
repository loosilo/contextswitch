package secret

import (
	"errors"
	"reflect"
	"testing"
)

type pruneStore struct {
	Store
	items              map[string]string
	listErr, deleteErr error
}

func (s *pruneStore) Items() ([]string, error) {
	var items []string
	for item := range s.items {
		items = append(items, item)
	}
	return items, s.listErr
}
func (s *pruneStore) Delete(item string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.items, item)
	return nil
}
func (*pruneStore) Where() string { return "test store" }

func TestPruneKeepsReferencesAndIsRepeatable(t *testing.T) {
	s := &pruneStore{items: map[string]string{"violet/MESSAGE": "invented", "iris/MESSAGE": "invented"}}
	removed, err := Prune(s, map[string]bool{"iris/MESSAGE": true}, approvePrune)
	if err != nil || !reflect.DeepEqual(removed, []string{"violet/MESSAGE"}) {
		t.Fatalf("prune = %v, %v", removed, err)
	}
	if _, ok := s.items["iris/MESSAGE"]; !ok {
		t.Fatal("referenced secret deleted")
	}
	removed, err = Prune(s, map[string]bool{"iris/MESSAGE": true}, approvePrune)
	if err != nil || len(removed) != 0 {
		t.Fatalf("second prune = %v, %v", removed, err)
	}
}
func TestPruneKeepsItemsWhenListingOrDeletingFails(t *testing.T) {
	for _, listFails := range []bool{false, true} {
		s := &pruneStore{items: map[string]string{"violet/MESSAGE": "invented"}}
		denied := errors.New("permission denied")
		if listFails {
			s.listErr = denied
		} else {
			s.deleteErr = denied
		}
		removed, err := Prune(s, nil, approvePrune)
		if !errors.Is(err, denied) || len(removed) != 0 || len(s.items) != 1 {
			t.Fatalf("prune = %v, %v; items = %v", removed, err, s.items)
		}
	}
}

func TestSecretToolListsAttributesFromStderrAndDiscardsValues(t *testing.T) {
	commandFixture(t, "secret-tool", `printf 'secret = invented-value\n'
printf 'attribute.service = coswitch\nattribute.item = iris/MESSAGE\n' >&2`)
	items, err := (secretTool{}).Items()
	if err != nil || !reflect.DeepEqual(items, []string{"iris/MESSAGE"}) {
		t.Fatalf("items = %v, %v", items, err)
	}
}

func TestSecretToolKeepsSpacesInItemNames(t *testing.T) {
	commandFixture(t, "secret-tool", `printf 'attribute.service = coswitch\nattribute.item = iris/MESSAGE \n' >&2`)
	items, err := (secretTool{}).Items()
	if err != nil || !reflect.DeepEqual(items, []string{"iris/MESSAGE "}) {
		t.Fatalf("items = %q, %v", items, err)
	}
}

func TestSecretToolRefusesAmbiguousMetadata(t *testing.T) {
	commandFixture(t, "secret-tool", `printf 'attribute.item = iris/MESSAGE\nsecond line\n' >&2`)
	if _, err := (secretTool{}).Items(); err == nil {
		t.Fatal("accepted ambiguous metadata")
	}
}

func TestKeychainListsOnlyCoswitchGenericItems(t *testing.T) {
	commandFixture(t, "security", `cat <<'DUMP'
class: "genp"
attributes:
    "acct"<blob>="foreign/MESSAGE"
    "svce"<blob>="another-service"
class: "genp"
attributes:
    "acct"<blob>=0x697269732F4D455353414745 "iris/MESSAGE"
    "svce"<blob>="coswitch"
class: "inet"
attributes:
    "acct"<blob>="foreign/OTHER"
    "svce"<blob>="coswitch"
DUMP`)
	items, err := (&keychain{}).Items()
	if err != nil || !reflect.DeepEqual(items, []string{"iris/MESSAGE"}) {
		t.Fatalf("items = %v, %v", items, err)
	}
}

func TestKeychainRefusesUnnamedCoswitchItem(t *testing.T) {
	commandFixture(t, "security", `printf 'class: "genp"\n    "svce"<blob>="coswitch"\n    "acct"<blob>=<NULL>\n'`)
	if _, err := (&keychain{}).Items(); err == nil {
		t.Fatal("accepted unnamed item")
	}
}

func approvePrune([]string) (bool, error) { return true, nil }

func TestPruneKeepsItemsWithoutApproval(t *testing.T) {
	for _, approval := range []func([]string) (bool, error){nil, func([]string) (bool, error) { return false, nil }, func([]string) (bool, error) { return false, errors.New("cancelled") }} {
		s := &pruneStore{items: map[string]string{"violet/MESSAGE": "invented"}}
		removed, _ := Prune(s, nil, approval)
		if len(removed) != 0 || len(s.items) != 1 {
			t.Fatalf("unapproved deletion: %v, %v", removed, s.items)
		}
	}
}

func TestPruneDeletesOnlyTheItemsShownForApproval(t *testing.T) {
	s := &pruneStore{items: map[string]string{"violet/MESSAGE": "invented", "iris/MESSAGE": "invented"}}
	removed, err := Prune(s, map[string]bool{"iris/MESSAGE": true}, func(items []string) (bool, error) {
		if !reflect.DeepEqual(items, []string{"violet/MESSAGE"}) {
			t.Fatalf("preview = %v", items)
		}
		s.items["aster/MESSAGE"] = "invented-later"
		items[0] = "iris/MESSAGE"
		return true, nil
	})
	if err != nil || !reflect.DeepEqual(removed, []string{"violet/MESSAGE"}) || len(s.items) != 2 {
		t.Fatalf("prune = %v, %v; remaining = %v", removed, err, s.items)
	}
}
