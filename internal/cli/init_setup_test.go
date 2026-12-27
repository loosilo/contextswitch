// What `coswitch init` does for somebody at a terminal, which is what the installer runs.
package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/plugins"
)

// freshHome is a home just after the installer copied the program: coswitch is in ~/.local/bin, which
// PATH does not name.
func freshHome(t *testing.T, shell string) string {
	t.Helper()
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "SHELL": "/bin/" + shell, "COSWITCH_SHELL": "", "ZDOTDIR": "", "COSWITCH_CONFIG": "",
		"XDG_CONFIG_HOME": "", "XDG_STATE_HOME": filepath.Join(home, "state"), "STARSHIP_CONFIG": "",
		"COSWITCH_INSTALL_DIR": "", fromInstaller: "", "PATH": t.TempDir(),
	} {
		t.Setenv(name, value)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(bin, "coswitch")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	return home
}

// atTerminal runs init for somebody who types the answers.
func atTerminal(t *testing.T, home, goos, answers string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	a := &app{home: home, stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil), goos: goos,
		interactive: func() bool { return true }, world: plugins.World{StateDir: stateDir(home)}}
	cmd := a.commands()
	cmd.SetIn(strings.NewReader(answers))
	cmd.SetArgs(append([]string{"init"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func contents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "(no file)"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

const (
	pathInHome = `export PATH="$HOME/.local/bin:$PATH" # added by coswitch`
	askPrompt  = "When a terminal is switched to client-a, show it in the prompt: [client-a] ~ %? [Y/n] "
)

func TestSetupAsksTwoThingsAndShowsEveryLineFirst(t *testing.T) {
	home := freshHome(t, "zsh")
	t.Setenv(fromInstaller, "1")
	out, err := atTerminal(t, home, "darwin", "\n\n")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	want := pathInHome + "\n" + promptInitLine("zsh") + "\n"
	if got := contents(t, filepath.Join(home, ".zshrc")); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	question := strings.Index(out, "Add it? [Y/n] ")
	if strings.Count(out, "[Y/n]") != 2 || !strings.Contains(out, askPrompt) || question < 0 {
		t.Fatalf("wanted the two questions: %s", out)
	}
	for _, line := range []string{pathInHome, promptInitLine("zsh")} {
		if at := strings.Index(out, "  "+line+"\n"); at < 0 || at > question {
			t.Fatalf("%s was not shown before the yes: %s", line, out)
		}
	}
	for _, said := range []string{
		"So that every new terminal has it, this goes at the end of ~/.zshrc:\n",
		"Added. If coswitch is not found here, type: exec \"$SHELL\"\ncoswitch never switches by itself.\n",
		"Next, go to a folder you work in and type: coswitch\nPress + to give that work a name and say what it needs.\n",
	} {
		if !strings.Contains(out, said) {
			t.Errorf("missing %q in: %s", said, out)
		}
	}
	if strings.Contains(out, "secret import") || strings.Contains(out, "folder [") {
		t.Errorf("asked or said too much: %s", out)
	}
	if got := contents(t, filepath.Join(home, ".config", "coswitch", "config.yaml")); got != "contexts: {}\n" {
		t.Errorf("contexts file: %q", got)
	}
}

func TestSetupEndsOnTheEnvFileWhenThereIsOne(t *testing.T) {
	home := freshHome(t, "zsh")
	t.Setenv(fromInstaller, "1")
	putFile(t, ".env", "A=1\n")
	out, err := atTerminal(t, home, "linux", "\n\n")
	if err != nil || !strings.Contains(out, "Press + to give that work a name") || !strings.Contains(out, "\n  coswitch secret import .env -c NAME\n") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestSetupNoLeavesTheFilesAsTheyWere(t *testing.T) {
	for _, original := range []string{"(no file)", "# mine"} {
		for _, answers := range []string{"n\nn\n", "\nn\n"} {
			home := freshHome(t, "zsh")
			rc := filepath.Join(home, ".zshrc")
			if original != "(no file)" {
				putFile(t, rc, original)
			}
			out, err := atTerminal(t, home, "darwin", answers)
			if err != nil || !strings.Contains(out, "Nothing was added. To be asked again: ~/.local/bin/coswitch init\n") {
				t.Fatalf("%q: %v: %s", answers, err, out)
			}
			if got := contents(t, rc); got != original {
				t.Fatalf("%q: rc changed: %q", answers, got)
			}
			if got := contents(t, filepath.Join(home, ".config", "coswitch", "config.yaml")); got != "(no file)" {
				t.Fatalf("%q: made a contexts file: %q", answers, got)
			}
		}
	}
	// No to the name alone: the lines go in without it, and it says how to have it later.
	home := freshHome(t, "zsh")
	t.Setenv(fromInstaller, "1")
	out, err := atTerminal(t, home, "darwin", "n\n\n")
	if err != nil || !strings.Contains(out, "To add the name to your prompt later: coswitch init --prompt\n") {
		t.Fatalf("%v: %s", err, out)
	}
	if got := contents(t, filepath.Join(home, ".zshrc")); got != pathInHome+"\n"+initLine("zsh")+"\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSetupAsksAgainForAnAnswerItDoesNotKnow(t *testing.T) {
	home := freshHome(t, "zsh")
	out, err := atTerminal(t, home, "linux", "maybe\nn\nsure\ny\n")
	if err != nil || strings.Count(out, askPrompt) != 2 || strings.Count(out, "Add it? [Y/n]") != 2 {
		t.Fatalf("%v: %s", err, out)
	}
	if got := contents(t, filepath.Join(home, ".zshrc")); got != pathInHome+"\n"+initLine("zsh")+"\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSetupOfBashOnAMacAddsTheLoginLineAndUninstallTakesAllOut(t *testing.T) {
	for _, login := range []string{".bash_profile", ".profile", "none"} {
		t.Run(login, func(t *testing.T) {
			home := freshHome(t, "bash")
			named, original := ".bash_profile", "(no file)"
			if login != "none" {
				named, original = login, "# mine, no final newline"
				putFile(t, filepath.Join(home, login), original)
			}
			out, err := atTerminal(t, home, "darwin", "\n\n")
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			question := strings.Index(out, "Add both? [Y/n] ")
			at := strings.Index(out, "and this in ~/"+named+", the file a Mac's terminal reads first:\n  "+loginLine+"\n")
			if at < 0 || question < at {
				t.Fatalf("login line not shown before the yes: %s", out)
			}
			want := loginLine + "\n"
			if original != "(no file)" {
				want = original + "\n" + want
			}
			if got := contents(t, filepath.Join(home, named)); got != want {
				t.Fatalf("%s: %q, want %q", named, got, want)
			}
			if login == ".profile" && contents(t, filepath.Join(home, ".bash_profile")) != "(no file)" {
				t.Fatal("a new .bash_profile would stop bash reading ~/.profile")
			}
			if strings.Contains(out, "bash login shells") {
				t.Errorf("warns about what it has just done: %s", out)
			}
			// a second run adds nothing and asks nothing
			before := contents(t, filepath.Join(home, ".bashrc"))
			if out, err := atTerminal(t, home, "darwin", ""); err != nil || !strings.Contains(out, "already present") || strings.Contains(out, "[Y/n]") {
				t.Fatalf("second run: %v: %s", err, out)
			}
			if contents(t, filepath.Join(home, ".bashrc")) != before || contents(t, filepath.Join(home, named)) != want {
				t.Fatal("second run changed a file")
			}
			out, err = atTerminal(t, home, "darwin", "", "--uninstall")
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if got := contents(t, filepath.Join(home, ".bashrc")); got != "(no file)" {
				t.Fatalf(".bashrc left: %q", got)
			}
			if got := contents(t, filepath.Join(home, named)); got != original {
				t.Fatalf("%s: %q, want %q", named, got, original)
			}
			for _, line := range []string{pathInHome, promptInitLine("bash"), loginLine} {
				if !strings.Contains(out, "removed "+line) {
					t.Errorf("did not say it removed %s: %s", line, out)
				}
			}
		})
	}
}

func TestSetupNeverMakesBashrcAndTheLoginFileLoadEachOther(t *testing.T) {
	for _, linked := range []bool{false, true} {
		home := freshHome(t, "bash")
		rc, profile := filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_profile")
		if linked {
			putFile(t, profile, "# one file for both\n")
			if err := os.Symlink(profile, rc); err != nil {
				t.Fatal(err)
			}
		} else {
			putFile(t, profile, "# mine\n")
			putFile(t, rc, ". ~/.bash_profile\n")
		}
		out, err := atTerminal(t, home, "darwin", "\n\n")
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if strings.Contains(contents(t, profile), loginLine) {
			t.Fatalf("linked %v: a loop: %q", linked, contents(t, profile))
		}
	}
}

func TestSetupLeavesALoginFileThatGetsThereByProfile(t *testing.T) {
	home := freshHome(t, "bash")
	putFile(t, filepath.Join(home, ".bash_profile"), "source ~/.profile\n")
	putFile(t, filepath.Join(home, ".profile"), "[ -f ~/.bashrc ] && . ~/.bashrc\n")
	out, err := atTerminal(t, home, "darwin", "\n\n")
	if err != nil || strings.Contains(out, loginLine) || contents(t, filepath.Join(home, ".bash_profile")) != "source ~/.profile\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

// Somebody who set 0.2.1 up by hand, the contexts in a folder of their choice, runs the line again.
func TestSetupOverAHandSetupChangesNothing(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			home := freshHome(t, shell)
			t.Setenv(fromInstaller, "1")
			t.Setenv("PATH", filepath.Join(home, ".local", "bin"))
			rc := filepath.Join(home, "."+shell+"rc")
			original := "export PATH=\"$HOME/.local/bin:$PATH\"\n" + initLine(shell) + "\n# more of mine\n"
			putFile(t, rc, original)
			putFile(t, filepath.Join(home, ".bash_profile"), "[ -r ~/.bashrc ] && . ~/.bashrc\n")
			chosen := filepath.Join(home, "dotfiles", "config.yaml")
			putFile(t, chosen, "contexts:\n  mine: {}\n")
			link := filepath.Join(home, ".config", "coswitch", "config.yaml")
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(chosen, link); err != nil {
				t.Fatal(err)
			}
			out, err := atTerminal(t, home, "darwin", "")
			if err != nil || !strings.Contains(out, "already present") || strings.Contains(out, "[Y/n]") || strings.Contains(out, "Next,") {
				t.Fatalf("%v: %s", err, out)
			}
			if got := contents(t, rc); got != original {
				t.Fatalf("rc changed: %q", got)
			}
			if target, err := os.Readlink(link); err != nil || target != chosen {
				t.Fatalf("contexts link changed: %s %v", target, err)
			}
			if got := contents(t, chosen); got != "contexts:\n  mine: {}\n" {
				t.Fatalf("contexts changed: %q", got)
			}
		})
	}
}

// The coswitch line is there and nothing puts its folder on PATH: a new terminal would say "command
// not found" unless the PATH line is read first.
func TestSetupPutsAMissingPathLineAboveTheCoswitchLine(t *testing.T) {
	home := freshHome(t, "zsh")
	rc := filepath.Join(home, ".zshrc")
	original := "# top\n" + initLine("zsh") + "\n# bottom"
	putFile(t, rc, original)
	out, err := atTerminal(t, home, "linux", "\n")
	if err != nil || !strings.Contains(out, "this goes in ~/.zshrc, above the coswitch line:\n  "+pathInHome+"\n") || strings.Contains(out, askPrompt) {
		t.Fatalf("%v: %s", err, out)
	}
	if got, want := contents(t, rc), "# top\n"+pathInHome+"\n"+initLine("zsh")+"\n# bottom"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A folder typed onto PATH is in this window and in no other, so it is the startup files that say
// whether a new window has it.
func TestSetupWritesThePathLineWhenOnlyThisWindowHasIt(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		home := freshHome(t, shell)
		t.Setenv("PATH", filepath.Join(home, ".local", "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := atTerminal(t, home, "linux", "\n\n")
		if want := pathInHome + "\n" + promptInitLine(shell) + "\n"; err != nil || contents(t, filepath.Join(home, "."+shell+"rc")) != want {
			t.Fatalf("%s: %v: %q\n%s", shell, err, contents(t, filepath.Join(home, "."+shell+"rc")), out)
		}
	}
}

func TestSetupCountsAPathThatANewWindowSets(t *testing.T) {
	mine := `export PATH="$HOME/.local/bin:$PATH"` + "\n"
	for _, tt := range []struct {
		file, goos string
		counts     bool
	}{
		{".zshenv", "linux", true},
		{".zshenv", "darwin", true},
		{".zprofile", "darwin", true},
		{".zprofile", "linux", false}, // only a login shell reads it, and a Linux terminal is not one
	} {
		home := freshHome(t, "zsh")
		t.Setenv("PATH", filepath.Join(home, ".local", "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		putFile(t, filepath.Join(home, tt.file), mine)
		out, err := atTerminal(t, home, tt.goos, "\n\n")
		want := promptInitLine("zsh") + "\n"
		if !tt.counts {
			want = pathInHome + "\n" + want
		}
		if got := contents(t, filepath.Join(home, ".zshrc")); err != nil || got != want {
			t.Errorf("%s on %s: %v: %q, want %q\n%s", tt.file, tt.goos, err, got, want, out)
		}
	}
}

// The line on the page restarts the shell and the two lines it had with 0.2.1 do not, so the last
// words have to hold either way, wherever coswitch is.
func TestSetupEndsOnWordsThatHoldWithAndWithoutTheRestart(t *testing.T) {
	const line = `Added. If coswitch is not found here, type: exec "$SHELL"` + "\ncoswitch never switches by itself.\n"
	for _, onPath := range []bool{false, true} {
		home := freshHome(t, "zsh")
		t.Setenv(fromInstaller, "1")
		if onPath {
			t.Setenv("PATH", filepath.Join(home, ".local", "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		out, err := atTerminal(t, home, "darwin", "\n\n")
		if err != nil || !strings.Contains(out, line) || strings.Contains(out, "has it already") {
			t.Fatalf("on PATH %v: %v: %s", onPath, err, out)
		}
	}
}

// Somebody set up before the installer asked about the name is told how to have it, and not asked.
func TestSetupAgainSaysHowToHaveTheNameInThePrompt(t *testing.T) {
	const can = "Your prompt can now show the context's name."
	mine := `export PATH="$HOME/.local/bin:$PATH"` + "\n"
	marked := can + " To have it, type:\n  coswitch init --prompt\n"
	byHand := can + " Put COSWITCH_INIT=prompt before coswitch inside the line in ~/.zshrc.\n"
	for _, tt := range []struct{ name, rc, want string }{
		{"the line init wrote", mine + initLine("zsh") + "\n", marked},
		{"a line written by hand", mine + `eval "$(coswitch init zsh)"` + "\n", byHand},
		{"the name is on", mine + promptInitLine("zsh") + "\n", ""},
		{"the name is on, by hand", mine + `eval "$(coswitch init zsh --prompt)"` + "\n", ""},
		{"the name is on, by hand, with the compatible line", mine + `eval "$(COSWITCH_INIT=prompt coswitch init zsh)"` + "\n", ""},
		{"a prompt of their own", mine + "PROMPT='%~ %# '\n" + initLine("zsh") + "\n", ""},
		{"a theme", mine + "source ~/.oh-my-zsh/oh-my-zsh.sh\n" + initLine("zsh") + "\n", ""},
		// Nothing was there to be set up before, but the PATH line was.
		{"a set-up that lacks its PATH line", initLine("zsh") + "\n", marked},
	} {
		home := freshHome(t, "zsh")
		t.Setenv(fromInstaller, "1")
		t.Chdir(t.TempDir())
		rc := filepath.Join(home, ".zshrc")
		putFile(t, rc, tt.rc)
		out, err := atTerminal(t, home, "linux", "\n")
		if err != nil || strings.Contains(out, askPrompt) {
			t.Fatalf("%s: %v: %s", tt.name, err, out)
		}
		if tt.want == "" && strings.Contains(out, can) || !strings.Contains(out, tt.want) {
			t.Errorf("%s: want %q in: %s", tt.name, tt.want, out)
		}
		if tt.name != "a set-up that lacks its PATH line" && contents(t, rc) != tt.rc {
			t.Errorf("%s: rc changed: %q", tt.name, contents(t, rc))
		}
	}
	// Who runs init by hand has its help to read.
	home := freshHome(t, "zsh")
	putFile(t, filepath.Join(home, ".zshrc"), mine+initLine("zsh")+"\n")
	if out, err := atTerminal(t, home, "linux", ""); err != nil || strings.Contains(out, can) {
		t.Fatalf("%v: %s", err, out)
	}
}

// Without --prompt, init over its own line says it is there and asks nothing.
func TestAskingAgainForThePromptKeepsTheFlag(t *testing.T) {
	home := freshHome(t, "zsh")
	putFile(t, filepath.Join(home, ".zshrc"), pathInHome+"\n"+initLine("zsh")+"\n")
	out, err := atTerminal(t, home, "linux", "n\n", "--prompt")
	if err != nil || !strings.Contains(out, "To be asked again: ~/.local/bin/coswitch init --prompt\n") {
		t.Fatalf("%v: %s", err, out)
	}
}

// The installer runs in a shell that has not read the file, so PATH alone does not say what it holds.
func TestSetupKeepsAPathLineOfYourOwn(t *testing.T) {
	home := freshHome(t, "zsh")
	rc := filepath.Join(home, ".zshrc")
	mine := `export PATH="$HOME/.local/bin:$PATH"` + "\n"
	putFile(t, rc, mine)
	out, err := atTerminal(t, home, "linux", "\n\n")
	if err != nil || contents(t, rc) != mine+promptInitLine("zsh")+"\n" {
		t.Fatalf("%v: %q\n%s", err, contents(t, rc), out)
	}
}

func TestUninstallChangesNothingWhenOneFileIsReadOnly(t *testing.T) {
	home := freshHome(t, "bash")
	if out, err := atTerminal(t, home, "darwin", "\n\n"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	rc, login := filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_profile")
	before, profile := contents(t, rc), contents(t, login)
	if err := os.Chmod(login, 0400); err != nil {
		t.Fatal(err)
	}
	out, err := atTerminal(t, home, "darwin", "", "--uninstall")
	if err == nil || !strings.Contains(err.Error(), "~/.bash_profile is read-only") {
		t.Fatalf("%v: %s", err, out)
	}
	if contents(t, rc) != before || contents(t, login) != profile {
		t.Fatal("took the lines out of one of the two")
	}
}

func TestSetsPath(t *testing.T) {
	const home = "/home/ada"
	dir := home + "/.local/bin"
	for _, line := range []string{
		`export PATH="$HOME/.local/bin:$PATH"`,
		`export PATH=$PATH:~/.local/bin`,
		`PATH="${HOME}/.local/bin/:$PATH"`,
		`export PATH="/home/ada/.local/bin:$PATH" # pipx`,
		`path=(~/.local/bin $path)`,
		`path+=("$HOME/.local/bin")`,
		`typeset -U path PATH; typeset -x PATH=$HOME/.local/bin:$PATH`,
		`. "$HOME/.local/bin/env"`,
		`[ -f ~/x ]; source $HOME/.local/bin/env`,
		pathInHome,
	} {
		want := !strings.HasPrefix(line, "typeset -U")
		if got := setsPath([]byte(line+"\n"), "zsh", dir, home); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
	for _, line := range []string{
		`# export PATH="$HOME/.local/bin:$PATH"`,
		`export PATH="$HOME/.local/binaries:$PATH"`,
		`export PATH="$HOME/bin:$PATH"`,
		`export MANPATH="$HOME/.local/bin"`,
		`echo "$HOME/.local/bin"`,
		initLine("zsh") + "\n" + `export PATH="$HOME/.local/bin:$PATH"`, // too late for the line above it
	} {
		if setsPath([]byte(line+"\n"), "zsh", dir, home) {
			t.Errorf("took for a PATH line: %s", line)
		}
	}
}

func TestPathLineIsQuotedForAnyFolder(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/ada/.local/bin": pathInHome,
		"/home/ada/it's bin":   `export PATH="$HOME/it's bin:$PATH" # added by coswitch`,
		"/opt/my bin":          `export PATH='/opt/my bin':"$PATH" # added by coswitch`,
		"/home/ada/a$b":        `export PATH='/home/ada/a$b':"$PATH" # added by coswitch`,
	} {
		got := pathLine(dir, "/home/ada")
		if got != want || !isPathLine(got+"\r\n") {
			t.Errorf("%s: %s", dir, got)
		}
	}
	for _, line := range []string{`export PATH="$HOME/bin:$PATH"`, `export PATH=/x # added by coswitch`, `alias a=b # added by coswitch`} {
		if isPathLine(line) {
			t.Errorf("would remove: %s", line)
		}
	}
}

func TestSetupLeavesAPromptOfYourOwnAlone(t *testing.T) {
	for _, tt := range []struct{ shell, line, tip string }{
		{"zsh", `eval "$(starship init zsh)"`, "[env_var.COSWITCH_PROMPT]\n    format = '\\[$env_value\\] '"},
		{"zsh", `source ~/powerlevel10k/powerlevel10k.zsh-theme`, "POWERLEVEL9K_LEFT_PROMPT_ELEMENTS"},
		{"zsh", `eval "$(oh-my-posh init zsh)"`, "{{ .Env.COSWITCH_PROMPT }}"},
		{"zsh", `source $ZSH/oh-my-zsh.sh`, "PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT"},
		{"zsh", `PROMPT='%~ %# '`, "after what sets it"},
		{"zsh", `  export PS1="> "`, "setopt PROMPT_SUBST"},
		{"zsh", `prompt pure`, "PROMPT="},
		{"bash", `PS1='\w \$ '`, "PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1"},
		{"bash", `[ "$TERM" = dumb ] || PS1='\$ '`, "~/.bashrc"},
	} {
		t.Run(tt.line, func(t *testing.T) {
			home := freshHome(t, tt.shell)
			rc := filepath.Join(home, "."+tt.shell+"rc")
			putFile(t, rc, tt.line+"\n")
			out, err := atTerminal(t, home, "linux", "\n")
			if err != nil || strings.Contains(out, askPrompt) || !strings.Contains(out, "You have a prompt of your own, and it stays as it is.\n`coswitch doctor` shows the line that would add a context's name to it.\n") {
				t.Fatalf("%v: %s", err, out)
			}
			if got, want := contents(t, rc), tt.line+"\n"+pathInHome+"\n"+initLine(tt.shell)+"\n"; got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
			a := &app{home: home, reg: plugins.NewRegistry(nil)}
			if tip := a.promptTip(tt.shell); !strings.HasPrefix(tip, "next: ") || !strings.Contains(tip, tt.tip) {
				t.Fatalf("doctor: %q", tip)
			}
			putFile(t, rc, contents(t, rc)+"# COSWITCH_PROMPT in a comment shows nothing\n")
			if a.promptTip(tt.shell) == "" {
				t.Fatal("a comment silenced doctor")
			}
			putFile(t, rc, contents(t, rc)+`PROMPT='$COSWITCH_PROMPT '$PROMPT`+"\n")
			if tip := a.promptTip(tt.shell); tip != "" {
				t.Fatalf("doctor still says it: %q", tip)
			}
		})
	}
}

func TestSetupAsksAboutAPromptNobodyChose(t *testing.T) {
	ubuntu := `if [ "$color_prompt" = yes ]; then
    PS1='${debian_chroot:+($debian_chroot)}\[\033[01;32m\]\u@\h\[\033[00m\]\$ '
else
    PS1='${debian_chroot:+($debian_chroot)}\u@\h:\w\$ '
fi
    PS1="\[\e]0;${debian_chroot:+($debian_chroot)}\u@\h: \w\a\]$PS1"
# PS1='mine, once'
# eval "$(starship init bash)"
`
	home := freshHome(t, "bash")
	putFile(t, filepath.Join(home, ".bashrc"), ubuntu)
	out, err := atTerminal(t, home, "linux", "\n\n")
	if err != nil || !strings.Contains(out, askPrompt) {
		t.Fatalf("%v: %s", err, out)
	}
	a := &app{home: home, reg: plugins.NewRegistry(nil)}
	if tip := a.promptTip("bash"); tip != "" {
		t.Fatalf("doctor speaks of a prompt nobody chose: %q", tip)
	}
}

func TestPromptFlagChangesTheLineCoswitchWrote(t *testing.T) {
	home := freshHome(t, "zsh")
	rc := filepath.Join(home, ".zshrc")
	if out, err := atTerminal(t, home, "linux", "n\n\n"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	out, err := atTerminal(t, home, "linux", "n\n", "--prompt")
	if err != nil || !strings.Contains(out, "Change it? [Y/n]") || contents(t, rc) != pathInHome+"\n"+initLine("zsh")+"\n" {
		t.Fatalf("no was not no: %v: %s", err, out)
	}
	out, err = atTerminal(t, home, "linux", "\n", "--prompt")
	if err != nil || !strings.Contains(out, "  "+promptInitLine("zsh")+"\n") {
		t.Fatalf("%v: %s", err, out)
	}
	if got := contents(t, rc); got != pathInHome+"\n"+promptInitLine("zsh")+"\n" {
		t.Fatalf("got %q", got)
	}
	if out, err := atTerminal(t, home, "linux", "", "--uninstall"); err != nil || contents(t, rc) != "(no file)" {
		t.Fatalf("%v: %s: %q", err, out, contents(t, rc))
	}

	putFile(t, rc, `eval "$(coswitch init zsh)"`+"\n")
	t.Setenv("PATH", filepath.Join(home, ".local", "bin"))
	out, err = atTerminal(t, home, "linux", "", "--prompt")
	if err != nil || !strings.Contains(out, "is one you wrote. Put COSWITCH_INIT=prompt before coswitch inside that line.") || contents(t, rc) != `eval "$(coswitch init zsh)"`+"\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestPromptSetupKeepsInitArgumentsCompatibleWithOlderVersions(t *testing.T) {
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			home := freshHome(t, shell)
			if out, err := atTerminal(t, home, "linux", "\n\n"); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			// 0.2.1 only accepts the shell name. Keep the arguments it will see literal here.
			want := pathInHome + "\n" + `eval "$(COSWITCH_INIT=prompt coswitch init ` + shell + `)" # added by coswitch` + "\n"
			if got := contents(t, filepath.Join(home, "."+shell+"rc")); got != want {
				t.Fatalf("startup file = %q, want %q", got, want)
			}
		})
	}
}

func TestUninstallRemovesEarlierManagedPromptLine(t *testing.T) {
	home := freshHome(t, "zsh")
	rc := filepath.Join(home, ".zshrc")
	putFile(t, rc, "# mine\n"+`eval "$(coswitch init zsh --prompt)" # added by coswitch`+"\n")
	if out, err := atTerminal(t, home, "linux", "", "--uninstall"); err != nil || contents(t, rc) != "# mine\n" {
		t.Fatalf("%v: %s: %q", err, out, contents(t, rc))
	}
}

func TestSetupWithNobodyToAnswerChangesNothing(t *testing.T) {
	home := freshHome(t, "zsh")
	var out bytes.Buffer
	a := &app{home: home, stderr: &out, reg: plugins.NewRegistry(nil), interactive: func() bool { return false }}
	cmd := a.initCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs([]string{})
	cmd.SetIn(strings.NewReader(""))
	if err := cmd.Execute(); err == nil {
		t.Fatal("nothing was set up and it said all was well")
	}
	said := out.String()
	if strings.Contains(said, "[Y/n]") || !strings.Contains(said, pathInHome) || !strings.Contains(said, "run this in a terminal: ~/.local/bin/coswitch init") {
		t.Fatalf("said: %s", said)
	}
	if got := contents(t, filepath.Join(home, ".zshrc")); got != "(no file)" {
		t.Fatalf("rc: %q", got)
	}
}

func TestSetupWritesNothingWhenOneFileCannotBeWritten(t *testing.T) {
	home := freshHome(t, "bash")
	profile := filepath.Join(home, ".profile")
	if err := os.WriteFile(profile, []byte("# managed\n"), 0400); err != nil {
		t.Fatal(err)
	}
	out, err := atTerminal(t, home, "darwin", "\n\n")
	if err == nil || !strings.Contains(err.Error(), "~/.profile is read-only") || !strings.Contains(out, loginLine) {
		t.Fatalf("%v: %s", err, out)
	}
	if contents(t, filepath.Join(home, ".bashrc")) != "(no file)" || contents(t, profile) != "# managed\n" {
		t.Fatal("wrote one of the two")
	}
}

func TestContextsFlag(t *testing.T) {
	home := freshHome(t, "zsh")
	own := filepath.Join(home, ".config", "coswitch", "config.yaml")
	// Nothing was ever written in the file it started with, so the folder takes its place.
	if out, err := atTerminal(t, home, "linux", "\n\n"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	first := filepath.Join(home, "first", "config.yaml")
	if out, err := atTerminal(t, home, "linux", "", "--contexts", "~/first"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if target, err := os.Readlink(own); err != nil || target != first {
		t.Fatalf("link: %s %v", target, err)
	}
	// With contexts in it, choosing another folder moves nothing and says what to run.
	putFile(t, first, "contexts:\n  mine: {}\n")
	second := filepath.Join(home, "my dot files", "config.yaml")
	out, err := atTerminal(t, home, "linux", "", "--contexts", "~/my dot files")
	if err == nil {
		t.Fatalf("replaced contexts: %s", out)
	}
	command := regexp.MustCompile(`(?m)^  (mkdir -p .*)$`).FindStringSubmatch(err.Error())
	if command == nil || contents(t, second) != "(no file)" {
		t.Fatalf("%v", err)
	}
	// The command as printed, then the same init: the file is there and the old link points nowhere.
	if b, err := exec.Command("/bin/sh", "-c", "PATH=/bin:/usr/bin; "+command[1]).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if out, err := atTerminal(t, home, "linux", "", "--contexts", "~/my dot files"); err != nil || !strings.Contains(out, "using existing contexts file") {
		t.Fatalf("%v: %s", err, out)
	}
	if target, err := os.Readlink(own); err != nil || target != second || contents(t, own) != "contexts:\n  mine: {}\n" {
		t.Fatalf("link: %s %v: %q", target, err, contents(t, own))
	}
}
