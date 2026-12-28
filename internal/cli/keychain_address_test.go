package cli

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

const floristAddress = "postgres://app:${DB_PASS}@db.florist.example/shop"
const shownFlorist = "postgres://app:" + mask + "@db.florist.example/shop"

func TestKeychainAddressShowsOnlyItsPublicParts(t *testing.T) {
	w := newHereWorld(t)
	ctx := w.a.cfg.Contexts["docs"]
	ctx.Settings = config.Settings{"secrets.DB_PASS": "florist/DB_PASS"}
	frame := terminal.Frame{Context: "docs"}
	rawSecret := "zz-head@fake.example/path:zz-middle?x=zz-query#zz-fragment${zz-tail}https://secret.example/private"
	for _, password := range []string{rawSecret, url.PathEscape(rawSecret), "${NOT_A_REFERENCE}", "https://zz-user:zz-pass@zz-host.example/path", ""} {
		w.a.world.Secrets = func() (plugins.SecretStore, error) {
			return templateStore{"florist/DB_PASS": password}, nil
		}
		for _, tc := range []struct{ name, value, want string }{
			{"DATABASE_URL", floristAddress, shownFlorist},
			{"DATABASE_URL", "postgres://app:${env.PASS_PART}@db.florist.example/shop", shownFlorist},
			{"DATABASE_URL", "${env.ADDRESS}", shownFlorist},
			// A secret that stands alone between the marks of an address has its own dots.
			{"DATABASE_URL", "postgres://${DB_PASS}:ordinary@db.florist.example/shop", "postgres://" + mask + ":" + mask + "@db.florist.example/shop"},
			{"DATABASE_URL", "postgres://app:ordinary@${DB_PASS}/shop", "postgres://app:" + mask + "@" + mask + "/shop"},
			{"DATABASE_URL", "postgres://app:ordinary@db.florist.example/${DB_PASS}", "postgres://app:" + mask + "@db.florist.example/" + mask},
			{"DATABASE_URL", "postgres://app:ordinary@db.florist.example/shop?q=${DB_PASS}", "postgres://app:" + mask + "@db.florist.example/shop?q=" + mask},
			{"DATABASE_URL", "postgres://app:ordinary@db.florist.example/shop?token=${DB_PASS}", "postgres://app:" + mask + "@db.florist.example/shop?token=" + mask},
			{"DATABASE_URL", floristAddress + "?q=${DB_PASS}", shownFlorist + "?q=" + mask},
			{"DATABASE_URL", floristAddress + "?q=${OTHER_TOKEN}", shownFlorist + "?q=" + mask},
			// Where it touches other text, or the value is no address, all of it stays hidden.
			{"DATABASE_URL", "postgres://app:ordinary@db-${DB_PASS}.florist.example/shop", mask},
			{"DATABASE_URL", "postgres://app:ordinary@db.florist.example/shop-${DB_PASS}", mask},
			{"DATABASE_URL", "postgres://app${DB_PASS}@db.florist.example/shop", mask},
			{"DATABASE_URL", "${DB_PASS}", mask},
			{"DATABASE_URL", "prefix " + floristAddress, mask},
			{"DATABASE_URL", "host=db.florist.example password=${DB_PASS}", mask},
			{"DATABASE_PASSWORD", floristAddress, mask},
			// A password typed beside the reference, with the signs that end one, cannot be told from the rest.
			{"DATABASE_URL", "https://app:12/zz-typed@site.example/a?t=${env.T_TOKEN}", mask},
			{"DATABASE_URL", "https://app:${env.CRED}@site.example/a?t=${env.T_TOKEN}", mask},
			{"DATABASE_URL", "https://app:ordinary@site.example/a?to=orin@fake.example&t=${env.T_TOKEN}", mask},
			// Nor is a key that was typed where nothing hides it.
			{"DATABASE_URL", "https://site.example/hook/zzkey0123456789abcd?t=${env.T_TOKEN}", mask},
			{"DATABASE_URL", "https://site.example/cb?code=zzcode0123456789ab&t=${env.T_TOKEN}", mask},
			{"DATABASE_URL", "https://site.example/a?api_key=zzkey0123456789abcd&t=${env.T_TOKEN}", "https://site.example/a?api_key=" + mask + "&t=" + mask},
		} {
			ctx.Settings["env.PASS_PART"] = "${DB_PASS}"
			ctx.Settings["env.T_TOKEN"] = "${DB_PASS}"
			ctx.Settings["env.CRED"] = "zz-cred@fake/zz-rest"
			ctx.Settings["env.ADDRESS"] = floristAddress
			ctx.Settings["env."+tc.name] = tc.value
			w.env["OTHER_TOKEN"] = "zz-other-token"
			p, err := w.a.planHere(frame)
			if err != nil {
				t.Fatal(err)
			}
			key := "env." + tc.name
			want := tc.want
			if p.settings[key] == "" {
				want = "" // an empty value has nothing to hide
			}
			if got := p.shown(key); got != want {
				t.Errorf("%s = %s: got %q, want %q", key, tc.value, got, tc.want)
			}
			if tc.value == floristAddress && p.settings[key] != strings.Replace(floristAddress, "${DB_PASS}", password, 1) {
				t.Error("expansion changed the bytes sent to the program")
			}
			delete(ctx.Settings, key)
		}
	}
}

func TestKeychainAddressShowsInPlanAndSavedViews(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure(`contexts:
  florist:
    secrets: {DB_PASS: florist/DB_PASS}
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
  local:
    env: {DATABASE_URL: "postgres://app:local-sample@localhost/shop"}
`)
	w.a.world.Secrets = func() (plugins.SecretStore, error) {
		return templateStore{"florist/DB_PASS": "zz-private@false.example/split"}, nil
	}
	out := w.a.stderr.(*bytes.Buffer)
	frame := terminal.Frame{Context: "florist"}
	check := func(where string, run func() error) {
		t.Helper()
		out.Reset()
		if err := run(); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); !strings.Contains(got, shownFlorist) || strings.Contains(got, "zz-private") || strings.Contains(got, "false.example") {
			t.Errorf("%s: %s", where, got)
		}
	}
	check("show --json", func() error { return w.a.showContext(frame, true) })
	diff := w.a.diffCmd()
	diff.SetArgs([]string{"local", "florist"})
	check("diff", diff.Execute)
	_, raw, err := w.a.cfg.Resolve("florist")
	if err != nil {
		t.Fatal(err)
	}
	if got := (&editData{a: w.a}).Shown("env.DATABASE_URL", raw); got != shownFlorist {
		t.Errorf("form: %q", got)
	}
	if got := (&editData{a: w.a}).Address("env.DATABASE_URL", raw); got != shownFlorist {
		t.Errorf("form, retyping: %q", got)
	}
	// A password typed into the file stays all dots where it is retyped.
	typed := config.Settings{"env.DATABASE_URL": "postgres://app:zz-typed@db.florist.example/shop"}
	if got := (&editData{a: w.a}).Address("env.DATABASE_URL", typed); got != "" {
		t.Errorf("form, retyping a typed password: %q", got)
	}
	// History keeps what was set for this terminal.
	w.a.logHistory("set", terminal.Frame{Context: "florist", Set: map[string]string{"env.DATABASE_URL": floristAddress}})
	history := w.a.historyCmd()
	history.SetArgs([]string{"--json"})
	check("history", history.Execute)
}

func TestMissingPasswordReferenceSaysWhereToStoreIt(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure(`contexts:
  florist:
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
  "Orin's shop":
    extends: florist
  ordinary:
    env: {APP: "${APP_COLOR}"}
`)
	for _, tc := range []struct{ name, want string }{
		{"florist", "coswitch secret set DB_PASS -c florist"},
		{"Orin's shop", "coswitch secret set DB_PASS -c 'Orin'\\''s shop'"},
		{"ordinary", "uses ${APP_COLOR}, which is not set"},
	} {
		_, err := w.a.planHere(terminal.Frame{Context: tc.name})
		if err == nil || !strings.Contains(err.Error(), tc.want) || tc.name == "ordinary" && strings.Contains(err.Error(), "secret set") {
			t.Errorf("%s: %v, want %s", tc.name, err, tc.want)
		}
	}
}

// The command to run stores it for the context the setting was taken from.
func TestMissingPasswordOfATakenLaneNamesItsContext(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure(`contexts:
  plain:
    env: {APP: none}
  lender:
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
`)
	lender := w.a.cfg.Contexts["lender"].Settings
	frame := terminal.Frame{Context: "plain"}.WithLane(terminal.Variables, lender, w.a.savedSettings("plain"), "lender")
	_, err := w.a.planHere(frame)
	if err == nil || !strings.Contains(err.Error(), "`coswitch secret set DB_PASS -c lender`") {
		t.Errorf("got %v, want the command for lender", err)
	}
}

// A preview is of a context the terminal is not on, so the address shown is that context's.
func TestKeychainAddressShowsInAPreviewOfAnotherContext(t *testing.T) {
	const next = "postgres://app:" + mask + "@db.florist.example/shop"
	const current = "postgres://app:" + mask + "@localhost/shop"
	for _, from := range []string{"", "local"} {
		w := newHereWorld(t)
		w.reconfigure(`contexts:
  florist:
    secrets: {DB_PASS: florist/DB_PASS}
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
  local:
    env: {DATABASE_URL: "postgres://app:${LOCAL_PASSWORD}@localhost/shop"}
`)
		w.env["LOCAL_PASSWORD"] = "zz-local"
		w.a.world.Secrets = func() (plugins.SecretStore, error) {
			return templateStore{"florist/DB_PASS": "zz-private@false.example/split"}, nil
		}
		if from != "" {
			w.switchTo(terminal.Frame{Context: from})
		}
		out := w.a.stderr.(*bytes.Buffer)
		frame := terminal.Frame{Context: "florist"}

		out.Reset()
		if err := w.a.showContext(frame, false); err != nil {
			t.Fatal(err)
		}
		_, changes, _ := strings.Cut(out.String(), "would change:")
		if !strings.Contains(changes, "DATABASE_URL="+next) || from != "" && !strings.Contains(changes, "was "+current) || strings.Contains(changes, "zz-") {
			t.Errorf("show from %q: %s", from, changes)
		}

		out.Reset()
		if err := w.a.showContext(frame, true); err != nil {
			t.Fatal(err)
		}
		var got struct{ Changes []map[string]any }
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		was := mask // what a variable that was not there has always said
		if from != "" {
			was = current
		}
		var found bool
		for _, c := range got.Changes {
			if c["name"] == "DATABASE_URL" {
				found = true
				if c["value"] != next || c["was"] != was {
					t.Errorf("show --json from %q: value %v, was %v", from, c["value"], c["was"])
				}
			}
		}
		if !found || strings.Contains(out.String(), "zz-") {
			t.Errorf("show --json from %q: %s", from, out)
		}
	}
}

// The warning before a command names the address the command would reach elsewhere.
func TestKeychainAddressShowsInTheWarningBeforeACommand(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure(`contexts:
  florist:
    secrets: {DB_PASS: florist/DB_PASS}
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
  local:
    env: {DATABASE_URL: "postgres://app:local-sample@localhost/shop"}
`)
	w.switchTo(terminal.Frame{Context: "local"})
	p, err := w.a.planHold("florist")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range w.a.holdSettingChanges(p, hold.Command{Words: []string{"psql"}}) {
		got = append(got, c.name+": "+c.now+" -> "+c.values["florist"])
	}
	want := "DATABASE_URL: postgres://app:" + mask + "@localhost/shop -> postgres://app:" + mask + "@db.florist.example/shop"
	if !slices.Contains(got, want) {
		t.Errorf("got %q, want %q among them", got, want)
	}
}

// Doctor names the command that stores a missing password under its problem, as it names its other
// commands, once for each context it is stored for.
func TestDoctorPrintsTheStoreCommandUnderItsProblem(t *testing.T) {
	w := newHereWorld(t)
	w.reconfigure(`contexts:
  florist:
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
  florist-night: {extends: florist}
  orin's:
    env: {DATABASE_URL: "postgres://app:${DB_PASS}@db.florist.example/shop"}
`)
	var out bytes.Buffer
	w.a.stdout = &out
	_ = runCommand(w.a, "doctor") // the shell checks fail in a test
	said := out.String()
	for _, want := range []string{
		"which is not set\n    run: coswitch secret set DB_PASS -c florist\n",
		"which is not set\n    run: coswitch secret set DB_PASS -c florist-night\n",
		"which is not set\n    run: coswitch secret set DB_PASS -c 'orin'\\''s'\n",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in:\n%s", want, said)
		}
	}
	if strings.Contains(said, "store it with") {
		t.Errorf("the command is still a line of its own:\n%s", said)
	}
}
