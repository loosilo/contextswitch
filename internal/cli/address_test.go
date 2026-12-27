package cli

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// Each kind of address is read, without the part of it that signs in, wherever coswitch prints it.
func TestAddressesAreShownWithoutTheirPasswords(t *testing.T) {
	for _, c := range []struct{ kind, name, value, secret, read string }{
		{"package index", "PIP_INDEX_URL", "https://ada:pip-Tr0ub4dor@pypi.client-a.example/simple", "Tr0ub4dor", "https://ada:••••••@pypi.client-a.example/simple"},
		{"database", "DATABASE_URL", "postgres://app:db-Tr0ub4dor@db.client-a.example/app", "Tr0ub4dor", "postgres://app:••••••@db.client-a.example/app"},
		{"proxy", "HTTPS_PROXY", "http://ada:prx-Tr0ub4dor@proxy.example:3128", "Tr0ub4dor", "http://ada:••••••@proxy.example:3128"},
		{"no user", "REDIS", "redis://:red-Tr0ub4dor@cache.example:6379", "Tr0ub4dor", "redis://:••••••@cache.example:6379"},
		{"list", "GOPROXY", "https://ada:go-Tr0ub4dor@a.example,https://b.example,direct", "Tr0ub4dor", "https://ada:••••••@a.example,https://b.example,direct"},
		{"signed", "SIGNED", "https://files.example/a.csv?X-Amz-Signature=7Kd93kfQ2mZ81hs&x=1", "7Kd93kf", "https://files.example/a.csv?X-Amz-Signature=••••••&x=1"},
		{"bundler", "BUNDLE_GEMS__CLIENT___A__EXAMPLE", "ada:gem-Tr0ub4dor", "Tr0ub4dor", "ada:••••••"},
		{"flag before a token", "SIGNED", "https://files.example/a.csv?download&token=Tr0ub4dor", "Tr0ub4dor", "https://files.example/a.csv?download&token=••••••"},
		{"single-label bundler", "BUNDLE_LOCALHOST", "ada:gem-Tr0ub4dor", "Tr0ub4dor", "ada:••••••"},
		{"dots in a password", "DB", "postgres://app:••••••Tr0ub4dor@db.example/app", "Tr0ub4dor", "postgres://app:••••••@db.example/app"},
		{"token alone", "REPO", "https://glpat-x7Kd93kfQ2mZ@git.example/a.git", "x7Kd93kf", "https://••••••@git.example/a.git"},
		{"word TOKEN", "REPO", "https://TOKEN@host/a.git", "TOKEN", "https://••••••@host/a.git"},
		{"odd characters", "DB", "postgres://app:Tr0@ub4/d?or@db.example/app", "ub4", "postgres://app:••••••@db.example/app"},
		{"percent-encoded", "DB", "postgres://app:Tr0ub4dor%40%2F@db.example/app", "Tr0ub4dor", "postgres://app:••••••@db.example/app"},
		{"no scheme", "MYSQL_DSN", "app:Tr0ub4dor@tcp(db.example:3306)/app", "Tr0ub4dor", "app:••••••@tcp(db.example:3306)/app"},
		{"webhook", "SLACK_WEBHOOK_URL", "https://hooks.example/services/T0AB/x7Kd93kfQ2mZ81hs", "T0AB", "https://hooks.example/••••••"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			w := newHereWorld(t)
			cfg, err := config.Parse(w.a.cfg.Path, fmt.Appendf(nil, "contexts:\n  shop:\n    env:\n      %s: %q\n", c.name, c.value))
			if err != nil {
				t.Fatal(err)
			}
			w.a.cfg = cfg
			out := w.a.stderr.(interface {
				String() string
				Reset()
			})
			show := func(where string, run func() error) {
				t.Helper()
				out.Reset()
				if err := run(); err != nil {
					t.Fatal(err)
				}
				if got := strings.ReplaceAll(out.String(), `\u0026`, "&"); strings.Contains(got, c.secret) || !strings.Contains(got, c.read) {
					t.Errorf("%s should read %s:\n%s", where, c.read, got)
				}
			}
			frame := terminal.Frame{Context: "shop"}
			show("show", func() error { return w.a.showContext(frame, false) })
			show("show --json", func() error { return w.a.showContext(frame, true) })
			list := w.a.listCmd()
			list.SetArgs([]string{"--json"})
			show("list --json", list.Execute)

			w.switchTo(frame)
			if got := w.env[c.name]; got != c.value {
				t.Errorf("the terminal got %q, want the value as it is saved, %q", got, c.value)
			}
			show("show, in the context", func() error { return w.a.showContext(frame, false) })
			var onScreen []string
			for _, lane := range w.a.hereTerminal().Lanes {
				if lane.Key == "env."+c.name {
					onScreen = append(onScreen, lane.Value)
				}
			}
			if len(onScreen) != 1 || onScreen[0] != c.read {
				t.Errorf("the screen reads %q, want %q", onScreen, c.read)
			}
		})
	}
}

// What a person reads goes through one place that takes passwords out: the writer in root.go for every
// message, and view() for every screen. This fails for code that writes past them. Another program's
// output is its own.
func TestNothingIsPrintedPastTheMasking(t *testing.T) {
	files := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "testenv") {
			return err
		}
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		allowed := map[ast.Node]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit: // hiding{os.Stderr}
				if name, ok := n.Type.(*ast.Ident); ok && name.Name == "hiding" {
					for _, e := range n.Elts {
						allowed[e] = true
					}
				}
			case *ast.AssignStmt: // cmd.Stdin, cmd.Stdout, cmd.Stderr = …
				for i, left := range n.Lhs {
					if field, ok := left.(*ast.SelectorExpr); ok && strings.HasPrefix(field.Sel.Name, "Std") && i < len(n.Rhs) {
						allowed[n.Rhs[i]] = true
					}
				}
			case *ast.SelectorExpr: // os.Stderr.Fd()
				if n.Sel.Name == "Fd" {
					allowed[n.X] = true
				}
			case *ast.CallExpr:
				called := selected(n.Fun)
				if called == "tea.WithOutput" { // what a program draws is its view(), below
					for _, arg := range n.Args {
						allowed[arg] = true
					}
				}
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok || allowed[e] {
				return true
			}
			switch name := selected(e); {
			case name == "os.Stdout", name == "os.Stderr", name == "fmt.Print", name == "fmt.Printf", name == "fmt.Println",
				name == "print", name == "println", strings.HasPrefix(name, "log."):
				t.Errorf("%s: %s writes past the masking; write to a.stdout or a.stderr", files.Position(e.Pos()), name)
			case name == "tea.NewView" && filepath.Base(path) != "view.go":
				t.Errorf("%s: a screen is drawn with view(), which takes passwords out", files.Position(e.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// selected is pkg.Name as code writes it, or the name of a builtin that is called.
func selected(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			return x.Name + "." + e.Sel.Name
		}
	case *ast.CallExpr:
		if f, ok := e.Fun.(*ast.Ident); ok && (f.Name == "print" || f.Name == "println") {
			return f.Name
		}
	}
	return ""
}

// A variable named like a secret is hidden whole, an address in it too: what follows the host may be the key.
func TestAnAddressUnderASecretsNameIsHiddenWhole(t *testing.T) {
	for name, value := range map[string]string{
		"PIP_TOKEN_URL":       "https://ada:s3cret@files.example/simple",
		"AUTH_TOKEN_URL":      "https://ada:s3cret@files.example/k9Zq71x",
		"SECRET_URL":          "https://ada:s3cret@files.example/reset?code=k9Zq71x",
		"SECRET_DATABASE_URL": "postgres://app:s3cret@files.example/app",
		"PRIVATE_KEY_URL":     "https://deploy@files.example/a",
	} {
		w := newHereWorld(t)
		cfg, err := config.Parse(w.a.cfg.Path, fmt.Appendf(nil, "contexts:\n  shop:\n    env:\n      %s: %q\n", name, value))
		if err != nil {
			t.Fatal(err)
		}
		w.a.cfg = cfg
		out := &bytes.Buffer{}
		w.a.stdout, w.a.stderr = out, out
		frame := terminal.Frame{Context: "shop"}
		for _, asJSON := range []bool{false, true} {
			if err := w.a.showContext(frame, asJSON); err != nil {
				t.Fatal(err)
			}
		}
		w.switchTo(frame)
		if err := w.a.showContext(frame, false); err != nil {
			t.Fatal(err)
		}
		for _, lane := range w.a.hereTerminal().Lanes {
			fmt.Fprintln(out, lane.Label, lane.Value, lane.Was, lane.Note)
		}
		if strings.Contains(out.String(), "files.example") || !strings.Contains(out.String(), mask) {
			t.Errorf("%s should be dots only:\n%s", name, out)
		}
	}
}

// Only what is printed changes: history's file records what it always did.
func TestHistoryKeepsTheValueAndPrintsItHidden(t *testing.T) {
	w := newHereWorld(t)
	const value = "postgres://app:Tr0ub4dor@db.example/app"
	w.a.logHistory("use", terminal.Frame{Context: "acme-dev", Set: map[string]string{"env.DATABASE_URL": value, "env.PIP_TOKEN_URL": value}})
	file, err := os.ReadFile(w.a.historyPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"env.DATABASE_URL":"` + value + `"`, `"env.PIP_TOKEN_URL":"••••••"`} {
		if !strings.Contains(string(file), want) {
			t.Errorf("history.jsonl should hold %s:\n%s", want, file)
		}
	}
	for _, args := range [][]string{{}, {"--json"}} {
		out := &bytes.Buffer{}
		w.a.stdout, w.a.stderr = out, out
		cmd := w.a.historyCmd()
		cmd.SetArgs(args)
		cmd.SetOut(out)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); strings.Contains(got, "Tr0ub4dor") || !strings.Contains(got, "postgres://app:••••••@db.example/app") {
			t.Errorf("history %v printed:\n%s", args, got)
		}
	}
}

// A reason is a person's own words, with quotes in them, and history prints it back.
func TestHistoryHidesAPasswordInAReason(t *testing.T) {
	w := newHereWorld(t)
	w.a.logHistory("use", terminal.Frame{Context: "acme-dev",
		Reason: `fix postgres://u:Tr0'ub4"dor@db.example/app and https://f.example/a?token=Tr0ub4dor&page=2`})
	for _, args := range [][]string{{}, {"--json"}} {
		out := &bytes.Buffer{}
		w.a.stdout, w.a.stderr = hiding{out}, hiding{out}
		cmd := w.a.historyCmd()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		got := strings.ReplaceAll(out.String(), `\u0026`, "&")
		if strings.Contains(got, "ub4") || !strings.Contains(got, "?token=••••••&page=2") || !strings.Contains(got, "@db.example/app") {
			t.Errorf("history %v printed:\n%s", args, got)
		}
	}
}

// Only the name tells that some values hold a password. coswitch keeps the names of what it reads, so one
// written as it is, by code that forgot to mask it, comes out hidden all the same.
func TestAValueWrittenAsItIsComesOutHidden(t *testing.T) {
	const bundler, hook, inEnv = "ada:gem-Guard0nly", "https://hooks.example/services/T0Guard0nly", "ada:env-Guard0nly"
	home := t.TempDir()
	config := filepath.Join(home, ".config", "coswitch", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf("contexts:\n  shop:\n    env:\n      BUNDLE_GEMS__GUARD__EXAMPLE: %q\n      GUARD_WEBHOOK_URL: %q\n", bundler, hook)
	if err := os.WriteFile(config, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("COSWITCH_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("BUNDLE_ENVGUARD__EXAMPLE", inEnv)
	terminal, err := os.Create(filepath.Join(home, "terminal"))
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	stderr, stdout := os.Stderr, os.Stdout
	os.Stderr, os.Stdout = terminal, terminal
	defer func() { os.Stderr, os.Stdout = stderr, stdout }()

	a, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.load(); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{bundler, hook, inEnv} {
		fmt.Fprintln(a.stderr, raw)
		fmt.Fprintf(a.stdout, "value: '%s'.\n", raw)
		a.width = 20
		a.reportLine("  " + raw)
		a.width = 0
	}
	written, err := os.ReadFile(terminal.Name())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.ReplaceAll(string(written), "\n", ""); strings.Contains(got, "Guard") || !strings.Contains(got, "ada:••••••") {
		t.Errorf("written as it is:\n%s", written)
	}
}

func TestAPasswordAloneIsMaskedOnlyAsAWord(t *testing.T) {
	got := hideBare("python python,cpython python3 (python) 'python'", []string{"python", "abc"})
	if want := "•••••• ••••••,cpython python3 (••••••) '••••••'"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// What another program said may stand in coswitch's own words too, as in the command it quotes: the password
// is masked where the program said it.
func TestAPasswordIsMaskedInTheOtherProgramsWords(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COSWITCH_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	a, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	settings := config.Settings{"env.DB": "postgres://app:Barepw77@db.example/app"}
	p := &plan{raw: settings, settings: settings, reg: a.reg, input: &plugins.Input{}}
	said := "no Barepw77 here"
	foreign := &plugins.ForeignError{Before: "t: `echo " + said + "` failed: ", Said: said, After: "\nname one instead"}
	got := a.scrub(p, fmt.Errorf("client-a: %w", foreign)).Error()
	if want := "client-a: " + foreign.Before + "no •••••• here" + foreign.After; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
