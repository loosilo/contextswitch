package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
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

// Taken for no git, a git that hangs would let a context be saved without the address it was to keep.
func TestNewSaysWhenGitNeverAnswers(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	defer func(limit time.Duration) { newGitLimit = limit }(newGitLimit)
	newGitLimit = 100 * time.Millisecond
	a := &app{state: &terminal.State{}, lookup: os.LookupEnv}
	_, err := a.readNewGit(t.Context(), dir)
	if err == nil || !strings.Contains(err.Error(), "did not answer") || !strings.Contains(err.Error(), "nothing was saved") {
		t.Fatalf("want to be told git did not answer, got %v", err)
	}
}

func TestOwnPath(t *testing.T) {
	for _, c := range []struct {
		written, form string
		quoted, ok    bool
	}{
		{written: "./bin:$PATH", form: "./bin:${PATH}", ok: true},
		{written: "${HOME}/tools:${PATH}", form: "${HOME}/tools:${PATH}", ok: true},
		{written: "$PATH:/opt/tool/bin", form: "${PATH}:/opt/tool/bin", ok: true},
		{written: "/opt/tool/bin"},           // no terminal's own: ls and coswitch would be gone
		{written: "$HOME/bin"},               // the same
		{written: "$TOOLBOX/bin:$PATH"},      // nothing fills TOOLBOX
		{written: "${PATH:+$PATH:}/opt/bin"}, // nor a shell's own forms
		{written: "$(brew --prefix)/bin:$PATH"},
		{written: "./bin:$PATH", quoted: true}, // single quotes: the $ is text
	} {
		form, ok := ownPath(c.written, c.quoted)
		if ok != c.ok || ok && form != c.form {
			t.Errorf("ownPath(%q, %v) = %q, %v; want %q, %v", c.written, c.quoted, form, ok, c.form, c.ok)
		}
	}
}
