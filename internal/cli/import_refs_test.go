package cli

import (
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// given is what a program gets in a context after an import, from the file as saved.
func given(t *testing.T, a *app, store memorySecrets, context string) (map[string]string, error) {
	t.Helper()
	a.cfg = nil
	a.reg = plugins.NewRegistry(nil)
	a.nameParts()
	if err := a.load(); err != nil {
		t.Fatal(err)
	}
	a.world.Secrets = func() (plugins.SecretStore, error) { return store, nil }
	p, err := a.plan(terminal.Frame{Context: context}, a.lookup, "test")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, v := range p.vars() {
		if v.Value != nil {
			out[v.Name] = *v.Value
		}
	}
	return out, nil
}

func TestImportFillsALineThatUsesASecret(t *testing.T) {
	for name, tt := range map[string]struct {
		config, dotenv string
		kept           memorySecrets
		want           map[string]string
		written        string // what the config then says of the line
	}{
		"the password is in the file": {
			dotenv:  "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example:5432/app?sslmode=require\nDB_PASSWORD=zz-pw\n",
			want:    map[string]string{"DATABASE_URL": "postgres://app:zz-pw@db.example:5432/app?sslmode=require", "DB_PASSWORD": "zz-pw"},
			written: "DATABASE_URL: postgres://app:${DB_PASSWORD}@db.example:5432/app?sslmode=require",
		},
		"the context has it": {
			config:  "contexts:\n  client:\n    secrets: {DB_PASSWORD: client/DB_PASSWORD}\n",
			kept:    memorySecrets{"client/DB_PASSWORD": "zz-pw"},
			dotenv:  "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app\n",
			want:    map[string]string{"DATABASE_URL": "postgres://app:zz-pw@db.example/app"},
			written: "DATABASE_URL: postgres://app:${DB_PASSWORD}@db.example/app",
		},
		"it uses a plain line of the file too": {
			dotenv:  "DATABASE_URL=postgres://app:${DB_PASSWORD}@${DB_HOST}/app\nDB_PASSWORD=zz-pw\nDB_HOST=db.example\n",
			want:    map[string]string{"DATABASE_URL": "postgres://app:zz-pw@db.example/app", "DB_HOST": "db.example"},
			written: "DATABASE_URL: postgres://app:${DB_PASSWORD}@${env.DB_HOST}/app",
		},
		"through another line of the file": {
			dotenv: "A_URL=postgres://app:${DB_PASSWORD}@${DB_ADDRESS}/app\nDB_ADDRESS=${DB_HOST}:5432\nDB_PASSWORD=zz-pw\nDB_HOST=db.example\n",
			want:   map[string]string{"A_URL": "postgres://app:zz-pw@db.example:5432/app", "DB_ADDRESS": "db.example:5432"},
		},
		// Text that may be a secret is not written: the line goes to the keychain, filled in.
		"beside a password of its own": {
			dotenv: "BOTH=zz-own-${DB_PASSWORD}\nDB_PASSWORD=zz-pw\n",
			want:   map[string]string{"BOTH": "zz-own-zz-pw"},
		},
		"a connection string": {
			dotenv: "CONN=Server=db.example;Password=${DB_PASSWORD}\nDB_PASSWORD=zz-pw\n",
			want:   map[string]string{"CONN": "Server=db.example;Password=zz-pw"},
		},
		"single quotes make it text": {
			dotenv: "PHRASE='zz-a${DB_PASSWORD}'\nDB_PASSWORD=zz-pw\n",
			want:   map[string]string{"PHRASE": "zz-a${DB_PASSWORD}"},
		},
		"into a child of the context that has it": {
			config: "contexts:\n  parent:\n    secrets: {DB_PASSWORD: parent/DB_PASSWORD}\n  client:\n    extends: parent\n",
			kept:   memorySecrets{"parent/DB_PASSWORD": "zz-pw"},
			dotenv: "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app\n",
			want:   map[string]string{"DATABASE_URL": "postgres://app:zz-pw@db.example/app"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := memorySecrets{}
			for item, value := range tt.kept {
				store[item] = value
			}
			a, out, file := importFixture(t, tt.config, tt.dotenv, store)
			if err := a.importEnv(file, "client"); err != nil {
				t.Fatal(err)
			}
			written := fileText(t, a.cfg.Path)
			if !strings.Contains(written, tt.written) || strings.Contains(written, "zz-") || strings.Contains(out.String(), "zz-") {
				t.Errorf("config and output:\n%s\n%s", written, out)
			}
			if strings.Contains(out.String(), "not filled in") || strings.Contains(out.String(), "secret set") {
				t.Errorf("nothing is left to do:\n%s", out)
			}
			got, err := given(t, a, store, "client")
			if err != nil {
				t.Fatal(err)
			}
			for variable, want := range tt.want {
				if got[variable] != want {
					t.Errorf("%s = %q, want %q", variable, got[variable], want)
				}
			}
			out.Reset()
			items := len(store)
			if err := a.importEnv(file, "client"); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "Nothing to add") || strings.Contains(out.String(), "differs") ||
				strings.Contains(out.String(), "not filled in") || len(store) != items || fileText(t, a.cfg.Path) != written {
				t.Errorf("the second import:\n%s", out)
			}
		})
	}
}

// Where nothing sets what a line uses, import names it and the one command, and that command is enough.
func TestImportSaysWhatALineStillNeeds(t *testing.T) {
	store := memorySecrets{}
	a, out, file := importFixture(t, "", "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app\n", store)
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	said := strings.ReplaceAll(out.String(), "\n", " ")
	for _, want := range []string{
		"DATABASE_URL uses ${DB_PASSWORD}, which neither ~/.env nor client sets.",
		"  coswitch secret set DB_PASSWORD -c client ",
		"Then switch to it with `coswitch use client`.",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	if _, err := given(t, a, store, "client"); err == nil {
		t.Error("switched without a password")
	}
	// The command, as it is written.
	if err := a.storeSecrets("client", store, [][2]string{{"DB_PASSWORD", "zz-pw"}}); err != nil {
		t.Fatal(err)
	}
	got, err := given(t, a, store, "client")
	if err != nil || got["DATABASE_URL"] != "postgres://app:zz-pw@db.example/app" {
		t.Errorf("after the command: %q, %v", got["DATABASE_URL"], err)
	}
	out.Reset()
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret set") || strings.Contains(out.String(), "differs") {
		t.Errorf("the import after it:\n%s", out)
	}
}

// The last line says what the file still holds: of one with only references, not that it holds the values.
func TestImportEndsWithWhatIsTrueOfTheFile(t *testing.T) {
	const reference = "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app\n"
	for name, tt := range map[string]struct{ dotenv, last string }{
		"only a reference":    {reference, "~/.env holds no password; delete it once"},
		"and an empty one":    {reference + "DB_PASSWORD=\n", "~/.env holds no password; delete it once"},
		"a value beside it":   {reference + "DB_PASSWORD=zz-pw\n", "What is written out in ~/.env is still plain text; delete it once"},
		"text in the line":    {"BOTH=zz-own-${DB_PASSWORD}\n", "What is written out in ~/.env is still plain text; delete it once"},
		"single quotes":       {"PHRASE='zz-a${DB_PASSWORD}'\n", "~/.env still holds every value in plain text; delete it once"},
		"no reference at all": {"DB_PASSWORD=zz-pw\n", "~/.env still holds every value in plain text; delete it once"},
	} {
		t.Run(name, func(t *testing.T) {
			a, out, file := importFixture(t, "", tt.dotenv, memorySecrets{})
			if err := a.importEnv(file, "client"); err != nil {
				t.Fatal(err)
			}
			said := strings.TrimSpace(out.String())
			if !strings.HasPrefix(said[strings.LastIndexByte(said, '\n')+1:], tt.last) {
				t.Errorf("want the last line %q in:\n%s", tt.last, out)
			}
		})
	}
}

// What coswitch cannot fill in by itself is never left to look finished.
func TestImportTellsOfALineItCannotFill(t *testing.T) {
	for name, dotenv := range map[string]string{
		"its own text is a secret":      "CONN_URL=postgres://app:zz-own@${NOWHERE}/app?p=${DB_PASSWORD}\n",
		"it is not an address":          "CONN_URL=Password=${DB_PASSWORD}\n",
		"lines that use each other":     "CONN_URL=${DB_PASSWORD_TOO}\nDB_PASSWORD_TOO=${CONN_URL}\n",
		"with a default of the shell's": "CONN_URL=postgres://app:${DB_PASSWORD}@${DB_HOST:-localhost}/app\n",
	} {
		t.Run(name, func(t *testing.T) {
			a, out, file := importFixture(t, "", dotenv, memorySecrets{})
			if err := a.importEnv(file, "client"); err != nil {
				t.Fatal(err)
			}
			said := out.String()
			if !strings.Contains(said, "coswitch secret set CONN_URL -c client\n") || !strings.Contains(said, "Then switch to it") {
				t.Errorf("not told what to do:\n%s", said)
			}
			if strings.Contains(said+fileText(t, a.cfg.Path), "zz-") {
				t.Errorf("the password is shown or written:\n%s", said)
			}
		})
	}
}

// An earlier import kept such a line as text: importing again says so, with what mends it.
func TestImportSaysAnEarlierImportLeftALineUnfilled(t *testing.T) {
	const line = "postgres://app:${DB_PASSWORD}@db.example/app"
	const yaml = "contexts:\n  client:\n    secrets: {DATABASE_URL: client/DATABASE_URL, DB_PASSWORD: client/DB_PASSWORD}\n"
	a, out, file := importFixture(t, yaml, "DATABASE_URL="+line+"\n", memorySecrets{"client/DATABASE_URL": line, "client/DB_PASSWORD": "zz-pw"})
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "not filled in:\n  DATABASE_URL\n") || !strings.Contains(out.String(), "coswitch secret set DATABASE_URL -c client\n") {
		t.Errorf("not told:\n%s", out)
	}
	if fileText(t, a.cfg.Path) != yaml {
		t.Error("the context was changed")
	}
}

// A template's empty password line, the file a person has before filling it, is asked for once, and again
// on each import until it is there.
func TestImportAsksForAnEmptyPasswordUntilItIsSet(t *testing.T) {
	store := memorySecrets{}
	a, out, file := importFixture(t, "", "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app\nDB_PASSWORD=\n", store)
	for run := 1; run <= 2; run++ {
		out.Reset()
		if err := a.importEnv(file, "client"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "  coswitch secret set DB_PASSWORD -c client\n") {
			t.Errorf("import %d does not say what is missing:\n%s", run, out)
		}
	}
	given(t, a, store, "client") // the next command reads the file again
	if err := a.storeSecrets("client", store, [][2]string{{"DB_PASSWORD", "zz-pw"}}); err != nil {
		t.Fatal(err)
	}
	got, err := given(t, a, store, "client")
	if err != nil || got["DATABASE_URL"] != "postgres://app:zz-pw@db.example/app" || got["DB_PASSWORD"] != "zz-pw" {
		t.Errorf("after the command: %v, %v", got, err)
	}
	out.Reset()
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret set") || strings.Contains(out.String(), "differs") {
		t.Errorf("the import after it:\n%s", out)
	}
}

// $USER is every terminal's own, as $HOME is: nobody is asked to keep it.
func TestImportDoesNotAskForTheTerminalsOwnUser(t *testing.T) {
	a, out, file := importFixture(t, "", "DATABASE_URL=postgres://${USER}@localhost:5432/app\n", memorySecrets{})
	a.lookup = func(name string) (string, bool) { return "ada", name == "USER" }
	if err := a.importEnv(file, "client"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret set") || strings.Contains(out.String(), "not filled in") {
		t.Errorf("asked for USER:\n%s", out)
	}
	got, err := given(t, a, memorySecrets{}, "client")
	if err != nil || got["DATABASE_URL"] != "postgres://ada@localhost:5432/app" {
		t.Errorf("DATABASE_URL = %q, %v", got["DATABASE_URL"], err)
	}
}

// A context can name a password its keychain does not have, as on a new machine. A line that uses it is
// not left to look finished: the command names the context that keeps it.
func TestImportSaysAKeptPasswordIsNotThere(t *testing.T) {
	const line = "DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app\n"
	for name, tt := range map[string]struct{ config, dotenv, owner string }{
		"its own":          {"contexts:\n  client:\n    secrets: {DB_PASSWORD: client/DB_PASSWORD}\n", line, "client"},
		"its parent's":     {"contexts:\n  base:\n    secrets: {DB_PASSWORD: base/DB_PASSWORD}\n  client:\n    extends: base\n", line, "base"},
		"beside its own":   {"contexts:\n  client:\n    secrets: {DB_PASSWORD: client/DB_PASSWORD}\n", "CONN_URL=postgres://app:zz-own@h/db?p=${DB_PASSWORD}\n", "client"},
		"already imported": {"contexts:\n  client:\n    env:\n      DATABASE_URL: postgres://app:${DB_PASSWORD}@db.example/app\n    secrets: {DB_PASSWORD: client/DB_PASSWORD}\n", line, "client"},
		"named for itself": {"contexts:\n  client:\n    secrets: {DB_PASSWORD: '${context}/db'}\n", line, "client"},
		"named for each context, from its parent": {"contexts:\n  base:\n    secrets: {DB_PASSWORD: '${context}/db'}\n  client:\n    extends: base\n", line, "client"},
		"empty in the file":                       {"contexts:\n  client:\n    secrets: {DB_PASSWORD: client/DB_PASSWORD}\n", line + "DB_PASSWORD=\n", "client"},
	} {
		t.Run(name, func(t *testing.T) {
			store := memorySecrets{}
			a, out, file := importFixture(t, tt.config, tt.dotenv, store)
			if err := a.importEnv(file, "client"); err != nil {
				t.Fatal(err)
			}
			want := "  coswitch secret set DB_PASSWORD -c " + tt.owner + "\n"
			if !strings.Contains(out.String(), want) || !strings.Contains(strings.ReplaceAll(out.String(), "\n", " "), "not there") {
				t.Errorf("want %q:\n%s", want, out)
			}
			if _, err := given(t, a, store, "client"); err == nil {
				t.Fatal("switched without the password")
			}
			given(t, a, store, "client")
			if err := a.storeSecrets(tt.owner, store, [][2]string{{"DB_PASSWORD", "zz-pw"}}); err != nil {
				t.Fatal(err)
			}
			// given reads the file again, as the next command would.
			if got, err := given(t, a, store, "client"); err != nil || got["DB_PASSWORD"] != "zz-pw" {
				t.Errorf("the command was followed and the program does not get the password: %v", err)
			}
			out.Reset()
			if err := a.importEnv(file, "client"); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "secret set DB_PASSWORD") {
				t.Errorf("still asks:\n%s", out)
			}
		})
	}
}
