package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func TestHoldRemembersWhichWasChosenAndSaysIt(t *testing.T) {
	a, out, _ := commandApp(t)
	a.world.StateDir = t.TempDir()
	t.Setenv("COSWITCH_HOLD_SHELL", "1")
	t.Setenv("COSWITCH_SHELL", "zsh")
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		cmd := a.commands()
		cmd.SetArgs(append([]string{"hold"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	marker := filepath.Join(a.world.StateDir, "hold-enabled")
	if said := run(); !strings.Contains(said, "Hold is off") || contents(t, marker) != "(no file)" {
		t.Fatalf("before any choice: %q %q", said, contents(t, marker))
	}
	for _, c := range []struct{ arg, kept, says string }{
		{"off", "off", "Hold is off"},
		{"commits", "commits", "Hold is on for commits"},
		{"on", "all", "commits, deploys and scripts"},
		{"off", "off", "Hold is off"},
	} {
		run(c.arg)
		if got := contents(t, marker); got != c.kept+"\n" {
			t.Errorf("hold %s kept %q", c.arg, got)
		}
		if said := run(); !strings.Contains(said, c.says) {
			t.Errorf("after hold %s, hold says %q", c.arg, said)
		}
	}
	// What hold on wrote before the file had a word in it.
	putFile(t, marker, "")
	if said := run(); !strings.Contains(said, "commits, deploys and scripts") {
		t.Errorf("an earlier hold on reads as %q", said)
	}
}

func TestHoldUsesTheSettingNamedInTheFileAndMasksItsPassword(t *testing.T) {
	a, out, _ := commandApp(t)
	a.world.StateDir = t.TempDir()
	folder := t.TempDir()
	t.Chdir(folder)
	if err := os.WriteFile("summary.py", []byte(`print(os.environ["DATABASE_URL"])`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("contexts:\n  coast:\n    folder: %q\n    env: {API_URL: 'https://other.example', DATABASE_URL: 'postgres://reader:example-password@coast.example/data'}\n", folder)
	if err := os.WriteFile(a.cfg.Path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	a.cfg = nil
	a.lookup = func(key string) (string, bool) {
		if key == "DATABASE_URL" {
			return "postgres://reader:other-password@ridge.example/data", true
		}
		return "", false
	}
	t.Setenv("COSWITCH_HOLD_SHELL", "1")
	t.Setenv("COSWITCH_SHELL", "zsh")
	root := a.commands()
	root.SetArgs([]string{"hold", "on"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	root = a.commands()
	root.SetIn(strings.NewReader("python3 summary.py\n"))
	root.SetArgs([]string{"hold", "ask", "zsh", "100", "plain"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"DATABASE_URL would be:", "postgres://reader:••••••@coast.example/data", "postgres://reader:••••••@ridge.example/data", "Switching also changes API_URL."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "-password") {
		t.Errorf("unmasked password in %q", got)
	}
}

func TestHoldShowsTheClusterWhenTheKubeconfigPathStaysTheSame(t *testing.T) {
	w := newHereWorld(t)
	where, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	where, err = filepath.EvalSymlinks(where)
	if err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`contexts:
  staging:
    kubernetes: {context: payments-staging, namespace: orders}
  ledger:
    folder: %q
    kubernetes: {context: ledger-dev, namespace: accounts}
`, where)
	w.a.cfg, err = config.Parse(w.a.cfg.Path, []byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	w.switchTo(terminal.Frame{Context: "staging"})
	preview, err := w.a.planHold("ledger")
	if err != nil {
		t.Fatal("the target context could not be planned")
	}
	for _, change := range preview.changes {
		if !change.Internal {
			t.Fatalf("the fixture unexpectedly changes %s", change.Name)
		}
	}
	answer := w.a.judgeHold(context.Background(), where, "staging", "kubectl get deployments", true, false, nil, nil)
	if answer == nil {
		t.Fatal("the command passed with another context's cluster")
	}
	message := answer.message.Text(100, false)
	for _, want := range []string{"kubectl would be:", "payments-staging, namespace orders", "ledger-dev, namespace accounts"} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
}

// folderContexts gives a hereWorld two contexts: "old", to stand on, and "new", which the folder
// belongs to.
func folderContexts(t *testing.T, w *hereWorld, old, new string) string {
	t.Helper()
	where, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	where, err = filepath.EvalSymlinks(where)
	if err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("contexts:\n  old: %s\n  new:\n    folder: %q\n%s", old, where, new)
	w.a.cfg, err = config.Parse(w.a.cfg.Path, []byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	return where
}

func TestHoldShowsTheLanguageVersionNotThePath(t *testing.T) {
	w := newHereWorld(t)
	t.Setenv("HOMEBREW_PREFIX", filepath.Join(w.a.home, "brew")) // none of this machine's versions
	t.Setenv("MISE_DATA_DIR", "")
	for _, version := range []string{"v20.11.1", "v22.3.0"} {
		if err := os.MkdirAll(filepath.Join(w.a.home, ".nvm/versions/node", version, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	where := folderContexts(t, w, `{versions: {node: "20"}}`, "    versions: {node: \"22\"}\n")
	w.env["PATH"] = "/usr/bin:/bin"
	w.switchTo(terminal.Frame{Context: "old"})
	answer := w.a.judgeHold(context.Background(), where, "old", "npm test", true, false, nil, nil)
	if answer == nil {
		t.Fatal("the command passed with another context's node")
	}
	message := answer.message.Text(100, false)
	for _, want := range []string{"node would be:", "22.3.0", "20.11.1"} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
	for _, not := range []string{"PATH", ".nvm"} {
		if strings.Contains(message, not) {
			t.Errorf("%q in:\n%s", not, message)
		}
	}
}

// ownAddress gives git the person's own name and address, and none from the environment.
func ownAddress(t *testing.T, w *hereWorld) {
	t.Helper()
	gitconfig := filepath.Join(w.a.home, "gitconfig")
	if err := os.WriteFile(gitconfig, []byte("[user]\n\tname = Noor\n\temail = noor@own.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", gitconfig)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(name, "") // put back afterwards
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHoldCommitIsNotExcusedByAContextWithoutAnAddress(t *testing.T) {
	w := newHereWorld(t)
	ownAddress(t, w)
	// "docs" shares the folder and says nothing about who commits there.
	where := folderContexts(t, w, "{env: {A: b}}", "")
	cfg, err := config.Parse(w.a.cfg.Path, []byte(fmt.Sprintf(`contexts:
  work:
    folder: %q
    git: {email: noor@client.example}
  docs:
    folder: %q
    env: {DOCS: x}
`, where, where)))
	if err != nil {
		t.Fatal(err)
	}
	w.a.cfg = cfg
	answer := w.a.judgeHold(context.Background(), where, "", "git commit -m one", true, false, nil, nil)
	if answer == nil {
		t.Fatal("the commit passed with the person's own address")
	}
	message := answer.message.Text(100, false)
	for _, want := range []string{"noor@client.example", "switch to work", "noor@own.example"} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
}

// A tag with a message carries an address and makes no commit: it waits only where `coswitch hold on`
// holds more than commits.
func TestHoldOfCommitsAloneLetsAnAnnotatedTagRun(t *testing.T) {
	w := newHereWorld(t)
	ownAddress(t, w)
	where := folderContexts(t, w, "{env: {A: b}}", "    git: {email: noor@client.example}\n")
	for _, c := range []struct {
		line        string
		commitsOnly bool
		waits       bool
	}{
		{"git tag -a v2 -m two", true, false},
		{"git tag -m two v2", true, false},
		{"gt -a v2 -m two", true, false},
		{"git tag -a v2 -m two && git commit -m three", true, true},
		{"git commit -m three", true, true},
		{"git tag -a v2 -m two", false, true},
	} {
		answer := w.a.judgeHold(context.Background(), where, "old", c.line, true, c.commitsOnly, map[string]string{"gt": "git tag"}, nil)
		if (answer != nil) != c.waits {
			t.Errorf("%s with commits alone %t: waits is %t", c.line, c.commitsOnly, answer != nil)
		}
	}
}

func TestHoldDoesNotAskForAGitNameOnALineThatMakesNoCommit(t *testing.T) {
	w := newHereWorld(t)
	where := folderContexts(t, w, "{env: {A: b}}", "    env: {A: b}\n    git: {name: Noor at work}\n")
	w.switchTo(terminal.Frame{Context: "old"})
	if answer := w.a.judgeHold(context.Background(), where, "old", "npm test", true, false, nil, nil); answer != nil {
		t.Errorf("held:\n%s", answer.message.Text(100, false))
	}
}

func TestHoldShowsTheSSHKeyAndNotTheCommandMadeOfIt(t *testing.T) {
	w := newHereWorld(t)
	where := folderContexts(t, w, "{git: {ssh_key: ~/keys/own}}", "    git: {ssh_key: ~/keys/client}\n")
	for _, name := range []string{"own", "client"} {
		path := filepath.Join(w.a.home, "keys", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("made-up"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.switchTo(terminal.Frame{Context: "old"})
	answer := w.a.judgeHold(context.Background(), where, "old", "npm publish", true, false, nil, nil)
	if answer == nil {
		t.Fatal("the command passed with another context's key")
	}
	message := answer.message.Text(100, false)
	for _, want := range []string{"git SSH key would be:", "~/keys/client", "~/keys/own"} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
	if strings.Contains(message, "IdentitiesOnly") {
		t.Errorf("the command is shown:\n%s", message)
	}
}

func TestHoldOnSaysThatAFolderIsNeeded(t *testing.T) {
	a, out, _ := commandApp(t)
	a.world.StateDir = t.TempDir()
	t.Setenv("COSWITCH_HOLD_SHELL", "1")
	if err := a.holdTurnOn(holdAll); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "no context has a folder yet") || !strings.Contains(out.String(), "coswitch edit") {
		t.Fatalf("hold on does not say what it needs:\n%s", out)
	}
}

// Ordinary on a new laptop: what the folder's context needs is not there yet. Silence would let the very
// line through that hold is for.
func TestHoldAsksWhenTheFolderContextCannotBeSwitchedTo(t *testing.T) {
	for _, c := range []struct{ name, setting, why string }{
		{"a kube context this machine lacks", "kubernetes: {context: bakery-cluster}", `no kube context "bakery-cluster"`},
		{"an AWS profile this machine lacks", "aws: {profile: bakery-admin}", `no profile "bakery-admin"`},
		{"a Node version that is not installed", `versions: {node: "22"}`, "versions.node: 22 is not installed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHereWorld(t)
			ownAddress(t, w)
			t.Setenv("HOMEBREW_PREFIX", filepath.Join(w.a.home, "brew")) // none of this machine's versions
			t.Setenv("MISE_DATA_DIR", "")
			where := folderContexts(t, w, "{env: {A: own}}",
				"    git: {email: noor@bakery.example}\n    "+c.setting+"\n")
			w.switchTo(terminal.Frame{Context: "old"})
			for line, now := range map[string]string{"git commit -m bread": "noor@own.example", "npm test": ""} {
				answer := w.a.judgeHold(context.Background(), where, "old", line, true, false, nil, nil)
				if answer == nil {
					t.Fatalf("%q passed without a word", line)
				}
				message := answer.message.Text(200, false)
				for _, want := range []string{"new can't be switched to", c.why, "`coswitch use new`", now,
					"run it without switching", "don't run it"} {
					if !strings.Contains(message, want) {
						t.Errorf("%q: missing %q in:\n%s", line, want, message)
					}
				}
				if strings.Contains(message, "switch to new, then run it") {
					t.Errorf("%q: offers what cannot be done:\n%s", line, message)
				}
			}
		})
	}
}

// What can be told without switching is still told: a commit from the right address and a terminal that
// already has the context's settings get no question.
func TestHoldSaysNothingWhereAContextThatCannotBeSwitchedToChangesNothing(t *testing.T) {
	w := newHereWorld(t)
	ownAddress(t, w)
	same := "{env: {A: b}, venv: {path: /nowhere}}"
	where := folderContexts(t, w, same, "    env: {A: b}\n    venv: {path: /nowhere}\n    git: {email: noor@own.example}\n")
	w.a.state.Context, w.a.state.Frame.Context = "old", "old" // switched while /nowhere was still there
	for _, line := range []string{"git commit -m bread", "npm test"} {
		if answer := w.a.judgeHold(context.Background(), where, "old", line, true, false, nil, nil); answer != nil {
			t.Errorf("%q was held:\n%s", line, answer.message.Text(100, false))
		}
	}
}

// Two contexts share the folder and one cannot be switched to. The other decides, whichever the file has
// first: where it already matches the line runs, and where it does not the question names both.
func TestHoldWithOneContextOfAFolderThatCannotBeSwitchedTo(t *testing.T) {
	for _, order := range [][]string{{"live", "mine"}, {"mine", "live"}} {
		for _, matches := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s first, matches %t", order[0], matches), func(t *testing.T) {
				w := newHereWorld(t)
				ownAddress(t, w)
				where := folderContexts(t, w, "{env: {A: own}}", "")
				address, value := "noor@own.example", "own"
				if !matches {
					address, value = "noor@client.example", "client"
				}
				contexts := map[string]string{
					"live": "git: {email: noor@live.example}\n    kubernetes: {context: live-cluster}",
					"mine": "git: {email: " + address + "}\n    env: {A: " + value + "}",
				}
				cfg := "contexts:\n  old: {env: {A: own}}\n"
				for _, name := range order {
					cfg += fmt.Sprintf("  %s:\n    folder: %q\n    %s\n", name, where, contexts[name])
				}
				parsed, err := config.Parse(w.a.cfg.Path, []byte(cfg))
				if err != nil {
					t.Fatal(err)
				}
				w.a.cfg = parsed
				w.switchTo(terminal.Frame{Context: "old"})
				for _, line := range []string{"git commit -m bread", "npm test"} {
					answer := w.a.judgeHold(context.Background(), where, "old", line, true, false, nil, nil)
					if matches {
						if answer != nil {
							t.Errorf("%q was held:\n%s", line, answer.message.Text(100, false))
						}
						continue
					}
					if answer == nil {
						t.Fatalf("%q passed without a word", line)
					}
					message := answer.message.Text(200, false)
					for _, want := range []string{"This folder belongs to " + order[0] + " and " + order[1],
						"live can't be switched to", "switch to mine, then run it"} {
						if !strings.Contains(message, want) {
							t.Errorf("%q: missing %q in:\n%s", line, want, message)
						}
					}
				}
			})
		}
	}
}

// When git does not answer, hold says so only where it might have asked, which it has to tell without git.
func TestHoldSpeaksOfAnUncheckedCommitOnlyWhereItMightHaveAsked(t *testing.T) {
	const live = "    git: {email: noor@bakery.example}\n"
	for _, c := range []struct {
		name, old, new, line string
		said                 bool
	}{
		{"the folder's context has another address", "{env: {A: own}}", live, "git commit -m bread", true},
		{"it cannot be switched to", "{env: {A: own}}", live + "    versions: {node: \"22\"}\n", "git commit -m bread", true},
		{"no context of the folder names an address", "{env: {A: own}}", "    env: {A: bakery}\n", "git commit -m bread", false},
		{"the address is typed with the command", "{env: {A: own}}", live, "GIT_AUTHOR_EMAIL=a@b.example git commit -m bread", false},
		{"the terminal has that address already", "{git: {email: noor@bakery.example}}", live, "git commit -m bread", false},
		{"the line makes no commit", "{env: {A: own}}", live, "git status", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHereWorld(t)
			ownAddress(t, w)
			t.Setenv("HOMEBREW_PREFIX", filepath.Join(w.a.home, "brew")) // none of this machine's versions
			t.Setenv("MISE_DATA_DIR", "")
			where := folderContexts(t, w, c.old, c.new)
			w.switchTo(terminal.Frame{Context: "old"})
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			answer := w.a.judgeHold(context.Background(), where, "old", c.line, true, false, nil, nil)
			said := answer != nil && answer.unchecked
			if said != c.said {
				t.Errorf("said unchecked: %t, want %t", said, c.said)
			}
		})
	}
}
