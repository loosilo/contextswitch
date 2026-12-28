package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func commandApp(t *testing.T) (*app, *bytes.Buffer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("COSWITCH_CONFIG", path)
	data := "contexts:\n  staging:\n    env: {A: old}\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return &app{home: filepath.Dir(path), cfg: cfg, reg: plugins.NewRegistry(nil), state: &terminal.State{Frame: terminal.Frame{Context: "staging", Set: map[string]string{"env.A": "new"}}}, stderr: out, stdout: out, lookup: func(string) (string, bool) { return "", false }}, out, data
}

func TestCommandSuggestions(t *testing.T) {
	a, _, _ := commandApp(t)
	root := a.commands()
	root.SetArgs([]string{"shw"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "show") {
		t.Fatalf("suggestion: %v", err)
	}
	_, err := a.findContext("stagign")
	if err == nil || !strings.Contains(err.Error(), "Did you mean staging?") {
		t.Fatalf("context suggestion: %v", err)
	}
}

func TestSaveDryRun(t *testing.T) {
	for _, name := range []string{"", "new context"} {
		t.Run(name, func(t *testing.T) {
			a, out, original := commandApp(t)
			cmd := a.saveCmd()
			args := []string{"--dry-run"}
			if name != "" {
				args = append(args, name)
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != original || a.state.Set["env.A"] != "new" {
				t.Fatal("preview changed saved or terminal state")
			}
			if !strings.Contains(out.String(), "new") || !strings.Contains(out.String(), "Would") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestEditDryRun(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "missing"}[missing], func(t *testing.T) {
			a, out, original := commandApp(t)
			path := a.cfg.Path
			if missing {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			editor := filepath.Join(t.TempDir(), "editor")
			if err := os.WriteFile(editor, []byte("#!/bin/sh\nprintf 'contexts: {staging: {env: {A: new}}}\\n' > \"$1\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("VISUAL", terminal.Quote(editor))
			cmd := a.editCmd()
			cmd.SetArgs([]string{"--dry-run"})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if missing {
				if !os.IsNotExist(err) {
					t.Fatalf("created config: %v", err)
				}
			} else if err != nil || string(data) != original {
				t.Fatalf("changed config: %s %v", data, err)
			}
			if !strings.Contains(out.String(), "Would") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestFailedSignInNeedsAuthentication(t *testing.T) {
	a, out, _ := commandApp(t)
	err := a.signIn([]plugins.Login{{About: "sign in to test", Run: func() error { return os.ErrPermission }}})
	var status exitError
	if !errors.As(err, &status) || status != 4 {
		t.Fatalf("got %v, want exit 4", err)
	}
	if !strings.Contains(out.String(), "permission denied") {
		t.Fatal(out.String())
	}
}

func TestSaveWithoutShellKeepsConfig(t *testing.T) {
	a, _, original := commandApp(t)
	t.Setenv("COSWITCH_SHELL", "")
	cmd := a.saveCmd()
	cmd.SetArgs([]string{"--yes"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("save without shell succeeded")
	}
	data, err := os.ReadFile(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("save changed config before checking shell: %s", data)
	}
}

// Without the shell function, use cannot switch: it says so before asking a production context's
// reason, rather than taking a reason it will not use.
func TestUseWithoutShellSaysSoBeforeAskingWhy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg, err := config.Parse(path, []byte("contexts:\n  production: {confirm: true, env: {A: prod}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	a := &app{home: filepath.Dir(path), cfg: cfg, reg: plugins.NewRegistry(nil), state: &terminal.State{}, stderr: out, stdout: out}
	t.Setenv("COSWITCH_SHELL", "")
	err = a.use("production", nil, "")
	if err == nil || !strings.Contains(err.Error(), "has not loaded coswitch's shell function") {
		t.Fatalf("use without the shell function: %v", err)
	}
	if strings.Contains(out.String()+err.Error(), "asks why") {
		t.Fatalf("asked why before saying the shell function is missing:\n%s%v", out, err)
	}
}

func TestMarkerColorUsesStderrAndNoColor(t *testing.T) {
	tty, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	defer slave.Close()
	read, pipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer pipe.Close()
	saved := os.Stderr
	defer func() { os.Stderr = saved }()
	t.Setenv("TERM", "xterm-256color")
	for _, tt := range []struct {
		name    string
		stderr  *os.File
		noColor string
		color   bool
	}{
		{"tty", slave, "", true}, {"pipe", pipe, "", false}, {"no color", slave, "1", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			os.Stderr = tt.stderr
			t.Setenv("NO_COLOR", tt.noColor)
			a, err := newApp()
			if err != nil {
				t.Fatal(err)
			}
			old, next := "old", "new"
			for _, c := range []terminal.Change{{Name: "A", New: &next}, {Name: "A", Old: &old}, {Name: "A", Old: &old, New: &next}} {
				line := a.changeLine(c, "A")
				if strings.Contains(line, "\x1b[") != tt.color {
					t.Fatalf("unexpected color: %q", line)
				}
			}
		})
	}
}

func TestEditFailureKeepsOriginal(t *testing.T) {
	for _, tt := range []struct {
		name, body, kept string
	}{
		{name: "editor stops before writing", body: "exit 1"},
		{name: "editor stops after writing", body: "printf 'contexts: {}' > \"$1\"; exit 1", kept: "contexts: {}"},
		{name: "edit does not parse", body: "printf 'contexts: [' > \"$1\"", kept: "contexts: ["},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, out, original := commandApp(t)
			path := a.cfg.Path
			editor := filepath.Join(t.TempDir(), "editor")
			if err := os.WriteFile(editor, []byte("#!/bin/sh\n"+tt.body+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("VISUAL", terminal.Quote(editor))
			cmd := a.editCmd()
			cmd.SetArgs([]string{"--yes"})
			err := cmd.Execute()
			if err == nil {
				t.Fatal("bad editor succeeded")
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil || string(data) != original {
				t.Fatalf("original lost: %s %v", data, readErr)
			}
			copies, globErr := filepath.Glob(filepath.Join(filepath.Dir(path), ".edit-*.yaml"))
			if globErr != nil {
				t.Fatal(globErr)
			}
			if tt.kept == "" {
				if len(copies) != 0 {
					t.Fatalf("unchanged editor copy was kept: %v", copies)
				}
				return
			}
			if len(copies) != 1 {
				t.Fatalf("expected one kept edit, got %v", copies)
			}
			if !strings.Contains(err.Error(), "your edit is in "+a.short(copies[0])) {
				t.Fatalf("missing recovery path: %v (%s)", err, out.String())
			}
			kept, readErr := os.ReadFile(copies[0])
			if readErr != nil || string(kept) != tt.kept {
				t.Fatalf("kept edit = %q, want %q (%v)", kept, tt.kept, readErr)
			}
		})
	}
}

func TestUniquePrefixesSwitchToTheMatchedContext(t *testing.T) {
	a, _, _ := commandApp(t)
	cfg, err := config.Parse("config.yaml", []byte("contexts: {acme-dev: {}, acme-prod: {}, dev: {}, devops: {}}"))
	if err != nil {
		t.Fatal(err)
	}
	a.cfg = cfg
	for typed, want := range map[string]string{"acme-p": "acme-prod", "devo": "devops"} {
		got, err := a.findContext(typed)
		if err != nil || got != want {
			t.Fatalf("%s: %s %v", typed, got, err)
		}
	}
}

func TestDiscoverFailedSignInNeedsAuthentication(t *testing.T) {
	a, _, _ := commandApp(t)
	a.world = plugins.World{Home: a.home, ConfDir: t.TempDir(), StateDir: t.TempDir()}
	bin := t.TempDir()
	if err := os.Symlink("/usr/bin/false", filepath.Join(bin, "aws")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	dir := filepath.Join(a.home, ".aws")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte("[sso-session acme]\nsso_start_url = https://acme.example/start\nsso_region = eu-west-1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := a.discover(discoverOpts{asJSON: true})
	var status exitError
	if !errors.As(err, &status) || status != 4 {
		t.Fatalf("got %v, want exit 4", err)
	}
}

func TestUniquePrefixWorksAtEveryLength(t *testing.T) {
	a, _, _ := commandApp(t)
	for length := 1; length <= len("staging"); length++ {
		name := "staging"[:length]
		t.Run(name, func(t *testing.T) {
			got, err := a.findContext(name)
			if err != nil || got != "staging" {
				t.Fatalf("findContext(%q) = %q, %v", name, got, err)
			}
		})
	}
}

func TestUnknownContextExplainsHowToFindNames(t *testing.T) {
	a, _, _ := commandApp(t)
	_, err := a.findContext("nope")
	if err == nil || !strings.Contains(err.Error(), "coswitch list") {
		t.Fatalf("missing next step: %v", err)
	}
}

func TestListAndStatusReportMissingSavedContextsTarget(t *testing.T) {
	for _, args := range [][]string{{"list"}, {"status"}, {"list", "--json"}, {"status", "--json"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			path := filepath.Join(home, "dotfiles", "coswitch", "config.yaml")
			if err := os.MkdirAll(config.Dir(home), 0700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(config.Dir(home), "config.yaml")
			if err := os.Symlink(path, link); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			a := &app{home: home, stdout: &out, stderr: &out, state: &terminal.State{}, reg: plugins.NewRegistry(nil)}
			cmd := a.commands()
			cmd.SetArgs(args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "~/dotfiles/coswitch/config.yaml") || !strings.Contains(err.Error(), "missing") || !strings.Contains(err.Error(), "coswitch doctor") {
				t.Fatalf("missing saved-link diagnostic: %v; output %s", err, out.String())
			}
			if out.Len() != 0 {
				t.Fatalf("misleading successful output: %s", out.String())
			}
			target, err := os.Readlink(link)
			if err != nil || target != path {
				t.Fatalf("saved choice changed: %s %v", target, err)
			}
		})
	}
}
