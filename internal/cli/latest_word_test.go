package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// latestWord is a parent that keeps two names in the keychain, one that says it is secret and one that
// does not, and a child that writes its own values for both.
const latestWord = `contexts:
  client:
    env:
      DATABASE_URL: postgres://${LOGIN}:${DB_PASSWORD}@db.example/app
      OTHER_URL: app:${secrets.DB_PASSWORD}@${env.HOST}
      HOST: db.example
    secrets:
      DB_PASSWORD: client/DB_PASSWORD
      LOGIN: client/LOGIN
  laptop:
    extends: client
    env: {DB_PASSWORD: zz-laptop-pass, LOGIN: zz-laptop-login}
  restored:
    extends: laptop
    secrets:
      DB_PASSWORD: client/DB_PASSWORD
`

func latestWorld(t *testing.T) *hereWorld {
	t.Helper()
	w := newHereWorld(t)
	cfg, err := config.Parse(w.a.cfg.Path, []byte(latestWord))
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	w.a.nameParts()
	w.a.world.Secrets = func() (plugins.SecretStore, error) {
		return memorySecrets{"client/DB_PASSWORD": "zz-kept-pass", "client/LOGIN": "zz-kept-login"}, nil
	}
	// The terminal's own variable of the same name is not what a reference in the context means.
	w.env["DB_PASSWORD"], w.env["LOGIN"] = "zz-shell-pass", "zz-shell-login"
	return w
}

func TestTheNearestAndLatestWordWins(t *testing.T) {
	for name, tt := range map[string]struct {
		frame           terminal.Frame
		password, login string
	}{
		"a child's plain value over its parent's secret": {terminal.Frame{Context: "laptop"}, "zz-laptop-pass", "zz-laptop-login"},
		"a value set here over a secret":                 {terminal.Frame{Context: "client", Set: map[string]string{"env.DB_PASSWORD": "zz-typed-pass", "env.LOGIN": "zz-typed-login"}}, "zz-typed-pass", "zz-typed-login"},
		"a grandchild's secret over a plain value":       {terminal.Frame{Context: "restored"}, "zz-kept-pass", "zz-laptop-login"},
	} {
		t.Run(name, func(t *testing.T) {
			w := latestWorld(t)
			p, err := w.a.planHere(tt.frame)
			if err != nil {
				t.Fatal(err)
			}
			got, secret := map[string]string{}, map[string]bool{}
			for _, v := range p.vars() {
				if v.Value != nil {
					got[v.Name], secret[v.Name] = *v.Value, v.Secret
				}
			}
			for variable, want := range map[string]string{
				"DB_PASSWORD":  tt.password,
				"LOGIN":        tt.login,
				"DATABASE_URL": "postgres://" + tt.login + ":" + tt.password + "@db.example/app",
				"OTHER_URL":    "app:" + tt.password + "@db.example",
			} {
				if got[variable] != want {
					t.Errorf("%s = %q, want %q", variable, got[variable], want)
				}
				// What took a keychain value's place is as hidden as that value was, whatever its name.
				if !secret[variable] {
					t.Errorf("%s is not secret", variable)
				}
			}
			for key := range p.settings {
				if said := p.shown(key); strings.Contains(said, "zz-") {
					t.Errorf("%s is shown: %q", key, said)
				}
				if said := w.a.shown(p.raw, key); strings.Contains(said, "zz-") {
					t.Errorf("%s as written is shown: %q", key, said)
				}
			}
		})
	}
}

// A lane that is broken is the fault of the context it was taken from, not of the one the terminal is in.
func TestABrokenLaneIsBlamedOnTheContextItCameFrom(t *testing.T) {
	const yaml = `contexts:
  stg:
    env: {PENV: stg}
  missing:
    env:
      URL: app:${NOWHERE}@db.example
  unkept:
    secrets:
      DB_PASSWORD: unkept/DB_PASSWORD
  nokey:
    git:
      ssh_key: ~/.ssh/not-here
`
	for from, lane := range map[string]string{"missing": "variables", "unkept": "variables", "nokey": "git"} {
		t.Run(from, func(t *testing.T) {
			w := newHereWorld(t)
			cfg, err := config.Parse(w.a.cfg.Path, []byte(yaml))
			if err != nil {
				t.Fatal(err)
			}
			w.a.cfg = cfg
			w.a.world.Secrets = func() (plugins.SecretStore, error) { return memorySecrets{}, nil }
			theirs, err := w.a.theirs(from)
			if err != nil {
				t.Fatal(err)
			}
			next := terminal.Frame{Context: "stg"}.WithLane(lane, theirs, w.a.savedSettings("stg"), from)
			_, err = w.a.planHere(next)
			if err == nil || !strings.HasPrefix(err.Error(), from+": ") {
				t.Errorf("got %v, want it blamed on %s", err, from)
			}
		})
	}
}

// A child that already writes its own value over a parent's secret can have it edited in the form. It
// stays the child's, stays hidden, and the parent's references still read it.
func TestTheFormEditsAPlainValueThatTookASecretsPlace(t *testing.T) {
	w := latestWorld(t)
	if err := os.WriteFile(w.a.cfg.Path, []byte(latestWord), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &editData{original: "laptop", a: w.a}
	if err := d.Save(ui.EditDraft{Name: "laptop", Changes: map[string]string{"env.LOGIN": "zz-edited-login"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(w.a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	p, err := w.a.planHere(terminal.Frame{Context: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.settings["env.DATABASE_URL"]; got != "postgres://zz-edited-login:zz-laptop-pass@db.example/app" {
		t.Errorf("DATABASE_URL = %q", got)
	}
	if p.shown("env.LOGIN") != mask {
		t.Errorf("LOGIN is shown")
	}
}

// A file that says otherwise than a child's own value is sent to the keychain, not to the config, where
// the parent keeps that name.
func TestImportNeverSendsAKeptNameToTheFile(t *testing.T) {
	const yaml = `contexts:
  client:
    secrets:
      LOGIN: client/LOGIN
  laptop:
    extends: client
    env: {LOGIN: ada}
`
	a, out, file := importFixture(t, yaml, "LOGIN=grace\n", memorySecrets{"client/LOGIN": "kept"})
	if err := a.importEnv(file, "laptop"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "coswitch secret set LOGIN -c laptop\n") || strings.Contains(out.String(), "coswitch edit") {
		t.Errorf("sent to the file:\n%s", out)
	}
}
