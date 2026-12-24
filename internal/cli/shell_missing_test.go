package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// shellMissingErrors runs each command that needs the shell function in a terminal without it:
// the picker, use with a name, and save.
func shellMissingErrors(t *testing.T, a *app) map[string]error {
	t.Helper()
	t.Setenv("COSWITCH_SHELL", "")
	save := a.saveCmd()
	save.SilenceUsage, save.SilenceErrors = true, true
	save.SetArgs([]string{"--yes"})
	return map[string]error{
		"picker": a.here(""),
		"use":    a.use("staging", nil, ""),
		"save":   save.Execute(),
	}
}

func shellMissingApp(t *testing.T, shell, rc string, writeRC bool) *app {
	t.Helper()
	a, _, _ := commandApp(t)
	t.Setenv("SHELL", "/bin/"+shell)
	t.Setenv("ZDOTDIR", "")
	if writeRC {
		if err := os.WriteFile(filepath.Join(a.home, "."+shell+"rc"), []byte(rc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if shell == "bash" { // the login shell of macOS Terminal reads this file, not ~/.bashrc
		profile := "[ -r \"$HOME/.bashrc\" ] && . \"$HOME/.bashrc\"\n"
		if err := os.WriteFile(filepath.Join(a.home, ".bash_profile"), []byte(profile), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

// A terminal opened before `coswitch init` ran has not read the shell file. When that file holds
// coswitch's line, pasting it again would add it twice: the next step is a new terminal.
func TestMissingFunctionWithLineInShellFileSaysOpenANewTerminal(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		lines := map[string]string{
			"marked line from init":      initLine(shell) + "\n",
			"README line":                `eval "$(coswitch init ` + shell + `)"` + "\n",
			"README line, CRLF":          `eval "$(coswitch init ` + shell + `)"` + "\r\n",
			"README line, no newline":    `eval "$(coswitch init ` + shell + `)"`,
			"source form":                `source <(coswitch init ` + shell + `)` + "\n",
			"absolute path":              `eval "$(/opt/homebrew/bin/coswitch init ` + shell + `)"` + "\n",
			"path under $HOME":           `eval "$($HOME/.local/bin/coswitch init ` + shell + `)"` + "\n",
			"among the user's own lines": "export EDITOR=vi\n" + `eval "$(coswitch init ` + shell + `)"` + "\nalias k=kubectl\n",
			"guarded by a lookup":        `[ -x "$(command -v coswitch)" ] && eval "$(coswitch init ` + shell + `)"` + "\n",
			"guarded by command -v":      `command -v coswitch >/dev/null 2>&1 && eval "$(coswitch init ` + shell + `)"` + "\n",
		}
		for name, rc := range lines {
			t.Run(shell+"/"+name, func(t *testing.T) {
				a := shellMissingApp(t, shell, rc, true)
				for command, err := range shellMissingErrors(t, a) {
					if err == nil {
						t.Fatalf("%s without the function succeeded", command)
					}
					msg := err.Error()
					if !strings.Contains(msg, "open a new terminal") || !strings.Contains(msg, "~/."+shell+"rc") {
						t.Errorf("%s: want a new terminal and the file's name, got:\n%s", command, msg)
					}
					if strings.Contains(msg, "eval") || strings.Contains(msg, "coswitch init") {
						t.Errorf("%s: says to add the line again:\n%s", command, msg)
					}
				}
			})
		}
	}
}

// macOS Terminal starts bash as a login shell, which reads ~/.bash_profile and not ~/.bashrc. When
// that file does not load ~/.bashrc, a new terminal never loads the function, so "open a new
// terminal" would send the person round in a circle: coswitch doctor has the repair.
func TestMissingFunctionBashLoginShellNotLoadingBashrcPointsToDoctor(t *testing.T) {
	profiles := map[string]string{
		"no profile":                    "",
		".bash_profile of other lines":  "export EDITOR=vi\n",
		".bash_profile, source in text": "# source ~/.bashrc\n",
		".profile of other lines":       "export EDITOR=vi\n",
	}
	for name, profile := range profiles {
		t.Run(name, func(t *testing.T) {
			a := shellMissingApp(t, "bash", initLine("bash")+"\n", true)
			os.Remove(filepath.Join(a.home, ".bash_profile"))
			if profile != "" {
				file := ".bash_profile"
				if strings.HasPrefix(name, ".profile") {
					file = ".profile"
				}
				if err := os.WriteFile(filepath.Join(a.home, file), []byte(profile), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for command, err := range shellMissingErrors(t, a) {
				if err == nil {
					t.Fatalf("%s without the function succeeded", command)
				}
				msg := err.Error()
				if !strings.Contains(msg, "run `coswitch doctor`") || !strings.Contains(msg, "~/.bashrc has coswitch's line") {
					t.Errorf("%s: want the doctor and the file's name, got:\n%s", command, msg)
				}
				if strings.Contains(msg, "already has") || strings.Contains(msg, "eval") {
					t.Errorf("%s: sends a login shell to open a new terminal:\n%s", command, msg)
				}
			}
		})
	}
}

// With a line in a shell file that a login shell loads, a new terminal is still the step.
func TestMissingFunctionBashProfileLoadingBashrcSaysOpenANewTerminal(t *testing.T) {
	a := shellMissingApp(t, "bash", initLine("bash")+"\n", true)
	for command, err := range shellMissingErrors(t, a) {
		if err == nil || !strings.Contains(err.Error(), "open a new terminal") || strings.Contains(err.Error(), "doctor") {
			t.Errorf("%s: %v", command, err)
		}
	}
}

// With $SHELL unset, as in most containers, the person is told that, not that shell "." is unsupported.
func TestMissingFunctionWithoutShellVariableSaysSo(t *testing.T) {
	a := shellMissingApp(t, "zsh", "", false)
	t.Setenv("SHELL", "")
	for command, err := range shellMissingErrors(t, a) {
		if err == nil || !strings.Contains(err.Error(), "$SHELL is not set") || strings.Contains(err.Error(), `"."`) {
			t.Errorf("%s: %v", command, err)
		}
	}
	if out, err := initCommand(t, a.home, "y\n"); err == nil || !strings.Contains(err.Error(), "$SHELL is not set") {
		t.Errorf("init: %v\n%s", err, out)
	}
}

// With no line in the shell file, a new terminal would change nothing: `coswitch init` is the step.
func TestMissingFunctionWithoutLineInShellFileSaysRunInit(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		other := map[string]string{"zsh": "bash", "bash": "zsh"}[shell]
		files := map[string]*string{
			"no file":                  nil,
			"empty file":               ptr(""),
			"the user's own lines":     ptr("export EDITOR=vi\n"),
			"line commented out":       ptr(`# eval "$(coswitch init ` + shell + `)"` + "\n"),
			"line inside an echo":      ptr(`echo 'eval "$(coswitch init ` + shell + `)"'` + "\n"),
			"the other shell's line":   ptr(`eval "$(coswitch init ` + other + `)"` + "\n"),
			"another tool's init line": ptr(`eval "$(/opt/bin/other init ` + shell + `)"` + "\n"),
		}
		for name, rc := range files {
			t.Run(shell+"/"+name, func(t *testing.T) {
				a := shellMissingApp(t, shell, deref(rc), rc != nil)
				for command, err := range shellMissingErrors(t, a) {
					if err == nil {
						t.Fatalf("%s without the function succeeded", command)
					}
					msg := err.Error()
					if !strings.Contains(msg, "run `coswitch init`") || !strings.Contains(msg, "~/."+shell+"rc") {
						t.Errorf("%s: want `coswitch init` and the file's name, got:\n%s", command, msg)
					}
					if strings.Contains(msg, "eval") {
						t.Errorf("%s: gives a line to paste:\n%s", command, msg)
					}
				}
			})
		}
	}
}

// The terminal where init has just run: the first message says to run init, init adds its line, and
// from then on, as on a second init run, the message says to open a new terminal.
func TestMissingFunctionMessageFollowsInit(t *testing.T) {
	a := shellMissingApp(t, "zsh", "", false)
	t.Setenv("XDG_STATE_HOME", filepath.Join(a.home, "state"))
	if err := shellMissingErrors(t, a)["use"]; err == nil || !strings.Contains(err.Error(), "run `coswitch init`") {
		t.Fatalf("before init: %v", err)
	}
	for i, wantOut := range []string{"added", "already present"} {
		out, err := initCommand(t, a.home, "y\n")
		if err != nil || !strings.Contains(out, wantOut) {
			t.Fatalf("init run %d: %v\n%s", i+1, err, out)
		}
		for command, err := range shellMissingErrors(t, a) {
			if err == nil || !strings.Contains(err.Error(), "open a new terminal") || strings.Contains(err.Error(), "coswitch init") {
				t.Errorf("after init run %d, %s: %v", i+1, command, err)
			}
		}
	}
}

// save asks whether the function is loaded without wrapping descriptor 3 in a file: that file's
// finalizer closes the descriptor the shell function reads coswitch's code from. The check runs in
// a child process whose descriptor 3 is a file of ours, and fails if a collection closes it.
func TestSaveKeepsShellDescriptorOpen(t *testing.T) {
	if os.Getenv("COSWITCH_TEST_FD3") == "1" {
		a, _, _ := commandApp(t)
		a.state.Frame = terminal.Frame{Context: "staging", Set: map[string]string{"env.A": "new"}}
		// A config directory that cannot be written makes save fail after its shell check.
		if err := os.Chmod(a.home, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(a.home, 0700) })
		cmd := a.saveCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs([]string{"--yes"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("save into an unwritable directory succeeded")
		}
		for range 20 {
			runtime.GC()
			runtime.Gosched()
			if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, 3, syscall.F_GETFD, 0); errno != 0 {
				t.Fatalf("descriptor 3 was closed: %v", errno)
			}
		}
		return
	}
	if os.Getuid() == 0 {
		t.Skip("root can write to a directory without write permission")
	}
	fd3, err := os.Create(filepath.Join(t.TempDir(), "code"))
	if err != nil {
		t.Fatal(err)
	}
	defer fd3.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSaveKeepsShellDescriptorOpen$", "-test.v")
	cmd.Env = append(os.Environ(), "COSWITCH_TEST_FD3=1", "COSWITCH_SHELL=zsh")
	cmd.ExtraFiles = []*os.File{fd3}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func ptr(s string) *string { return &s }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
