package cli

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func holdFile(home string) string {
	return filepath.Join(home, "state", "coswitch", "hold-enabled")
}

func TestANewInstallStartsWithCommitsHeld(t *testing.T) {
	for _, installer := range []string{"", "1"} {
		home := freshHome(t, "zsh")
		t.Setenv(fromInstaller, installer)
		out, err := atTerminal(t, home, "linux", "\n\n\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := contents(t, holdFile(home)); got != "commits\n" {
			t.Fatalf("installer %q: hold is %q\n%s", installer, got, out)
		}
		if !strings.Contains(out, "To stop: coswitch hold off") {
			t.Errorf("installer %q: init does not say how to stop it:\n%s", installer, out)
		}
		// The install line again, after somebody turned it off.
		putFile(t, holdFile(home), "off\n")
		out, err = atTerminal(t, home, "linux", "\n\n\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := contents(t, holdFile(home)); got != "off\n" || strings.Contains(out, "coswitch hold") {
			t.Errorf("a second install: hold is %q\n%s", got, out)
		}
	}
}

func TestInitOverWhatWasThereLeavesHoldToBeAsked(t *testing.T) {
	for _, c := range []struct{ name, file, text string }{
		{"a line in this shell's file", ".zshrc", `eval "$(coswitch init zsh)"` + "\n"},
		{"a line in the other shell's file", ".bashrc", `eval "$(coswitch init bash)"` + "\n"},
		{"contexts, as copied from another machine", ".config/coswitch/config.yaml", "contexts:\n  bakery: {env: {A: b}}\n"},
		{"an empty contexts file from an earlier set-up", ".config/coswitch/config.yaml", "contexts: {}\n"},
		{"what an earlier coswitch kept", "state/coswitch/history", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := freshHome(t, "zsh")
			putFile(t, filepath.Join(home, c.file), c.text)
			out, err := atTerminal(t, home, "linux", "\n\n\n")
			if err != nil {
				t.Fatal(err)
			}
			if got := contents(t, holdFile(home)); got != "(no file)" || strings.Contains(out, "coswitch hold") {
				t.Errorf("hold is %q\n%s", got, out)
			}
		})
	}
}

// Somebody who said no to the line, or ran the installer where nothing could be asked, is still new.
func TestASetUpFinishedLaterIsStillNew(t *testing.T) {
	home := freshHome(t, "zsh")
	if _, err := atTerminal(t, home, "linux", "n\nn\n"); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, holdFile(home)); got != "(no file)" {
		t.Fatalf("after no, hold is %q", got)
	}
	if _, err := atTerminal(t, home, "linux", "\n\n\n"); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, holdFile(home)); got != "commits\n" {
		t.Errorf("hold is %q", got)
	}
}

func TestTheQuestionAfterAnUpdate(t *testing.T) {
	for _, c := range []struct {
		name, answer, kept, says string
	}{
		{"Enter", "\n", "off\n", "not asked again"},
		{"no", "n\n", "off\n", "not asked again"},
		{"anything else", "sure\n", "off\n", "not asked again"},
		{"end of input", "", "off\n", "not asked again"},
		{"yes", "y\n", "commits\n", "coswitch hold off stops it"},
		{"Yes", "Yes\n", "commits\n", "coswitch hold off stops it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, out, _ := commandApp(t)
			a.world.StateDir = t.TempDir()
			marker := filepath.Join(a.world.StateDir, "hold-enabled")
			a.askAboutHold(strings.NewReader(c.answer))
			if got := contents(t, marker); got != c.kept {
				t.Fatalf("kept %q\n%s", got, out)
			}
			if !strings.Contains(out.String(), "[y/N]") || !strings.Contains(out.String(), c.says) {
				t.Errorf("said:\n%s", out)
			}
			out.Reset()
			a.askAboutHold(strings.NewReader("y\n"))
			if out.Len() != 0 || contents(t, marker) != c.kept {
				t.Errorf("asked twice: %q\n%s", contents(t, marker), out)
			}
		})
	}
}

// elsewhere answers the question after somebody has done something in another terminal.
type elsewhere struct {
	does   func()
	answer io.Reader
}

func (e *elsewhere) Read(p []byte) (int, error) {
	if e.does != nil {
		e.does()
		e.does = nil
	}
	return e.answer.Read(p)
}

func TestAChoiceMadeInAnotherTerminalWins(t *testing.T) {
	for _, c := range []struct {
		name, kept string
		does       func(*app) error
	}{
		{"hold off", "off\n", (*app).holdOff},
		{"hold on", "all\n", func(a *app) error { return a.holdTurnOn(holdAll) }},
	} {
		for _, answer := range []string{"y\n", "n\n"} {
			t.Run(c.name+", then "+strings.TrimSpace(answer), func(t *testing.T) {
				a, out, _ := commandApp(t)
				a.world.StateDir = t.TempDir()
				a.askAboutHold(&elsewhere{answer: strings.NewReader(answer), does: func() {
					if err := c.does(a); err != nil {
						t.Error(err)
					}
				}})
				if got := contents(t, a.holdMarker()); got != c.kept {
					t.Errorf("kept %q\n%s", got, out)
				}
				if strings.Contains(out.String(), "On for commits.") || strings.Contains(out.String(), "Left off,") {
					t.Errorf("says the answer counted:\n%s", out)
				}
			})
		}
	}
}

// While the question waits, nothing is held, in the shell or in coswitch.
func TestNothingIsHeldWhileTheQuestionWaits(t *testing.T) {
	a, _, _ := commandApp(t)
	a.world.StateDir = t.TempDir()
	a.askAboutHold(&elsewhere{answer: strings.NewReader("n\n"), does: func() {
		first, _, _ := strings.Cut(contents(t, a.holdMarker()), "\n")
		if first != holdNothing || a.holdMode() != holdNothing {
			t.Errorf("the file says %q, coswitch reads %q", first, a.holdMode())
		}
	}})
}

func TestTheQuestionIsOnlyForSomebodyTypingToCoswitch(t *testing.T) {
	nothing := func(*testing.T, *app) {}
	for _, c := range []struct {
		name   string
		args   []string // what was typed after coswitch
		change func(*testing.T, *app)
		asks   bool
	}{
		{"the screen", nil, nothing, true},
		{"a switch", []string{"use", "staging"}, nothing, true},
		{"back", []string{"back"}, nothing, true},
		{"something a program reads", []string{"list", "--json"}, nothing, false},
		{"help", []string{"use", "--help"}, nothing, false},
		{"a command of somebody else's", []string{"run", "--", "make"}, nothing, false},
		{"setting up", []string{"init"}, nothing, false},
		{"about hold itself", []string{"hold"}, nothing, false},
		{"a secret being typed in", []string{"secret", "set", "TOKEN"}, nothing, false},
		{"no terminal", []string{"use"}, func(_ *testing.T, a *app) { a.interactive = func() bool { return false } }, false},
		{"inside coswitch run", []string{"use"}, func(t *testing.T, _ *app) { t.Setenv("in_coswitch_run", "1") }, false},
		{"no contexts yet", []string{"use"}, func(t *testing.T, a *app) {
			putFile(t, a.cfg.Path, "contexts: {}\n")
			a.cfg = nil
		}, false},
		{"the version", []string{"--version"}, nothing, false},
		{"the version, short", []string{"-v"}, nothing, false},
		{"already chosen", []string{"use"}, func(t *testing.T, a *app) { putFile(t, a.holdMarker(), "off\n") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, name := range []string{"in_coswitch_run", "in_coswitch_plugin"} {
				t.Setenv(name, "")
			}
			a, _, _ := commandApp(t)
			a.world.StateDir = t.TempDir()
			a.interactive = func() bool { return true }
			c.change(t, a)
			if got := a.asksAboutHold(c.args); got != c.asks {
				t.Errorf("asks about %q = %v", c.args, got)
			}
		})
	}
}
