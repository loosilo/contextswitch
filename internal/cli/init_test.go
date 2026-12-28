package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

func initCommand(t *testing.T, home, input string, args ...string) (string, error) {
	t.Helper()
	putCurrentBinaryOnPath(t)
	var out bytes.Buffer
	a := &app{home: home, stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil), goos: "linux",
		world: plugins.World{StateDir: stateDir(home)}}
	cmd := a.commands()
	cmd.SetIn(strings.NewReader(input))
	cmd.SetArgs(append([]string{"init"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestInitRoundTrip(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		for _, original := range []string{"", "# my settings\n", "# no final newline", "# CRLF\r\n\r\n"} {
			t.Run(shell+original, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("SHELL", "/bin/"+shell)
				t.Setenv("COSWITCH_SHELL", "")
				t.Setenv("ZDOTDIR", "")
				t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
				rc := filepath.Join(home, "."+shell+"rc")
				if err := os.WriteFile(rc, []byte(original), 0640); err != nil {
					t.Fatal(err)
				}
				for i := 0; i < 2; i++ {
					if out, err := initCommand(t, home, "y\n"); err != nil {
						t.Fatalf("%s: %v", out, err)
					}
				}
				if got := contents(t, holdFile(home)); got != "commits\n" {
					t.Errorf("a new home's choice is %q", got)
				}
				data, _ := os.ReadFile(rc)
				line := `eval "$(coswitch init ` + shell + `)" # added by coswitch`
				if strings.Count(string(data), line) != 1 {
					t.Fatalf("rc: %q", data)
				}
				info, _ := os.Stat(rc)
				if info.Mode().Perm() != 0640 {
					t.Fatal("mode changed")
				}
				if out, err := initCommand(t, home, "", "--uninstall"); err != nil {
					t.Fatalf("%s: %v", out, err)
				}
				data, _ = os.ReadFile(rc)
				if string(data) != original {
					t.Fatalf("got %q, want %q", data, original)
				}
			})
		}
	}
}

func TestInitDeclineAndEOFLeaveFileUntouched(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("ZDOTDIR", "")
	for _, input := range []string{"n\n", ""} {
		home := t.TempDir()
		_, err := initCommand(t, home, input)
		if input == "" && err == nil {
			t.Fatal("EOF accepted as consent")
		}
		if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
			t.Fatal("rc created without consent")
		}
	}
}

func TestInitPrinterDoesNotEditFiles(t *testing.T) {
	home := t.TempDir()
	out, err := initCommand(t, home, "", "bash")
	if err != nil || !strings.Contains(out, "coswitch()") {
		t.Fatalf("%s: %v", out, err)
	}
	entries, _ := os.ReadDir(home)
	if len(entries) != 0 {
		t.Fatal("printer wrote files")
	}
}

func TestInitUsesZdotdirSymlinkAndKeepsUnmarkedLine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("ZDOTDIR", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	target := filepath.Join(home, "dotfile")
	original := `eval "$(coswitch init zsh)"` + "\n# custom\n"
	if err := os.WriteFile(target, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(home, ".zshrc")
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "y\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "", "--uninstall"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(rc); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	if data, _ := os.ReadFile(target); string(data) != original {
		t.Fatalf("got %q", data)
	}
}

func TestInitCannotSaveReceiptKeepsRC(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	blocked := filepath.Join(home, "blocked")
	if err := os.WriteFile(blocked, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", blocked)
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "y\n"); err == nil {
		t.Fatal("accepted unwritable receipt")
	}
	if data, _ := os.ReadFile(rc); string(data) != "original" {
		t.Fatalf("got %q", data)
	}
}

func TestInitWriteFailureKeepsRC(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("COSWITCH_SHELL", "")
	dir := filepath.Join(home, "dotfiles")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(dir, ".zshrc")
	if err := os.WriteFile(rc, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", dir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	if _, err := initCommand(t, home, "y\n"); err == nil {
		t.Fatal("accepted denied rc write")
	}
	if data, _ := os.ReadFile(rc); string(data) != "original" {
		t.Fatalf("got %q", data)
	}
}

func TestUninstallKeepsLaterEdits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("# original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "y\n"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("# later edit\n")...)
	if err := os.WriteFile(rc, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "", "--uninstall"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(rc)
	if string(data) != "# original\n# later edit\n" {
		t.Fatalf("later edits changed: %q", data)
	}
}

type editOnRead struct{ path string }

func (r editOnRead) Read(p []byte) (int, error) {
	if err := os.WriteFile(r.path, []byte("# edited while deciding\n"), 0600); err != nil {
		return 0, err
	}
	return copy(p, "y\n"), nil
}

func TestInitRefusesAnEditMadeWhileConfirming(t *testing.T) {
	putCurrentBinaryOnPath(t)
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("# original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), home: home, stdout: &out, stderr: &out}
	cmd := a.initCmd()
	cmd.SetIn(editOnRead{rc})
	if err := cmd.Execute(); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	if data, _ := os.ReadFile(rc); string(data) != "# edited while deciding\n" {
		t.Fatalf("lost edit: %q", data)
	}
}

func TestInitNewRCThroughSymlinkedDirectory(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "real")
	link := filepath.Join(home, "linked")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("ZDOTDIR", link)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	if _, err := initCommand(t, home, "y\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "", "--uninstall"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".zshrc")); !os.IsNotExist(err) {
		t.Fatal("new rc left behind")
	}
}

func TestInitAcceptsAnswerWithoutFinalNewline(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	if _, err := initCommand(t, home, "y"); err != nil {
		t.Fatal(err)
	}
}

func TestInitRespectsReadOnlyRC(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("# managed"), 0400); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "y\n"); err == nil {
		t.Fatal("replaced read-only rc")
	}
}

func TestInitRefusesAnotherBinaryOnPath(t *testing.T) {
	home := t.TempDir()
	otherCoswitchOnPath(t)
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("# original"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), home: home, stdout: &out, stderr: &out}
	cmd := a.initCmd()
	cmd.SetArgs([]string{})
	cmd.SetIn(strings.NewReader("y\n"))
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "export PATH=") {
		t.Fatalf("wanted PATH repair, got %v, %s", err, out.String())
	}
	if data, _ := os.ReadFile(rc); string(data) != "# original" {
		t.Fatalf("rc changed: %q", data)
	}
}

func otherCoswitchOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "coswitch"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

func putCurrentBinaryOnPath(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bin, "coswitch")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestInitRecognizesREADMEPasteAndUninstallKeepsIt(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		for _, ending := range []string{"", "\n", "\r\n"} {
			t.Run(shell+fmt.Sprintf("%q", ending), func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("SHELL", "/bin/"+shell)
				t.Setenv("COSWITCH_SHELL", "")
				t.Setenv("ZDOTDIR", home)
				t.Setenv("XDG_STATE_HOME", home+"/state")
				rc := filepath.Join(home, "."+shell+"rc")
				original := `eval "$(coswitch init ` + shell + `)"` + ending
				if err := os.WriteFile(rc, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
				a := &app{reg: plugins.NewRegistry(nil), home: home}
				if ok, description, _ := a.rcCheck(); !ok {
					t.Fatalf("README line missing: %s", description)
				}
				for i := 0; i < 2; i++ {
					out, err := initCommand(t, home, "")
					if err != nil || !strings.Contains(out, "already present") {
						t.Fatalf("%v: %s", err, out)
					}
					data, err := os.ReadFile(rc)
					if err != nil || string(data) != original {
						t.Fatalf("rc changed: %q (%v)", data, err)
					}
				}
				if out, err := initCommand(t, home, "", "--uninstall"); err != nil || !strings.Contains(out, "hand-written line kept") {
					t.Fatalf("%v: %s", err, out)
				}
				data, err := os.ReadFile(rc)
				if err != nil || string(data) != original {
					t.Fatalf("handwritten rc removed: %q (%v)", data, err)
				}
			})
		}
	}
}

func TestInitWarnsBashLoginUsers(t *testing.T) {
	for _, profile := range []string{".bash_profile", ".profile"} {
		t.Run(profile, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("SHELL", "/bin/bash")
			t.Setenv("COSWITCH_SHELL", "")
			t.Setenv("XDG_STATE_HOME", home+"/state")
			if err := os.WriteFile(filepath.Join(home, profile), []byte("# my login settings\n"), 0600); err != nil {
				t.Fatal(err)
			}
			out, err := initCommand(t, home, "y\n")
			if err != nil || !strings.Contains(out, "bash login shells") || !strings.Contains(out, profile) || !strings.Contains(out, "source ~/.bashrc") {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}

func TestUnsupportedShellHasOneMessage(t *testing.T) {
	t.Setenv("SHELL", "fish")
	t.Setenv("COSWITCH_SHELL", "")
	_, explicit := initCommand(t, t.TempDir(), "", "fish")
	_, detected := initCommand(t, t.TempDir(), "")
	if explicit == nil || detected == nil || explicit.Error() != detected.Error() {
		t.Fatalf("explicit=%v detected=%v", explicit, detected)
	}
}

func TestInitPathRefusalNamesToolOnce(t *testing.T) {
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	otherCoswitchOnPath(t)
	a := &app{reg: plugins.NewRegistry(nil), home: t.TempDir()}
	cmd := a.initCmd()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil || strings.Contains("coswitch: "+err.Error(), "coswitch: coswitch") || !strings.Contains(err.Error(), "run this, and add it to ~/.bashrc") {
		t.Fatalf("%v", err)
	}
}

func TestUninstallRemovesOnlyManagedLineBesideREADMEPaste(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("XDG_STATE_HOME", home+"/state")
	plain := `eval "$(coswitch init bash)"` + "\n"
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte(plain+initLine("bash")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{reg: plugins.NewRegistry(nil), home: home}
	if ok, _, fix := a.rcCheck(); ok || fix != "coswitch init --uninstall && coswitch init" {
		t.Fatalf("duplicate line not repairable: %v %s", ok, fix)
	}
	if out, err := initCommand(t, home, "", "--uninstall"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(rc)
	if err != nil || string(data) != plain {
		t.Fatalf("handwritten line changed: %q (%v)", data, err)
	}
}

func TestInitWritesThroughDotfileSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("ZDOTDIR", home)
	t.Setenv("XDG_STATE_HOME", home+"/state")
	target := filepath.Join(home, "dotfile")
	rc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(target, []byte("# custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	if _, err := initCommand(t, home, "y\n"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); !strings.Contains(string(data), initLine("zsh")) {
		t.Fatalf("target not edited: %q", data)
	}
	if info, err := os.Lstat(rc); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	if _, err := initCommand(t, home, "", "--uninstall"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); string(data) != "# custom" {
		t.Fatalf("target not restored: %q", data)
	}
}

func TestInitRecognizesHandwrittenForms(t *testing.T) {
	forms := []struct{ name, line string }{
		{"trailing comment", `eval "$(coswitch init zsh)" # my setup`},
		{"extra spaces", `  eval   "$( coswitch   init   zsh )"  `},
		{"single quotes", `eval "$('coswitch' 'init' 'zsh')"`},
		{"absolute path", `eval "$(/opt/bin/coswitch init zsh)"`},
		{"tilde path", `eval "$(~/.local/bin/coswitch init zsh)"`},
		{"HOME path", `eval "$("$HOME/.local/bin/coswitch" init zsh)"`},
		{"source process substitution", `source <(coswitch init zsh)`},
	}
	for _, tt := range forms {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("SHELL", "/bin/zsh")
			t.Setenv("COSWITCH_SHELL", "")
			t.Setenv("ZDOTDIR", home)
			t.Setenv("XDG_STATE_HOME", home+"/state")
			rc := filepath.Join(home, ".zshrc")
			original := tt.line + "\n"
			if err := os.WriteFile(rc, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if out, err := initCommand(t, home, ""); err != nil || !strings.Contains(out, "already present") {
					t.Fatalf("%v: %s", err, out)
				}
			}
			if ok, description, _ := (&app{reg: plugins.NewRegistry(nil), home: home}).rcCheck(); !ok {
				t.Fatal(description)
			}
			if _, err := initCommand(t, home, "", "--uninstall"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(rc)
			if err != nil || string(data) != original {
				t.Fatalf("handwritten line changed: %q (%v)", data, err)
			}
		})
	}
}

func TestInitAndDoctorOnlyWarnWhenBashrcIsNotSourced(t *testing.T) {
	for _, profile := range []string{".bash_profile", ".profile"} {
		for _, line := range []string{`source ~/.bashrc`, `. "$HOME/.bashrc"`, `if [ -f ~/.bashrc ]; then . ~/.bashrc; fi`} {
			t.Run(profile+line, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("SHELL", "/bin/bash")
				t.Setenv("COSWITCH_SHELL", "")
				t.Setenv("XDG_STATE_HOME", home+"/state")
				if err := os.WriteFile(filepath.Join(home, profile), []byte(line+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				out, err := initCommand(t, home, "y\n")
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out, "bash login shells") {
					t.Fatalf("wrong warning: %s", out)
				}
				_, description, fix := (&app{reg: plugins.NewRegistry(nil), home: home}).functionCheck()
				if strings.Contains(description, "bash login shells") || strings.Contains(fix, "printf") {
					t.Fatalf("wrong doctor repair: %s %s", description, fix)
				}
			})
		}
	}
}

func TestInitMessagesKeepLogicalRCPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("ZDOTDIR", home)
	t.Setenv("XDG_STATE_HOME", home+"/state")
	target := filepath.Join(t.TempDir(), "actual-rc")
	rc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(target, []byte("# original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, nil, {"--uninstall"}, {"--uninstall"}} {
		out, err := initCommand(t, home, "y\n", args...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "~/.zshrc") || strings.Contains(out, target) {
			t.Fatalf("wrong display path: %s", out)
		}
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "# original" {
		t.Fatalf("target changed: %q (%v)", data, err)
	}
}

// A line guarded by a lookup is the person's own: init leaves the file alone rather than add a second line.
func TestInitKeepsAGuardedLineAndAddsNoSecond(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("SHELL", "/bin/"+shell)
			t.Setenv("COSWITCH_SHELL", "")
			t.Setenv("ZDOTDIR", "")
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			original := `[ -x "$(command -v coswitch)" ] && eval "$(coswitch init ` + shell + `)"` + "\n"
			rc := filepath.Join(home, "."+shell+"rc")
			if err := os.WriteFile(rc, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			out, err := initCommand(t, home, "y\n")
			if err != nil || !strings.Contains(out, "already present") {
				t.Fatalf("%v: %s", err, out)
			}
			if data, _ := os.ReadFile(rc); string(data) != original {
				t.Fatalf("rc changed: %q", data)
			}
		})
	}
}

func TestContextsHomeChoiceAndExistingFiles(t *testing.T) {
	for _, choice := range []string{"", "~/dot files/Orin's contexts"} {
		t.Run(choice, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			var out bytes.Buffer
			a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
			if err := a.chooseContexts(choice); err != nil {
				t.Fatal(err)
			}
			path := config.DefaultPath(home)
			want := filepath.Join(config.Dir(home), "config.yaml")
			if choice != "" {
				want = filepath.Join(home, "dot files", "Orin's contexts", "config.yaml")
			}
			if path != want {
				t.Fatalf("got %s, want %s", path, want)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := config.Load(path); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			if err := a.ensureContextsFile(); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, after) || out.Len() != 0 {
				t.Fatalf("second run changed config: %s %v", out.String(), err)
			}
		})
	}
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("COSWITCH_CONFIG", "")
			path := filepath.Join(config.Dir(home), "config.yaml")
			if explicit {
				path = filepath.Join(home, "own.yaml")
				t.Setenv("COSWITCH_CONFIG", path)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			original := []byte("# kept verbatim\ncontexts:\n  orin: {}\n")
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
			if err := a.ensureContextsFile(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(original, got) || out.Len() != 0 {
				t.Fatalf("existing file changed: %s %v", out.String(), err)
			}
		})
	}
}

func TestContextsHomeFailuresKeepExistingData(t *testing.T) {
	for _, scenario := range []string{"other-contexts", "file-parent-is-file", "invalid-config", "existing-config", "link-blocked"} {
		t.Run(scenario, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			target := filepath.Join(home, "dotfiles")
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(target, "config.yaml")
			original := []byte("# kept\ncontexts:\n  orin-lab: {}\n")
			input := target
			switch scenario {
			case "other-contexts":
				own := filepath.Join(config.Dir(home), "config.yaml")
				if err := os.MkdirAll(filepath.Dir(own), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(own, []byte("contexts:\n  mine: {}\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "file-parent-is-file":
				input = path + "/nested"
			case "invalid-config":
				original = []byte("contexts: [invalid]\n")
			case "link-blocked":
				if err := os.WriteFile(filepath.Join(home, ".config"), []byte("kept"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
			err := a.chooseContexts(input)
			if (err == nil) != (scenario == "existing-config") {
				t.Fatalf("unexpected result %v", err)
			}
			got, readErr := os.ReadFile(path)
			if readErr != nil || !bytes.Equal(original, got) {
				t.Fatalf("existing data changed: %q %v", got, readErr)
			}
			own := filepath.Join(config.Dir(home), "config.yaml")
			switch scenario {
			case "existing-config":
			case "other-contexts":
				if data, err := os.ReadFile(own); err != nil || string(data) != "contexts:\n  mine: {}\n" {
					t.Fatalf("own contexts changed: %q %v", data, err)
				}
			default:
				if _, err := os.Lstat(own); err == nil {
					t.Fatal("failed choice was remembered")
				}
			}
		})
	}
}

func TestContextsHomeExpandsHomeSpellings(t *testing.T) {
	for _, spelling := range []string{"$HOME/dotfiles/coswitch", "${HOME}/dotfiles/coswitch", "~/dotfiles/coswitch", "absolute"} {
		t.Run(spelling, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Chdir(t.TempDir())
			want := filepath.Join(home, "dotfiles", "coswitch", "config.yaml")
			input := spelling
			if input == "absolute" {
				input = filepath.Dir(want)
			}
			var out bytes.Buffer
			a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
			if err := a.chooseContexts(input); err != nil {
				t.Fatal(err)
			}
			if got := config.DefaultPath(home); got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
			if cfg, err := config.Load(want); err != nil || !cfg.Exists {
				t.Fatalf("chosen file missing: %v", err)
			}
		})
	}
}

func TestContextsHomeRejectsRelativeFoldersWithoutWriting(t *testing.T) {
	for _, input := range []string{"dotfiles/coswitch", ".", "../coswitch", "$OTHER/coswitch", "$HOMEother/coswitch"} {
		t.Run(input, func(t *testing.T) {
			home, cwd := t.TempDir(), t.TempDir()
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Chdir(cwd)
			var out bytes.Buffer
			a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
			err := a.chooseContexts(input)
			if err == nil || !strings.Contains(err.Error(), "absolute path") {
				t.Fatalf("got %v", err)
			}
			for _, dir := range []string{home, cwd} {
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 0 {
					t.Fatalf("wrote files before refusing %s: %v %v", dir, entries, err)
				}
			}
		})
	}
}

func TestContextsHomeUsesFolderOfFileAnswer(t *testing.T) {
	for _, name := range []string{"config.yaml", "contexts.yml", "notes"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			dir := filepath.Join(home, "dotfiles", "coswitch")
			input := filepath.Join(dir, name)
			if name == "notes" {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(input, []byte("kept"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
			if err := a.chooseContexts(input); err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(dir, "config.yaml")
			if got := config.DefaultPath(home); got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
			cfg, err := config.Load(want)
			if err != nil || !cfg.Exists {
				t.Fatalf("config missing: %v", err)
			}
			if name == "notes" {
				data, err := os.ReadFile(input)
				if err != nil || string(data) != "kept" {
					t.Fatalf("existing file changed: %q %v", data, err)
				}
			}
		})
	}
}

func TestContextsHomeRelativeHintUsesAnswer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("COSWITCH_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out}
	err := a.chooseContexts("dotfiles/cs")
	if err == nil || !strings.Contains(err.Error(), "~/dotfiles/cs") {
		t.Fatalf("hint does not use answer: %v", err)
	}
}
