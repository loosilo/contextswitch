package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/secret"
)

type newRefusedStore struct{ memorySecrets }

func (s newRefusedStore) Set(item, value string) error {
	if err := s.memorySecrets.Set(item, value); err != nil {
		return err
	}
	if strings.Contains(item, "/SECOND_PASSWORD/") {
		return errors.New("write refused: " + value)
	}
	return nil
}

func TestNewRollsBackARefusedKeychainWrite(t *testing.T) {
	t.Setenv("COSWITCH_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	const original = "# keep this\ncontexts:\n  pantry:\n    APP_MODE: test\n"
	store := newRefusedStore{memorySecrets{"pantry/PASSWORD": "earlier-fixture"}}
	a, out, _ := importFixture(t, original, "", store.memorySecrets)
	a.openSecrets = func() (secret.Store, error) { return store, nil }
	im, err := a.prepareNew(a.cfg, newDraft{
		name: "bakery", folder: "~/bakery",
		dotenv: map[string]string{"FIRST_PASSWORD": "first-fixture", "SECOND_PASSWORD": "second-fixture"},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = im.saveNew(a.holdRevision())
	if err == nil || !strings.Contains(err.Error(), "SECOND_PASSWORD") || strings.Contains(err.Error()+out.String(), "second-fixture") {
		t.Fatalf("want a masked error for the refused value, got %v and %q", err, out)
	}
	if len(store.memorySecrets) != 1 || store.memorySecrets["pantry/PASSWORD"] != "earlier-fixture" {
		t.Fatal("the keychain lost an existing item or acquired an unsaved item")
	}
	if got := fileText(t, a.cfg.Path); got != original {
		t.Fatalf("contexts file changed:\n%s", got)
	}
}
