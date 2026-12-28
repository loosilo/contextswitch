package hold

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// asked runs the shell's own filter, which says with only commits held which lines are sent to the judge.
func asked(t *testing.T, shell string, lines []string) []bool {
	t.Helper()
	return filtered(t, shell, "_coswitch_hold_may_commit", lines)
}

// filtered says for which lines a function of the shell's own says yes.
func filtered(t *testing.T, shell, filter string, lines []string) []bool {
	t.Helper()
	code, err := terminal.Init(shell)
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "init.sh")
	if err := os.WriteFile(script, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	flags := []string{"--noprofile", "--norc"}
	if shell == "zsh" {
		flags = []string{"-f"}
	}
	cmd := exec.Command(shell, append(flags, append([]string{"-c",
		`source "$0"; for line; do if ` + filter + ` "$line"; then echo yes; else echo no; fi; done`,
		script}, lines...)...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", shell, err, out)
	}
	words := strings.Fields(string(out))
	if len(words) != len(lines) {
		t.Fatalf("%s said %d things of %d lines:\n%s", shell, len(words), len(lines), out)
	}
	answers := make([]bool, len(lines))
	for i, w := range words {
		answers[i] = w == "yes"
	}
	return answers
}

func TestTheShellAsksAboutEveryLineTheJudgeHolds(t *testing.T) {
	commit := []string{
		`git commit -m x`,
		`g'i't commit -m x`,
		`g""it commit -m x`,
		`gi\t commit -m x`,
		`\git commit -m x`,
		`$'git' commit -m x`,
		"g\\\nit commit -m x",
		"git \\\ncommit -m x",
		`"git" 'commit' -m x`,
		`/usr/bin/git commit -m x`,
		`git -C ../other commit -m x`,
		`git -c 'user.name=a;b' commit -m x`,
		`git -C 'my status' commit -m x`,
		`git --no-pager commit -m x`,
		`git status && git commit -m x`,
		`git status; git commit -m x`,
		`git add . | git commit -F -`,
		`git add . & git commit -m x`,
		"git status\ngit commit -m x",
		`git log $(git commit -m x)`,
		"git log `git commit -m x`",
		`git diff <(git commit -m x)`,
		`{ git commit -m x; }`,
		`(git commit -m x)`,
		`if true; then git commit -m x; fi`,
		`! git commit -m x`,
		`GIT_AUTHOR_NAME=a git commit -m x`,
		`env git commit -m x`,
		`time git commit -m x`,
		`git config user.email a@b.example && git commit -m x`,
		`git merge topic`,
		`git pull`,
		`git tag -a v1 -m x`,
		`git cherry-pick abc`,
	}
	for _, line := range commit {
		if !commitsSomething((&Judge{}).Line(line)) {
			t.Errorf("the judge would not hold %q, so it proves nothing here", line)
		}
	}
	// A word git does not know may be an alias of the person's for commit, and $"..." is a string to Bash.
	commit = append(commit, `git ci -m x`, `$"git" commit -m x`, `git >status commit -m x`,
		`git &>log commit -m x`, `git 2>&1 commit -m x`, `{git commit}`, "\tgit\tcommit")
	for verb := range gitOwn {
		if commits[verb] {
			commit = append(commit, "git "+verb+" x", "g'i't "+verb)
		}
	}
	// What stands before the command changes nothing, and quoting does not turn a part of it into one.
	commit = append(commit, `git -C . commit -m x`, `git -c color.ui=false commit -m x`,
		`git -C a -c b.c=d commit -m x`, `git -c 'user.name=Amy log' commit -m x`,
		`git -c user.name="a;status b" commit -m x`, `git -C "a status" commit -m x`,
		`git -C a\ status commit -m x`, `git -C . -c alias.st=commit st`,
		`git -c core.pager='git commit -m x' log`, `echo 'git -C' ; git commit -m 'x'`,
		`echo "$(echo "git -C ")"; git commit -m "x"`, `echo "git -c \"" && git commit -m x`,
		`git -C . status && git -C . commit -m x`, `git -C "$(git commit -m x)" status`,
		`git -C . status; git commit -m x`, `git -c "a.b=c" ci -m x`)
	// Where the words cannot be told apart for certain, the line is asked about.
	commit = append(commit, `git -C $dir status`, `git -C "$@" status`, `git -C {a,commit} status`,
		`git -C a* status`, `git -C $'a' status`, `git -C "a status`, `git -C status`+" `x`",
		`git -C . $(echo commit)`, `git -c a.b=c "$verb"`)
	for _, shell := range []string{"zsh", "bash"} {
		for i, yes := range asked(t, shell, commit) {
			if !yes {
				t.Errorf("%s does not ask about %q", shell, commit[i])
			}
		}
	}
}

func TestTheShellDoesNotAskAboutALineThatOnlyReads(t *testing.T) {
	reads := []string{
		`ls -la`,
		`npm run deploy`,
		`cat .git/config`,
		`cd ~/github && ls`,
		`npm run deploy:git`,
		`git`,
		`git status --short`,
		`"git" status`,
		`git config --get user.email`,
		`git status --short && git diff --stat`,
		`git log --oneline -5; git status`,
		`git --no-pager log -3 | head`,
		`git -P diff`,
		`git status 2>&1 | less`,
		`git status>/tmp/x`,
		"git status\ngit log",
		`git log --oneline | grep fix`,
		`git remote -v`,
		`git rev-parse HEAD`,
		`git -C . status --short`,
		`git -c color.ui=false status --short`,
		`git -C . -c color.ui=false status`,
		`git -c color.ui=false -C ../other log -1`,
		`git -c a.b=1 -c c.d=2 diff`,
		`git -C a -C b rev-parse HEAD`,
		`git -C . --no-pager log -3`,
		`git --no-pager -c core.quotepath=off status`,
		`git -C "my repo" status`,
		`git -C 'my repo' status`,
		`git -C my\ repo status`,
		`git -C "$PWD" status`,
		`git -C "${repo}/sub" status`,
		`git -c user.name="Jane Doe" log`,
		`git -c core.pager='less -R' log`,
		`git -C ~/github/site status && git -C ~/git/tool status`,
		"git\t-C .\tstatus",
		`git log --grep 'fix it' && git -C . status`,
		`/usr/bin/git -C . status`,
	}
	for verb := range gitOwn {
		if !commits[verb] {
			reads = append(reads, "git "+verb+" x")
		}
	}
	for _, shell := range []string{"zsh", "bash"} {
		for i, yes := range asked(t, shell, reads) {
			if yes {
				t.Errorf("%s asks about %q", shell, reads[i])
			}
		}
	}
}

func commitsSomething(commands []Command) bool {
	for _, c := range commands {
		if c.Commit {
			return true
		}
	}
	return false
}

// Bash parts a line in a time that grows with its square, so a long one is left to the judge.
func TestTheShellLeavesAVeryLongLineToTheJudge(t *testing.T) {
	long := strings.Repeat(`echo "a word" ; `, 100) + "git status"
	for _, shell := range []string{"zsh", "bash"} {
		if !asked(t, shell, []string{long})[0] {
			t.Errorf("%s reads a line of %d characters itself", shell, len(long))
		}
	}
}

// With the folders not read or coswitch not heard from, the shell alone says which lines it would have
// been asked about: those are told they were not checked, and no ordinary one is.
func TestTheShellSaysWhichLinesItWouldHaveAskedAbout(t *testing.T) {
	commits := []string{`git commit -m x`, `git -C ../other commit -m x`, `cd ../other && git commit`, `git ci`, `git pull`}
	ordinary := []string{`ls`, `ls -la 2>&1`, `cd ../other`, `git status`, `git log --oneline | head`, `cat .git/config`,
		`grep -E "commit|push" notes`, `echo "a; ./deploy"`, `echo a\;b`, `(( i++ ))`, `[[ -n $x && -f y ]]`,
		`find . -name '*.go'`, `source ~/.zshrc`, `. .venv/bin/activate`, `node --version`, `command -v node`,
		`FOO=1`, `vim deploy.sh`, `coswitch hold off`, `for f in *; do cat "$f"; done`, `git tag`, `git tag -l 'v1*'`,
		`git tag -d v1`}
	for _, shell := range []string{"zsh", "bash"} {
		for _, c := range []struct {
			mode  string
			lines []string
			want  bool
		}{
			{"all", slices.Concat(heldLines, commits), true},
			{"commits", commits, true},
			{"all", ordinary, false},
			{"commits", slices.Concat(ordinary, []string{`npm run deploy`, `git tag -a v1 -m one`}), false},
		} {
			got := filtered(t, shell, "_coswitch_hold_mode="+c.mode+" _coswitch_hold_looks", c.lines)
			for i, yes := range got {
				if yes != c.want {
					t.Errorf("%s with %s held says %v of %q", shell, c.mode, yes, c.lines[i])
				}
			}
		}
	}
}

func TestTheShellsListOfHarmlessCommandsIsTheJudges(t *testing.T) {
	code, err := terminal.Init("zsh")
	if err != nil {
		t.Fatal(err)
	}
	_, list, found := strings.Cut(code, "case ' cd ")
	list, _, ends := strings.Cut(list, "' in")
	if !found || !ends {
		t.Fatal("the shell's list is gone")
	}
	want := maps.Clone(harmless)
	delete(want, "find") // both look at what these run
	delete(want, "fd")
	got := set("cd " + list)
	for word := range want {
		if !got[word] {
			t.Errorf("the shell takes %q to do something", word)
		}
	}
	for word := range got {
		if !want[word] {
			t.Errorf("the judge does not know %q to be harmless", word)
		}
	}
}
