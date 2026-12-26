package cli

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/secret"
)

func TestImportWithOnlyPlainVariablesNeedsNoKeychain(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	a.openSecrets = func() (secret.Store, error) {
		t.Fatal("opened the secret store for a plain variable")
		return nil, nil
	}
	file := filepath.Join(a.home, ".env")
	if err := os.WriteFile(file, []byte("DB_NAME=estuary\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := a.secretCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"import", file, "-c", "survey"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "DB_NAME: estuary") {
		t.Errorf("missing database name in %s", saved)
	}
}

type echoingImportStore struct{ memorySecrets }

func (s echoingImportStore) Set(item, value string) error {
	if strings.HasSuffix(item, "/SECOND_TOKEN") {
		return errors.New("write refused: " + value)
	}
	return s.memorySecrets.Set(item, value)
}

func TestImportStoreFailureKeepsConfigAndDoesNotEchoValue(t *testing.T) {
	var out bytes.Buffer
	a := emptyApp(t, &out, t.TempDir())
	store := echoingImportStore{memorySecrets{}}
	a.openSecrets = func() (secret.Store, error) { return store, nil }
	file := filepath.Join(a.home, ".env")
	if err := os.WriteFile(file, []byte("FIRST_TOKEN=first-fixture!\nSECOND_TOKEN=second-fixture!\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := a.secretCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"import", file, "-c", "survey"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "SECOND_TOKEN") || !strings.Contains(out.String(), "FIRST_TOKEN") {
		t.Fatalf("import should identify the refused and already stored items: %v", err)
	}
	if strings.Contains(err.Error()+out.String(), "-fixture!") {
		t.Fatal("import printed a stored value")
	}
	if _, err := os.Stat(a.cfg.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("import created a config after a store failure: %v", err)
	}
}

func TestImportRetriesAfterConfigWriteFailsWithoutReplacingExistingItems(t *testing.T) {
	var out bytes.Buffer
	home := t.TempDir()
	a := emptyApp(t, &out, home)
	// Block the config directory with a file. The store already has an unreferenced
	// item at the first import's preferred name, which still belongs to the user.
	blocked := filepath.Dir(a.cfg.Path)
	if err := os.MkdirAll(filepath.Dir(blocked), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked, []byte("my file"), 0600); err != nil {
		t.Fatal(err)
	}
	store := memorySecrets{"survey/DB_PASSWORD": "earlier-fixture!"}
	open := func() (secret.Store, error) { return store, nil }
	a.openSecrets = open
	file := filepath.Join(home, ".env")
	if err := os.WriteFile(file, []byte("DB_PASSWORD=import-fixture!\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.importEnv(file, "survey"); err == nil || !strings.Contains(err.Error(), "could not save") {
		t.Fatalf("import should report the failed config write: %v", err)
	}
	if got, err := os.ReadFile(blocked); err != nil || string(got) != "my file" {
		t.Fatalf("the file blocking the config directory changed: %q, %v", got, err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	a = emptyApp(t, &out, home)
	a.openSecrets = open
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	item := cfg.Contexts["survey"].Settings["secrets.DB_PASSWORD"]
	if len(store) != 2 || store["survey/DB_PASSWORD"] != "earlier-fixture!" || store[item] != "import-fixture!" {
		t.Fatal("retry replaced the existing item or failed to reuse the value from the first import")
	}
}

// importFixture is an app over the config file text, a .env file and a stand-in keychain.
func importFixture(t *testing.T, yaml, dotenv string, store memorySecrets) (a *app, out *bytes.Buffer, file string) {
	t.Helper()
	out = &bytes.Buffer{}
	home := t.TempDir()
	a = emptyApp(t, out, home)
	if yaml != "" {
		if err := os.MkdirAll(filepath.Dir(a.cfg.Path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(a.cfg.Path, []byte(yaml), 0600); err != nil {
			t.Fatal(err)
		}
		a.nameParts()
		cfg, err := config.Load(a.cfg.Path)
		if err != nil {
			t.Fatal(err)
		}
		a.cfg = cfg
	}
	a.openSecrets = func() (secret.Store, error) { return store, nil }
	file = filepath.Join(home, ".env")
	if err := os.WriteFile(file, []byte(dotenv), 0600); err != nil {
		t.Fatal(err)
	}
	return a, out, file
}

// settingsAfter is what a context resolves to in the file as saved.
func settingsAfter(t *testing.T, a *app, name string) config.Settings {
	t.Helper()
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	_, s, err := cfg.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestImportWritesNothingTheFormWouldAskAbout(t *testing.T) {
	store := memorySecrets{}
	a, out, file := importFixture(t, "", `GREETING=hunter2!xyz
ADMIN=Sunny-Day-2024
DEPLOY=ghp_q1w2e3r4t5
DATABASE_URL=postgres://app:pw-inside@db.example/app
CALLBACK=https://app:pw-in-web@hooks.example
NOTE=a1b2c3d4e5f6
API_URL=https://staging.example
`, store)
	if err := a.importEnv(file, "yoga"); err != nil {
		t.Fatal(err)
	}
	saved, s := fileText(t, a.cfg.Path), settingsAfter(t, a, "yoga")
	for name, value := range map[string]string{"GREETING": "hunter2!xyz", "ADMIN": "Sunny-Day-2024", "DEPLOY": "ghp_q1w2e3r4t5",
		"DATABASE_URL": "postgres://app:pw-inside@db.example/app", "CALLBACK": "https://app:pw-in-web@hooks.example", "NOTE": "a1b2c3d4e5f6"} {
		if strings.Contains(saved+out.String(), value) {
			t.Errorf("%s is in the file or on the screen", name)
		}
		if store[s["secrets."+name]] != value {
			t.Errorf("%s is not in the keychain", name)
		}
	}
	if s["env.API_URL"] != "https://staging.example" {
		t.Errorf("the address is not a variable:\n%s", saved)
	}
}

func TestImportAsksBeforeMakingANameThatIsNearlyAnother(t *testing.T) {
	for _, tc := range []struct{ have, typed string }{
		{"yoga", "yogaa"}, {"yoga", "Yoga"}, {"bakery", "bakrey"}, {"bakery-staging", "bakery"}, {"client-a", "client_a"},
		{"harbour-staging", "habour-stging"}, // two slips are easy to make in a long name
	} {
		yaml := "contexts:\n  " + tc.have + ":\n    APP_ENV: dev\n"
		a, out, file := importFixture(t, yaml, "DB_PASSWORD=pw-fixture!\n", memorySecrets{})
		a.openSecrets = func() (secret.Store, error) { t.Fatal("opened the keychain before the answer"); return nil, nil }
		err := a.importEnv(file, tc.typed) // go test's stdin is empty: the answer is no
		var exit exitError
		if !errors.As(err, &exit) || exit != 2 {
			t.Errorf("%s beside %s was not asked about: %v\n%s", tc.typed, tc.have, err, out)
		}
		if got := fileText(t, a.cfg.Path); got != yaml {
			t.Errorf("%s beside %s changed the file after no:\n%s", tc.typed, tc.have, got)
		}
		if want := "-c " + tc.have; !strings.Contains(out.String(), want) {
			t.Errorf("no way to import into %s:\n%s", tc.have, out)
		}
	}
}

func TestImportMakesADifferentNameWithoutAsking(t *testing.T) {
	for _, tc := range []struct{ have, typed string }{
		{"bakery-staging", "bakery-production"}, {"bakery", "bakery-staging"}, {"acme-dev", "acme-qa"}, {"web-eu", "web-us"},
	} {
		a, out, file := importFixture(t, "contexts:\n  "+tc.have+":\n    APP_ENV: dev\n", "DB_NAME=estuary\n", memorySecrets{})
		if err := a.importEnv(file, tc.typed); err != nil {
			t.Errorf("%s beside %s: %v\n%s", tc.typed, tc.have, err, out)
		}
	}
}

func TestImportLeavesWhatAContextHasAndSaysWhereTheFileDiffers(t *testing.T) {
	const yaml = `contexts:
  orchard:
    API_URL: https://previous.example
    secrets:
      DB_PASSWORD: orchard/DB_PASSWORD
`
	store := memorySecrets{"orchard/DB_PASSWORD": "earlier-fixture!"}
	a, out, file := importFixture(t, yaml, "API_URL=https://new.example\nDB_PASSWORD=rotated-fixture!\nREGION=north\n", store)
	if err := a.importEnv(file, "orchard"); err != nil {
		t.Fatal(err)
	}
	s := settingsAfter(t, a, "orchard")
	if s["env.API_URL"] != "https://previous.example" || store["orchard/DB_PASSWORD"] != "earlier-fixture!" || len(store) != 1 {
		t.Errorf("import changed what was there: %v", s)
	}
	if s["env.REGION"] != "north" {
		t.Errorf("import did not add the new name: %v", s)
	}
	for _, want := range []string{"differs", "API_URL", "\n  coswitch edit orchard\n", "\n  coswitch secret set DB_PASSWORD -c orchard\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), "-fixture!") {
		t.Error("import printed a password")
	}
}

func TestImportPutsBackASecretTheKeychainLacks(t *testing.T) {
	const yaml = "contexts:\n  orchard:\n    secrets:\n      DB_PASSWORD: ${context}/db\n"
	store := memorySecrets{}
	a, out, file := importFixture(t, yaml, "DB_PASSWORD=moved-fixture!\n", store)
	if err := a.importEnv(file, "orchard"); err != nil {
		t.Fatal(err)
	}
	if store["orchard/db"] != "moved-fixture!" || len(store) != 1 {
		t.Errorf("the keychain has not the value under the item the context names:\n%s", out)
	}
	if got := fileText(t, a.cfg.Path); got != yaml {
		t.Errorf("the file changed:\n%s", got)
	}
}

func TestImportIntoAChildGivesItItsOwnValues(t *testing.T) {
	const yaml = `contexts:
  base:
    REGION: north
    API_URL: https://live.example
    secrets:
      DB_PASSWORD: base/DB_PASSWORD
      SHARED_TOKEN: base/SHARED_TOKEN
      GREETING: base/GREETING
  staging:
    extends: base
`
	store := memorySecrets{"base/DB_PASSWORD": "live-fixture!", "base/SHARED_TOKEN": "shared-fixture!", "base/GREETING": "live words"}
	a, out, file := importFixture(t, yaml, "REGION=north\nAPI_URL=https://staging.example\nDB_PASSWORD=staging-fixture!\nSHARED_TOKEN=shared-fixture!\nGREETING=staging words\n", store)
	if err := a.importEnv(file, "staging"); err != nil {
		t.Fatal(err)
	}
	s, base := settingsAfter(t, a, "staging"), settingsAfter(t, a, "base")
	if s["env.API_URL"] != "https://staging.example" || store[s["secrets.DB_PASSWORD"]] != "staging-fixture!" {
		t.Errorf("the child still has the parent's values:\n%s", out)
	}
	if store[base["secrets.DB_PASSWORD"]] != "live-fixture!" || base["env.API_URL"] != "https://live.example" {
		t.Error("the parent changed")
	}
	// What the parent keeps in the keychain is not written in the file for the child, however it reads.
	if strings.Contains(fileText(t, a.cfg.Path), "staging words") || store[s["secrets.GREETING"]] != "staging words" {
		t.Errorf("GREETING is not in the child's keychain item:\n%s", out)
	}
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if own := cfg.Contexts["staging"].Settings; len(own) != 3 {
		t.Errorf("the child repeats what it already had from base: %v", own)
	}
}

func TestImportMovesAPasswordWrittenInTheFileToTheKeychain(t *testing.T) {
	store := memorySecrets{}
	a, out, file := importFixture(t, "contexts:\n  orchard:\n    DB_PASSWORD: typed-fixture!\n", "DB_PASSWORD=typed-fixture!\n", store)
	if err := a.importEnv(file, "orchard"); err != nil {
		t.Fatal(err)
	}
	saved := fileText(t, a.cfg.Path)
	if strings.Contains(saved, "typed-fixture") || strings.Contains(saved, "null") {
		t.Errorf("the file should name the item and nothing more:\n%s", saved)
	}
	if store[settingsAfter(t, a, "orchard")["secrets.DB_PASSWORD"]] != "typed-fixture!" || !strings.Contains(out.String(), "Moved out of") {
		t.Errorf("not moved, or not said:\n%s", out)
	}
}

// Every plain value must come back from the file as it was: YAML reads some words as other things.
func TestImportKeepsPlainValuesAsWritten(t *testing.T) {
	values := []string{"", "null", "~", "true", "yes", "010", "1e5", "- a", "-", ",x", "+", ".", "https:", "a,b", "~/data", "cache:6379", " padded "}
	var dotenv strings.Builder
	for i, v := range values {
		fmt.Fprintf(&dotenv, "V%d=\"%s\"\n", i, v)
	}
	a, _, file := importFixture(t, "", dotenv.String(), memorySecrets{})
	if err := a.importEnv(file, "plain"); err != nil {
		t.Fatal(err)
	}
	s := settingsAfter(t, a, "plain")
	for i, v := range values {
		if got, ok := s[fmt.Sprintf("env.V%d", i)]; !ok || got != v {
			t.Errorf("%q came back as %q (set: %v)", v, got, ok)
		}
	}
}

func TestImportWithoutANameDoesNotRemakeARemovedContext(t *testing.T) {
	a, _, file := importFixture(t, "contexts:\n  orchard-two:\n    APP_ENV: dev\n", "DB_NAME=x\n", memorySecrets{})
	a.state.Context = "orchard"
	err := a.importEnv(file, "")
	if err == nil || !strings.Contains(err.Error(), "-c NAME") {
		t.Fatalf("want an error that says how to name one: %v", err)
	}
	if strings.Contains(fileText(t, a.cfg.Path), "DB_NAME") {
		t.Error("imported into a context nobody named")
	}
}

// A reference in the file is no password written there: replacing it would freeze today's value.
func TestImportLeavesAReferenceAsItIs(t *testing.T) {
	const yaml = "contexts:\n  orchard:\n    DB_PASSWORD: ${ORCHARD_PW}\n"
	for _, line := range []string{"DB_PASSWORD=${ORCHARD_PW}\n", "DB_PASSWORD=behind-fixture!\n"} {
		a, out, file := importFixture(t, yaml, line, memorySecrets{})
		a.lookup = func(name string) (string, bool) { return "behind-fixture!", name == "ORCHARD_PW" }
		if err := a.importEnv(file, "orchard"); err != nil {
			t.Fatal(err)
		}
		if got := fileText(t, a.cfg.Path); got != yaml {
			t.Errorf("%sthe reference was replaced:\n%s\n%s", line, got, out)
		}
	}
}

func TestImportTakesAPlainValueOutOfAVariablesMapAndFromAParent(t *testing.T) {
	const yaml = `contexts:
  base:
    CALLBACK: https://hooks.example/live
  orchard:
    extends: base
    variables:
      DB_PASSWORD: typed-fixture!
      KEPT: north
`
	store := memorySecrets{}
	a, _, file := importFixture(t, yaml, "DB_PASSWORD=typed-fixture!\nCALLBACK=https://app:inside-fixture@hooks.example\n", store)
	if err := a.importEnv(file, "orchard"); err != nil {
		t.Fatal(err)
	}
	s := settingsAfter(t, a, "orchard")
	for _, name := range []string{"DB_PASSWORD", "CALLBACK"} {
		if _, plain := s["env."+name]; plain || store[s["secrets."+name]] == "" {
			t.Errorf("%s still comes from the file: %v", name, s)
		}
	}
	if s["env.KEPT"] != "north" || settingsAfter(t, a, "base")["env.CALLBACK"] != "https://hooks.example/live" {
		t.Errorf("something else changed:\n%s", fileText(t, a.cfg.Path))
	}
	if strings.Contains(fileText(t, a.cfg.Path), "-fixture") {
		t.Error("a password is in the file")
	}
}

// A # after a space starts a comment, as it does in the shell and in other readers of these files.
func TestDotenvCommentsAreNoPartOfAValue(t *testing.T) {
	for line, want := range map[string]string{
		"A=https://x.example # live one": "https://x.example", "A=plain\t# tab": "plain", "A= # nothing yet": "",
		"A=\"quoted # inside\"": "quoted # inside", "A=\"quoted\" # after": "quoted", "A='single' # after \"said\"": "single",
		"A=pa#ss": "pa#ss", "A=#ff8800": "#ff8800", "A=\"pa\"ss\"": "pa\"ss", "A=\"not closed # x": "\"not closed # x",
	} {
		file := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(file, []byte(line+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readDotenv(file)
		if err != nil || got["A"] != want {
			t.Errorf("%s gave %q (%v), want %q", line, got["A"], err, want)
		}
	}
}

func TestImportNamesTheLinesThatUseAnother(t *testing.T) {
	a, out, file := importFixture(t, "", `SURVEY_DATA=~/data
SURVEY_FILE=${SURVEY_DATA}/survey.csv
LOG_DIR=$HOME/logs
COPY=$SURVEY_DATA/copy
FALLBACK=${DB_HOST:-localhost}
PRICE=5$ a month
DB_PASSWORD=pa$word
`, memorySecrets{})
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	_, said, found := strings.Cut(out.String(), "not filled in:\n")
	if !found || !strings.HasPrefix(said, "  COPY, FALLBACK, LOG_DIR, SURVEY_FILE\n") {
		t.Errorf("the lines that use another are not the ones named:\n%s", out)
	}
	if !strings.Contains(out.String(), "coswitch secret set NAME -c survey") {
		t.Errorf("no way to give one its value:\n%s", out)
	}
}

// A $HOME folder is written in the file, so what gives it its value is the file too, not the keychain.
func TestImportSendsAPlainLineToTheFileNotTheKeychain(t *testing.T) {
	a, out, file := importFixture(t, "", "LOG_DIR=$HOME/logs\n", memorySecrets{})
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	said := strings.ReplaceAll(out.String(), "\n", " ")
	want := "coswitch fills ${HOME} itself: write LOG_DIR that way in `coswitch edit survey`, outside secrets."
	if !strings.Contains(said, want) || strings.Contains(said, "secret set") {
		t.Errorf("want %q and no keychain command:\n%s", want, out)
	}
}

// A line that uses a variable of the same file can have coswitch fill it, when nothing in it is hidden.
func TestImportNamesTheFormCoswitchFills(t *testing.T) {
	a, out, file := importFixture(t, "", `SURVEY_DATA=~/data
BASE_URL=https://x.example
RESULTS=${SURVEY_DATA}/r.csv
API=$BASE_URL/v1
LOG_DIR=$HOME/logs/${SURVEY_DATA}
API_TOKEN=abc123def456
HEADER=${API_TOKEN}/x
PAIR=${SURVEY_DATA}:hunter2secret
GLUED=${SURVEY_DATA}Sunny-Day-2024
DB_PASSWORD=${SURVEY_DATA}
FALLBACK=${SURVEY_DATA:-x}/r
MIXED=${SURVEY_DATA}/${NOT_IN_THE_FILE}
SELF=${SELF}/bin
`, memorySecrets{})
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	said := strings.ReplaceAll(out.String(), "\n", " ")
	want := "coswitch fills ${HOME}, ${env.BASE_URL}, ${env.SURVEY_DATA} itself: write API, LOG_DIR, RESULTS that way in `coswitch edit survey`, outside secrets. Or give one its whole value:"
	if !strings.Contains(said, want) {
		t.Errorf("want %q in:\n%s", want, out)
	}
	for _, value := range []string{"abc123def456", "hunter2secret", "Sunny-Day-2024"} {
		if strings.Contains(said, value) {
			t.Errorf("printed %s", value)
		}
	}
}

func TestImportSaysItDoesNotReadAValueOverSeveralLines(t *testing.T) {
	for _, value := range []string{
		"\"-----BEGIN PRIVATE KEY-----\nMIIEvgIBADANfixture\n-----END PRIVATE KEY-----\"",
		"-----BEGIN PRIVATE KEY-----\nMIIEvgIBADANfixture==\n-----END PRIVATE KEY-----",
		"'{\n  \"token\": \"fixture\"\n}'",
		"\"first fixture\nsecond fixture\"",
		// Lines inside that read like NAME=value are no lines of their own, the last one included.
		"\"A=fixture\nLOGIN=fixture\"", "\"a fixture\nB=\"c\"\nD=fixture\"", "'a fixture\nexport LOGIN=fixture'",
		"\"x fixture\nLOGIN=\"fixture\"\"", "\"a fixture\n# b\"", "\"fixture\nPIN=fixture\" # the last",
	} {
		store := memorySecrets{}
		a, out, file := importFixture(t, "", "API_URL=https://x.example\nPRIVATE_KEY="+value+"\n", store)
		err := a.importEnv(file, "yoga")
		if err == nil {
			t.Errorf("imported %q:\n%s", value, out)
			continue
		}
		for _, want := range []string{".env:2: PRIVATE_KEY goes over several lines\nimport does not read such a value",
			"coswitch secret set PRIVATE_KEY -c yoga < value.txt", "then delete value.txt and the copy"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q: the message lacks %q: %v", value, want, err)
			}
		}
		if strings.Contains(err.Error()+out.String(), "fixture") {
			t.Errorf("printed part of the value: %v", err)
		}
		if _, err := os.Stat(a.cfg.Path); !errors.Is(err, os.ErrNotExist) || len(store) != 0 {
			t.Errorf("%q: something was made", value)
		}
	}
	// A line that is only wrong stays wrong in its own words.
	a, _, file := importFixture(t, "", "API_URL=https://x.example\nnot a line\n", memorySecrets{})
	if err := a.importEnv(file, "yoga"); err == nil || !strings.Contains(err.Error(), ".env:2: not NAME=value") {
		t.Errorf("got %v", err)
	}
}

func TestAQuoteNeverClosedIsStillOneLine(t *testing.T) {
	for _, after := range []string{"B=it's", "B='x'", "# the \"live\" one\"", "B=say \"hi\""} {
		file := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(file, []byte("A=\"not closed\n"+after+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := readDotenv(file); err != nil || got["A"] != `"not closed` {
			t.Errorf("%q after it: %q, %v", after, got["A"], err)
		}
	}
}

// A folder is written in the file, and there ${...} is coswitch's own: in a .env it is not.
func TestImportKeepsBracesInAFolderAsTheFileHasThem(t *testing.T) {
	a, out, file := importFixture(t, "", `SURVEY_DATA=~/data
SURVEY_FILE=~/runs/${SURVEY_DATA}/survey.csv
OUT=./out/${db.host}
LOG=$HOME/logs/$${x}
`, memorySecrets{})
	reload := func() config.Settings {
		a.nameParts()
		cfg, err := config.Load(a.cfg.Path)
		if err != nil {
			t.Fatal(err)
		}
		a.cfg = cfg
		_, settings, err := cfg.Resolve("survey")
		if err != nil {
			t.Fatal(err)
		}
		return settings
	}
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	settings := reload()
	got, err := a.expandSettings(settings, "survey", func(string) (string, bool) { return "from-the-terminal", true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"SURVEY_FILE": a.home + "/runs/${SURVEY_DATA}/survey.csv", "OUT": "./out/${db.host}", "LOG": "$HOME/logs/$${x}",
	} {
		if got["env."+name] != want {
			t.Errorf("%s reaches the program as %q, want %q; kept as %q", name, got["env."+name], want, settings["env."+name])
		}
	}
	if _, said, _ := strings.Cut(out.String(), "not filled in:\n"); !strings.HasPrefix(said, "  LOG, OUT, SURVEY_FILE\n") {
		t.Errorf("not named as kept:\n%s", out)
	}
	out.Reset()
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "differs") || !strings.Contains(out.String(), "Nothing to add") {
		t.Errorf("the second import:\n%s", out)
	}
}

// What import told someone to do, a second import does not ask them to undo.
func TestImportTakesItsOwnAdviceAsTheSameLine(t *testing.T) {
	dotenv := `SURVEY_DATA=~/data
RESULTS=${SURVEY_DATA}/r.csv
COPY=$SURVEY_DATA/copy
LOG_DIR=$HOME/logs
CACHE=$HOME/cache
WHOLE=${SURVEY_DATA}/w.csv
CHANGED=${SURVEY_DATA}/c.csv
`
	store := memorySecrets{}
	a, out, file := importFixture(t, "", dotenv, store)
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	// As the hint says: coswitch's own form, outside secrets. WHOLE is given its value instead, and
	// CHANGED now says something else.
	edited := `contexts:
  survey:
    SURVEY_DATA: ~/data
    RESULTS: ${env.SURVEY_DATA}/r.csv
    COPY: ${env.SURVEY_DATA}/copy
    LOG_DIR: ${HOME}/logs
    CACHE: ~/cache
    CHANGED: ${env.SURVEY_DATA}/other.csv
    secrets:
      WHOLE: survey/WHOLE
`
	if err := os.WriteFile(a.cfg.Path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	a.nameParts()
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	a.cfg = cfg
	store["survey/WHOLE"] = a.home + "/data/w.csv"
	out.Reset()
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	_, differs, found := strings.Cut(out.String(), "differs:\n")
	if !found || !strings.HasPrefix(differs, "  CHANGED\n") {
		t.Errorf("only CHANGED differs:\n%s", out)
	}
	if strings.Contains(out.String(), "secret set") || !strings.Contains(out.String(), "coswitch edit survey") {
		t.Errorf("asks to undo what was done:\n%s", out)
	}
}

// A key that looks like a folder is a key: import keeps it in the keychain, and writes the folders.
func TestImportKeepsAKeyThatLooksLikeAFolderInTheKeychain(t *testing.T) {
	keys := map[string]string{
		"UPLOAD":  "~/sk-live-abcDEF123456",
		"SCRATCH": "/tmp/xT9qLm2Vb7Rk4Wp1Zc8N",
		"SIGNING": "/wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}
	folders := map[string]string{
		"SURVEY_DATA": "~/data/estuary",
		"BIKES":       "~/work/lindgren-bikes",
		"EDITOR_DIR":  "~/Library/Application Support/Code/User",
		"FINAL":       "/Users/ada/projects/2026-12-survey-final",
		"WORK_TMP":    "/var/folders/by/m9kyfmlx5137rypr2qh4sptr0000gp/T/tmp.Xa81kQpR",
	}
	dotenv := ""
	for _, values := range []map[string]string{keys, folders} {
		for name, value := range values {
			dotenv += name + "=\"" + value + "\"\n"
		}
	}
	store := memorySecrets{}
	a, out, file := importFixture(t, "", dotenv, store)
	if err := a.importEnv(file, "survey"); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range keys {
		if strings.Contains(string(written), value) || strings.Contains(out.String(), value) {
			t.Errorf("%s is in the file or on the screen:\n%s\n%s", name, written, out)
		}
		if store["survey/"+name] != value {
			t.Errorf("%s is not in the keychain", name)
		}
	}
	for name, value := range folders {
		if !strings.Contains(string(written), name+": "+value+"\n") || store["survey/"+name] != "" {
			t.Errorf("%s is not written as a plain folder:\n%s", name, written)
		}
	}
}

// A changed password is never sent to the config file, however the line there is written.
func TestImportSendsAChangedPasswordToTheKeychain(t *testing.T) {
	existing := `contexts:
  orchard:
    HOST: db.orchard.example
    DB_PASSWORD: ${ORCHARD_PW}
    DB_URL: postgres://${env.HOST}/orchard
    REPORT_URL: postgres://${env.HOST}/reports
    MAILER: ${env.HOST}/mail
    CSV: ${env.HOST}/old.csv
`
	dotenv := `HOST=db.orchard.example
DB_PASSWORD=Sunny-Day-2024
DB_URL=postgres://worker:hidden-fixture@db.orchard.example/orchard
REPORT_URL=postgres://worker:hidden-fixture@${HOST}/reports
MAILER=ab$Zq9xLm2Vb7Rk
CSV=${HOST}/new.csv
`
	a, out, file := importFixture(t, existing, dotenv, memorySecrets{})
	if err := a.importEnv(file, "orchard"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DB_PASSWORD", "DB_URL", "REPORT_URL", "MAILER"} {
		if !strings.Contains(out.String(), "coswitch secret set "+name+" -c orchard\n") {
			t.Errorf("%s is not sent to the keychain:\n%s", name, out)
		}
	}
	// A line that only uses others is still changed where it is written.
	if strings.Contains(out.String(), "secret set CSV") || !strings.Contains(out.String(), "coswitch edit orchard\n") {
		t.Errorf("CSV is changed in the file:\n%s", out)
	}
	for _, value := range []string{"Sunny-Day", "hidden-fixture", "Zq9xLm2"} {
		if strings.Contains(out.String(), value) {
			t.Errorf("%s is printed:\n%s", value, out)
		}
	}
}

// A context that reads the keychain in another value, or names its item with ${context}, is
// compared and stored as a switch would read it.
func TestImportIntoAContextWithKeychainReferences(t *testing.T) {
	const yaml = `contexts:
  client:
    env:
      URL: postgres://parcels:${DB_PASSWORD}@db.example/parcels
      REGION: eu-west-1
    secrets:
      DB_PASSWORD: ${context}/db
`
	store := memorySecrets{"client/db": "fixture-password"}
	a, out, file := importFixture(t, yaml,
		"URL=postgres://parcels:fixture-password@db.example/parcels\nREGION=eu-west-1\nDB_PASSWORD=fixture-password\n", store)
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "differs") || strings.Contains(out.String(), "Hidden") || len(store) != 1 {
		t.Errorf("an identical file: %v\n%s", slices.Collect(maps.Keys(store)), out)
	}
	clear(store) // the config came from another machine
	out.Reset()
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	if store["client/db"] != "fixture-password" || len(store) != 1 || strings.Contains(out.String(), "differs") {
		t.Errorf("the password went to %v, not to the item the context reads\n%s", slices.Collect(maps.Keys(store)), out)
	}
}
