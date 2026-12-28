package cli

import (
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/loosilo/contextswitch/internal/config"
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

// The address comes from a repository's log, so a ${ in it is text, not one of coswitch's references.
func TestNewWritesAGitAddressAsItIs(t *testing.T) {
	a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
	const address = "${HOME}@bakery.example"
	im, err := a.prepareNew(a.cfg, newDraft{name: "bakery", folder: "~/bakery", email: address})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := config.Expand(im.a.cfg.Contexts["bakery"].Settings, "bakery", a.reg.Resolve, func(string) (string, bool) { return "filled", true })
	if err != nil || settings["git.email"] != address {
		t.Fatalf("git.email = %q, %v; want %q", settings["git.email"], err, address)
	}
}

// newInterruptedStore takes a ctrl-c as the first value goes in.
type newInterruptedStore struct{ memorySecrets }

func (s newInterruptedStore) Set(item, value string) error {
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, os.Interrupt)
	defer signal.Stop(caught)
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		return err
	}
	<-caught
	return s.memorySecrets.Set(item, value)
}

func TestNewLeavesNothingWhenStoppedWhileSaving(t *testing.T) {
	const original = "contexts: {}\n"
	store := newInterruptedStore{memorySecrets{}}
	a, _, _ := importFixture(t, original, "", store.memorySecrets)
	a.openSecrets = func() (secret.Store, error) { return store, nil }
	im, err := a.prepareNew(a.cfg, newDraft{name: "bakery", folder: "~/bakery", dotenv: map[string]string{"DB_PASSWORD": "first-fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := im.saveNew(a.holdRevision()); err == nil || err.Error() != "stopped; nothing was saved" {
		t.Fatalf("got %v", err)
	}
	if len(store.memorySecrets) != 0 || fileText(t, a.cfg.Path) != original {
		t.Fatalf("left %d keychain items and %q", len(store.memorySecrets), fileText(t, a.cfg.Path))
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

// A line made with other lines of .env is written in the file like any other value that is no secret.
func TestNewWritesTheLinesOfEnvThatUseEachOther(t *testing.T) {
	a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
	a.lookup = func(name string) (string, bool) { return "jo", name == "USER" }
	d := newDraft{name: "bakery", folder: "~/bakery", dotenv: map[string]string{
		"APP_MODE": "staging", "SHOP": "${APP_MODE}-shop", "DB_HOST": "db.example", "SHOP_URL": "http://$DB_HOST/shop",
		"SHOP_DIR": "$HOME/shop", "OWNER": "$USER-shop", "AGAIN": "$SHOP", "SITE_PASSWORD": "fake$DB_HOST",
	}}
	im, err := a.prepareNew(a.cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	settings := im.a.cfg.Contexts["bakery"].Settings
	for name, want := range map[string]string{
		"SHOP": "${env.APP_MODE}-shop", "SHOP_URL": "http://${env.DB_HOST}/shop", "SHOP_DIR": "${HOME}/shop", "OWNER": "${USER}-shop", "AGAIN": "${env.SHOP}",
	} {
		if got := settings["env."+name]; got != want {
			t.Errorf("env.%s = %q, want %q", name, got, want)
		}
	}
	// A password may hold a $, so one is kept as it is written.
	if len(im.values) != 1 || im.values[0].name != "SITE_PASSWORD" || im.values[0].value != "fake$DB_HOST" {
		t.Errorf("for the keychain: %v", im.values)
	}
}

// Without a keychain only what needs one is left out, and .env keeps the rest.
func TestNewNamesWhatNeedsAKeychain(t *testing.T) {
	a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
	a.openSecrets = func() (secret.Store, error) { return nil, errors.New("A default keychain could not be found.") }
	d := newDraft{name: "bakery", folder: "~/bakery", dotenv: map[string]string{
		"APP_MODE": "staging", "DB_PASSWORD": "fake-cider-secret",
		"DATABASE_URL": "postgres://app:${DB_PASSWORD}@db.example/app", "COPY": "$DATABASE_URL",
	}}
	told := map[string]bool{}
	notes, need, err := a.unfinished(d, told)
	if err != nil {
		t.Fatal(err)
	}
	const names = "COPY, DATABASE_URL, DB_PASSWORD"
	if got := strings.Join(need, ", "); got != names {
		t.Fatalf("need %q", got)
	}
	said := strings.Join(notes, "\n")
	if !strings.Contains(said, names+" need a keychain") || strings.Contains(said, "could not be found") || strings.Contains(said, "fake-cider") {
		t.Errorf("said %q", said)
	}
	again, _, err := a.unfinished(d, told)
	if err != nil || len(again) != 1 || again[0] != "Press Enter to go on without "+names+"." {
		t.Errorf("the second time: %q, %v", again, err)
	}
	notes, need, err = a.unfinished(d.leaving(need), told)
	if err != nil || len(notes)+len(need) != 0 {
		t.Errorf("without them: %q, %q, %v", notes, need, err)
	}
	if len(d.dotenv) != 4 {
		t.Errorf("leaving changed the draft it was made from: %v", d.dotenv)
	}
}

// A $ in what may be a secret may be part of it: no note names what follows one.
func TestNewNamesNothingInsideAPossibleSecret(t *testing.T) {
	for _, line := range [][2]string{
		{"DB_PASSWORD", "Zq9vK${FRAG9}x"},
		{"DB_PASSWORD", "Zq9vK$FRAG9"},
		{"API_TOKEN", "pa$FRAG9"},
		{"DB_URL", "postgres://app:${FRAG9}@db.example/app"},
		{"DB_URL", "postgres://app:Zq9v$FRAG9@db.example/app"},
		{"SIGNING", "Qx7pLm2R$FRAG9"},
		{"SIGNING", "Qx7pLm2R${FRAG9}"},
		{"API_TOKEN", "Qx7p${FRAG9}"},
		{"DB_PASSWORD", "${FRAG9}"},
		{"SETTING", "$REVIEWFRAG9123456789TOKEN"},
		{"STORE", "postgres://app:Zq9v${FRAG9}@db.example/app"},
		{"STORE", "https://db.example/q?token=Zq9v${FRAG9}"},
	} {
		a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
		d := newDraft{name: "bakery", folder: "~/bakery", dotenv: map[string]string{
			line[0]: line[1], "NOTES": "$HOME/notes/${WHO}", // a folder is written in the file, and its names said
		}}
		notes, _, err := a.unfinished(d, map[string]bool{})
		if err != nil {
			t.Fatal(err)
		}
		said := strings.Join(notes, "\n")
		if strings.Contains(said, "FRAG9") || !strings.Contains(said, "WHO") {
			t.Errorf("%s=%s: said %q", line[0], line[1], said)
		}
	}
}

// PATH is written in the file as plain text: an addition that reads like a secret is left out, and no
// note quotes it.
func TestNewLeavesOutAPathThatReadsLikeASecret(t *testing.T) {
	const added = "/opt/kJ8sQ2mN7xR4vL9pT3wZ6bY1/bin:$PATH"
	for _, d := range []newDraft{
		{dotenv: map[string]string{"PATH": added}},
		{typed: map[string]newVariable{"PATH": {value: added}}},
	} {
		d.name, d.folder = "bakery", "~/bakery"
		a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
		notes, _, err := a.unfinished(d, map[string]bool{})
		if err != nil {
			t.Fatal(err)
		}
		if said := strings.Join(notes, "\n"); strings.Contains(said, "kJ8sQ") || d.dotenv != nil && !strings.Contains(said, "PATH is left out") {
			t.Errorf("said %q", said)
		}
		im, err := a.prepareNew(a.cfg, d)
		if err != nil {
			t.Fatal(err)
		}
		if path, ok := im.a.cfg.Contexts["bakery"].Settings["env.PATH"]; ok {
			t.Errorf("wrote env.PATH: %s", path)
		}
	}
}
