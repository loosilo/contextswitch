package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// newInstall is a home where coswitch was just set up by coswitch init, with two contexts made after it.
func newInstall(t *testing.T, shell string) holdTerminal {
	t.Helper()
	h := newHome(t, shell)
	h.write(t, "."+shell+"rc", "PS1='"+holdPrompt+"'\n", 0600)
	setUp := exec.Command(filepath.Join(h.home, "bin", "coswitch"), "init")
	setUp.Dir, setUp.Env = h.home, h.env()
	out, code, err := typed(setUp, []string{"[Y/n]", ""}, 20*time.Second)
	if code != 0 || err != nil {
		t.Fatalf("coswitch init exit %d: %v\n%s", code, err, out)
	}
	h.write(t, ".config/coswitch/config.yaml", `contexts:
  bikes: {folder: ~/lindgren-bikes, git: {email: noor@lindgren-bikes.example}}
  ridge: {folder: ~/thesis, git: {email: noor@ridge.example}}
`, 0600)
	h.write(t, "lindgren-bikes/README.md", "# Notes\n", 0600)
	h.write(t, "thesis/README.md", "# Notes\n", 0600)
	h.write(t, "bin/npm", "#!/bin/sh\necho 'deploy went out'\n", 0700)
	h.repository(t, "lindgren-bikes")
	return h
}

func TestHoldComesWithANewInstall(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newInstall(t, shell)
		const commit = "git commit -qm Phone --allow-empty"
		var held, offElsewhere string
		out := h.timed(t, []at{
			{after: holdPrompt, send: "coswitch use ridge\r"},
			{after: holdPrompt, send: "cd ~/lindgren-bikes\r"}, // use went to ridge's folder
			{after: holdPrompt, send: "npm run deploy\r"},
			{after: "deploy went out"},
			// An annotated tag carries an address too, and is no commit.
			{after: holdPrompt, send: "git tag -a phone -m Phone && echo tagged\r"},
			{after: "\ntagged"},
			{after: holdPrompt, send: commit + "\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			// Quoting inside the word is still git.
			{after: holdPrompt, send: clearLine(shell) + "g'i't commit -qm Phone --allow-empty\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			{after: holdPrompt, send: clearLine(shell) + "git log -1 --format='last is %s'\r", do: func() { held = h.commits(t, "lindgren-bikes") }},
			{after: "last is Start"},
			{after: holdPrompt, send: commit + " && echo went-through\r", do: func() {
				off := exec.Command(filepath.Join(h.home, "bin", "coswitch"), "hold", "off")
				off.Dir, off.Env = h.home, h.env()
				if said, err := off.CombinedOutput(); err != nil {
					offElsewhere = string(said)
				}
			}},
			{after: "\nwent-through"},
			{after: holdPrompt, send: "exit\r"},
		})
		if offElsewhere != "" {
			t.Fatalf("coswitch hold off: %s", offElsewhere)
		}
		if held != "1" {
			t.Errorf("a held commit was made: %s commits\n%s", held, out)
		}
		if n := strings.Count(out, "Not run yet."); n != 2 {
			t.Errorf("held %d lines, want the two commits:\n%s", n, out)
		}
		for _, want := range []string{"noor@ridge.example", "coswitch hold off", "coswitch hold on"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
		if n := h.commits(t, "lindgren-bikes"); n != "2" {
			t.Errorf("want one commit after hold off, got %s commits\n%s", n, out)
		}
	})
}

// A home that had coswitch before holding came switched on. Nothing is held there until a yes. The
// question is for somebody who typed a coswitch command: a hook of the prompt or a script that calls
// coswitch while their line runs is somebody else.
func TestHoldAfterAnUpdateAsksOnlyWhoeverTypedTheCommand(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		before, later := "precmd() { coswitch list; }", "later() { coswitch list; }\nprecmd_functions+=(later)"
		if shell == "bash" {
			before, later = "PROMPT_COMMAND='coswitch list'", `PROMPT_COMMAND="$PROMPT_COMMAND"$'\n''coswitch list'`
		}
		h := newHoldTerminal(t, shell, before)
		h.after(t, later+"\nmine() { coswitch list; }")
		h.write(t, "script", "coswitch list\n", 0600)
		out := h.timed(t, []at{
			{after: holdPrompt, send: "true\r"},
			{after: holdPrompt, send: "mine\r"},
			{after: holdPrompt, send: ". ./script\r"},
			{after: holdPrompt, send: "coswitch list; true\r"},
			{after: holdPrompt, send: "coswitch list 2>errors\r"},
			{after: holdPrompt, send: "coswitch --version\r"},
			{after: holdPrompt, send: "cd lindgren-bikes\r"},
			{after: holdPrompt, send: "git commit -qm Phone --allow-empty && echo went-through\r"},
			{after: "\nwent-through"},
			{after: holdPrompt, send: "coswitch list\r"},
			{after: "[y/N] ", send: "\r"},
			{after: "not asked again"},
			{after: holdPrompt, send: "coswitch list\r"},
			{after: holdPrompt, send: "git commit -qm Phone --allow-empty && echo through-again\r"},
			{after: "\nthrough-again"},
			{after: holdPrompt, send: "exit 0\r"},
		})
		if n := strings.Count(out, "[y/N]"); n != 1 {
			t.Errorf("asked %d times:\n%s", n, out)
		}
		if strings.Contains(out, "Not run yet.") {
			t.Errorf("held before a yes:\n%s", out)
		}
	})
}

func TestHoldAfterAnUpdateIsOnAfterAYes(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		h.after(t, "alias cs=coswitch")
		h.size = pty.Winsize{Rows: 34, Cols: 100}
		out := h.timed(t, []at{
			{after: holdPrompt, send: "cs list\r"},
			{after: "[y/N] ", send: "y\r"},
			{after: "On for commits."},
			{after: holdPrompt, send: "cd lindgren-bikes\r"},
			{after: holdPrompt, send: "git commit -qm Phone --allow-empty\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			{after: holdPrompt, send: clearLine(shell) + "exit 0\r"},
		})
		if n := h.commits(t, "lindgren-bikes"); n != "1" || strings.Count(out, "Not run yet.") != 1 {
			t.Errorf("want the commit held, got %s commits:\n%s", n, out)
		}
		if _, err := os.Stat(filepath.Join(h.home, ".local/state/coswitch/hold-enabled")); err != nil {
			t.Error(err)
		}
	})
}

// The history of an earlier session ends in the very line a prompt hook runs. The hook is still not
// somebody typing, and the question comes at the first line that is.
func TestHoldAfterAnUpdateAsksAtTheFirstLineTypedNotAtThePrompt(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		rc := "precmd() { coswitch list; }"
		if shell == "bash" {
			rc = "HISTCONTROL=ignoreboth\nPROMPT_COMMAND='coswitch list'"
		}
		h := newHoldTerminal(t, shell, "")
		h.after(t, rc+"\nalias cs=coswitch")
		h.write(t, ".bash_history", "cd lindgren-bikes\ncoswitch list\n", 0600)
		out := h.timed(t, []at{
			{after: holdPrompt, send: "cs list\r"},
			{after: "[y/N] ", send: "\r"},
			{after: "not asked again"},
			{after: holdPrompt, send: "exit 0\r"},
		})
		if n := strings.Count(out, "[y/N]"); n != 1 {
			t.Errorf("asked %d times:\n%s", n, out)
		}
		if typedAt, asked := strings.Index(out, "cs list"), strings.Index(out, "[y/N]"); typedAt < 0 || asked < typedAt {
			t.Errorf("asked before anything was typed:\n%s", out)
		}
	})
}

// Git reads a word by where it stands: a message can look like an option, and a later option can undo an
// earlier one. Both lines here make a commit, and are held with commits only. A tag is no commit, and waits
// only with everything held.
func TestHoldAsksWhereAnOptionOnlySeemsToStopTheCommit(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		branch := exec.Command("git", "branch", "topic")
		branch.Dir, branch.Env = filepath.Join(h.home, "lindgren-bikes"), h.env()
		if said, err := branch.CombinedOutput(); err != nil {
			t.Fatalf("git branch: %v\n%s", err, said)
		}
		var held string
		out := h.timed(t, []at{
			{after: holdPrompt, send: "coswitch hold commits\r"},
			{after: holdPrompt, send: "cd lindgren-bikes\r"},
			{after: holdPrompt, send: "git tag -a v1 -m one && echo tagged\r"},
			{after: "\ntagged"},
			{after: holdPrompt, send: "git commit --allow-empty -m --short\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			{after: holdPrompt, send: clearLine(shell) + "git merge --ff-only --no-ff -m merged topic\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			{after: holdPrompt, send: clearLine(shell) + "coswitch hold on\r", do: func() { held = h.commits(t, "lindgren-bikes") }},
			{after: holdPrompt, send: "git tag -a v2 -m two\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			{after: holdPrompt, send: clearLine(shell) + "exit 0\r"},
		})
		if held != "1" {
			t.Errorf("want no commit beside the first, got %s:\n%s", held, out)
		}
		if n := strings.Count(out, "Not run yet."); n != 3 {
			t.Errorf("held %d lines, want the commit, the merge and the second tag:\n%s", n, out)
		}
	})
}
