package cli

import (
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
