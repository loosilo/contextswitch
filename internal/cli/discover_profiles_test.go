package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

const duplicateRolesConfig = `[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-1

# BEGIN coswitch
# Written by ` + "`coswitch discover`" + `, which replaces this block each time it runs.

[profile acme-payments-production/Admin]
# account: acme-payments-production
sso_session = acme
sso_account_id = 111111111111
sso_role_name = Admin
region = eu-west-1

[profile acme-payments-production/ReadOnly]
# account: acme-payments-production
sso_session = acme
sso_account_id = 111111111111
sso_role_name = ReadOnly
region = eu-west-1
# END coswitch

# Keep my profile as I wrote it.
[profile break-glass]
sso_session=acme
sso_account_id=111111111111
sso_role_name=Admin

[profile audit]
sso_session=acme
sso_account_id=111111111111
sso_role_name=ReadOnly
`

const sharedAdmin = "acme-payments-production/Admin"
const unusedReadOnly = "acme-payments-production/ReadOnly"

var duplicateRoles = []aws.Account{{ID: "111111111111", Name: "acme-payments-production", Roles: []string{"Admin", "ReadOnly"}}}

func writeDiscoverFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverKeepsProfilesByNameEvenWhenAnotherProfileCoversTheRole(t *testing.T) {
	for name, settings := range map[string]string{
		"direct": "  checkout: {aws: {profile: " + sharedAdmin + "}}\n",
		// The parent expands to base/Admin. Only the child resolves to sharedAdmin.
		"inherited": "  base: {aws: {profile: '${context}/Admin'}}\n  acme-payments-production: {extends: base}\n",
		"handwritten": "  # My own spelling and comment\n  'Payday check':\n" +
			"    env: {AWS_PROFILE: " + sharedAdmin + "} # use it for the audit\n",
		"second file":    "",
		"source profile": "",
		"terminal":       "",
	} {
		t.Run(name, func(t *testing.T) {
			raw := duplicateRolesConfig
			if name == "source profile" {
				raw += "\n[profile ledger-audit]\nrole_arn = arn:aws:iam::111111111111:role/Audit\nsource_profile = " + sharedAdmin + "\n"
			}
			home, cfg := awsConfig(t, raw)
			var out bytes.Buffer
			a := emptyApp(t, &out, home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Dir(a.world.ConfDir))
			contents := "contexts:\n" + settings + "discover:\n  offered: {'111111111111': [Admin, ReadOnly]}\n"
			path := a.cfg.Path
			if name == "second file" {
				// The init-selected config can live outside coswitch's config directory.
				selected := filepath.Join(home, "work", "config.yaml")
				writeDiscoverFixture(t, selected, "contexts: {parent: {aws: {profile: "+sharedAdmin+"}}, child: {extends: parent}}\n")
				if err := os.MkdirAll(a.world.ConfDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(selected, path); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(home, "side.yaml")
				t.Setenv("COSWITCH_CONFIG", path)
			}
			writeDiscoverFixture(t, path, contents)
			var err error
			a.cfg, err = config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if name == "terminal" {
				a.lookup = func(key string) (string, bool) { return sharedAdmin, key == "AWS_PROFILE" }
			}
			for _, asked := range []bool{false, true} {
				d := discovered(t, a, cfg, "acme", duplicateRoles)
				create, remove := a.contextsFor(d, a.pairs(d), "", asked)
				p, err := a.planWrites(d, create, remove)
				if err != nil {
					t.Fatal(err)
				}
				a.printPlan(d, p, false, "")
				if !slices.Equal(names(p.block), []string{sharedAdmin}) || !slices.Equal(p.removed, []string{unusedReadOnly}) {
					t.Fatalf("asked=%v, kept %v, removed %v:\n%s", asked, names(p.block), p.removed, &out)
				}
				if strings.Contains(out.String(), sharedAdmin+"  no context uses it") {
					t.Fatal(out.String())
				}
			}
			d := discovered(t, a, cfg, "acme", duplicateRoles)
			p, err := a.planWrites(d, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.writePlan(p, d); err != nil {
				t.Fatal(err)
			}
			cfg, err = aws.Load(home)
			if err != nil {
				t.Fatal(err)
			}
			if _, after, ok := strings.Cut(string(cfg.Raw()), "# END coswitch\n"); !ok || !strings.HasSuffix(raw, after) {
				t.Fatalf("lines after coswitch's block changed:\n%s", cfg.Raw())
			}
			p, err = a.planWrites(discovered(t, a, cfg, "acme", duplicateRoles), nil, nil)
			if err != nil || p.changesFiles() {
				t.Fatalf("repeat discover: %+v, %v", p, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != contents {
				t.Fatalf("contexts changed: %q, %v", data, err)
			}
		})
	}
}

func TestDiscoverRestoresTheManagedProfileAContextStillNames(t *testing.T) {
	home, cfg := awsConfig(t, duplicateRolesConfig)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	addContext(a, "checkout", config.Settings{"aws.profile": sharedAdmin}, "")
	a.cfg.Offered = map[string][]string{"111111111111": {"Admin", "ReadOnly"}}
	raw, err := cfg.WithBlock(nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if _, err := a.saveBackup([]write{{cfg.Path, raw}}, at); err != nil {
		t.Fatal(err)
	}
	damaged := filepath.Join(a.backups(), "discover-"+at.Add(time.Second).Format("20060102-150405"), "backup.json")
	writeDiscoverFixture(t, damaged, "{")
	writeDiscoverFixture(t, cfg.Path, string(raw))
	cfg, err = aws.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	d := discovered(t, a, cfg, "acme", duplicateRoles)
	if err := a.restoreProfiles(d, []*config.Config{a.cfg}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "skipping discover backup") || !strings.Contains(out.String(), a.short(damaged)) {
		t.Fatalf("no warning for the damaged backup: %s", &out)
	}
	p, err := a.planWrites(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.added, []string{sharedAdmin}) {
		t.Fatalf("profiles to restore = %v, want %s", p.added, sharedAdmin)
	}
	if _, err := a.writePlan(p, d); err != nil {
		t.Fatal(err)
	}
	if cfg, err := aws.Load(home); err != nil || cfg.Profiles[sharedAdmin] == nil || cfg.Profiles[unusedReadOnly] != nil {
		t.Fatalf("reloaded config = %v, %v", cfg, err)
	}
}

func TestUndoDiscoverSaysHowToClearAnActiveProfile(t *testing.T) {
	home, cfg := awsConfig(t, duplicateRolesConfig)
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(a.world.ConfDir))
	before, err := cfg.WithBlock(nil)
	if err != nil {
		t.Fatal(err)
	}
	writeDiscoverFixture(t, cfg.Path, string(before))
	if _, err := a.saveBackup([]write{{cfg.Path, cfg.Raw()}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	writeDiscoverFixture(t, cfg.Path, duplicateRolesConfig)
	a.lookup = func(key string) (string, bool) {
		if key == "AWS_PROFILE" {
			return sharedAdmin, true
		}
		return "", false
	}
	a.state = &terminal.State{Base: map[string]*string{"AWS_PROFILE": nil}}
	err = a.undoDiscover()
	if err == nil || !strings.Contains(err.Error(), sharedAdmin) ||
		!strings.Contains(err.Error(), "run `coswitch off`, then `coswitch discover --undo`") {
		t.Fatalf("expected a repair for an active profile, got %v\n%s", err, &out)
	}
	if raw, err := os.ReadFile(cfg.Path); err != nil || string(raw) != duplicateRolesConfig {
		t.Fatalf("AWS config changed after refusal: %s (%v)", raw, err)
	}
}

func TestUndoDiscoverKeepsProfilesInContextsSavedSinceDiscover(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("saved=%v", changed), func(t *testing.T) {
			home, cfg := awsConfig(t, duplicateRolesConfig)
			var out bytes.Buffer
			a := emptyApp(t, &out, home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Dir(a.world.ConfDir))
			before, err := cfg.WithBlock(nil)
			if err != nil {
				t.Fatal(err)
			}
			writeDiscoverFixture(t, cfg.Path, string(before))
			discovered := "contexts:\n  production: {aws: {profile: " + sharedAdmin + "}}\n"
			writes := []write{{cfg.Path, cfg.Raw()}, {a.cfg.Path, []byte(discovered)}}
			if _, err := a.saveBackup(writes, time.Now()); err != nil {
				t.Fatal(err)
			}
			writeDiscoverFixture(t, cfg.Path, duplicateRolesConfig)
			if changed {
				discovered += "  saved-by-me: {extends: production}\n"
			}
			writeDiscoverFixture(t, a.cfg.Path, discovered)
			a.cfg, err = config.Load(a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			err = a.undoDiscover()
			want := string(before)
			if changed {
				want = duplicateRolesConfig
				if err == nil || !strings.Contains(fmt.Sprint(err)+out.String(), "saved-by-me") {
					t.Errorf("undo did not name the saved context: %v\n%s", err, &out)
				}
			} else if err != nil {
				t.Fatalf("undo with no later edits: %v\n%s", err, &out)
			}
			if raw, err := os.ReadFile(cfg.Path); err != nil || string(raw) != want {
				t.Fatalf("unexpected AWS config after undo: %s (%v)", raw, err)
			}
		})
	}
}
