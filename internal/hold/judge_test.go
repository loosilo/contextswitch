package hold

import (
	"slices"
	"strings"
	"testing"
)

// The design's table of lines typed with no thought of which work they belong to.
var harmlessLines = []string{
	`ls | wc -l`,
	`cat README.md | head -1`,
	`git log | head`,
	`git status && git diff`,
	`ps`,
	`ps aux | grep node | grep -v grep`,
	`sort README.md`,
	`sort README.md | uniq -c > /tmp/x`,
	`node --version`,
	`python3 --version && node -v`,
	`npm -v`,
	`git tag`,
	`git tag -l`,
	`git tag --list 'v*'`,
	`git tag -d v1`,
	`git tag v1.2`,
	`git -C ~/work/bakery status`,
	`git stash list`,
	`git rebase --abort`,
	`git commit --dry-run`, `git commit --short`, `git commit --porcelain`, `git commit --long`,
	`git merge --ff-only origin/main`,
	`git pull --ff-only`,
	`git merge --squash topic`,
	`git merge --no-commit topic`,
	`git cherry-pick -n abc1234`,
	`git cherry-pick --no-commit abc1234`,
	`git revert -n HEAD`,
	`git revert --no-commit HEAD`,
	`gs`,
	`g status`,
	`ls -la 2>&1 | less`,
	`ls &>/dev/null; pwd`,
	`find . -name '*.py' | xargs wc -l`,
	`find . -name '*.tmp' -delete`,
	`find . -name '*.py' -exec grep -l foo {} \;`,
	`for f in *.txt; do echo $f; done`,
	`if [ -f x ]; then cat x; fi`,
	`[ -f x ] && cat x`,
	`source .venv/bin/activate`,
	`. ~/.zshrc`,
	`echo "a && ./deploy; b"`,
	`echo 'a | shipit'`,
	`grep "commit" notes.txt`,
	`FOO=1`,
	`FOO=1 env | sort`,
	`export API_URL=x && echo $API_URL`,
	`printf '%s\n' "$(cat README.md)"`,
	`time ls`,
	`sudo ls /root`,
	`/bin/ls`,
	`direnv allow`,
	`coswitch use bikes && ls`,
	`git add . && git push`,
	`code .`,
	`wc -l < README.md`,
	`cat <<< "hi; ./deploy"`,
	`{ ls; pwd; }`,
	`(cd theme && ls)`,
	`date; whoami`,
	`diff <(sort a) <(sort b)`,
	`tar czf x.tgz theme`,
}

// The design's table of lines that would use a piece of work's settings, or may.
var heldLines = []string{
	`./check`,
	`npm test`,
	`npm run deploy`,
	`python3 summary.py`,
	`python3 summary.py | head`,
	`cat x | ./load`,
	`ls && ./deploy`,
	`ls; ./deploy`,
	`ls & ./deploy`,
	`git status && git commit -m "a && b"`,
	`git add . && git commit -qm First`,
	`git commit`,
	`git -C theme commit -m x`,
	`git -c user.name=x commit -m x`,
	`git tag -a v1 -m one`,
	`git tag -m one v1`,
	`git tag -am one v1`,
	`git merge main`,
	`git pull`,
	`git pull --rebase --ff-only`,
	`git merge -n main`,
	`git cherry-pick abc1234`,
	`git revert HEAD`,
	`gc -m x`,
	`g commit -m x`,
	`ship`,
	`sudo ./deploy`,
	`time ./deploy`,
	`FOO=1 ./deploy`,
	`env FOO=1 ./deploy`,
	`find . -name '*.sql' | xargs -n 1 psql -f`,
	`find . -name '*.sql' -exec psql -f {} \;`,
	`for f in *.sql; do psql -f $f; done`,
	`if true; then ./deploy; fi`,
	`echo "$(./token)"`,
	"echo `./token`",
	`source ./deploy.sh`,
	`shipit`,
	`make`,
	`psql`,
	`(cd theme && make)`,
	`bash -c 'ls'`,
	`diff <(./a) <(./b)`,
	`node`,
}

var tableAliases = map[string]string{"gs": "git status", "gc": "git commit", "ll": "ls -l", "ls": "ls -G", "ship": "npm run deploy", "g": "git"}

func TestHarmlessLinesRunWithoutAWord(t *testing.T) {
	j := Judge{Aliases: tableAliases}
	for _, line := range harmlessLines {
		if got := j.Line(line); len(got) != 0 {
			t.Errorf("%s: would be stopped for %q", line, words(got))
		}
	}
}

func TestOtherLinesAreLookedAt(t *testing.T) {
	j := Judge{Aliases: tableAliases}
	for _, line := range heldLines {
		if got := j.Line(line); len(got) == 0 {
			t.Errorf("%s: runs without a word", line)
		}
	}
}

// What the table does not have, each met in an ordinary day.
func TestJudge(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string // the commands looked at
	}{
		{"..", nil},
		{"...", nil},
		{"theme/", nil},
		{"../theme/", nil},
		{"", nil},
		{"   ", nil},
		{"# ./deploy", nil},
		{"ls # && ./deploy", nil},
		{"ls\n./deploy", []string{"./deploy"}},
		{"ls \\\n  -la", nil},
		{"git commit -m 'one\ntwo'", []string{"git commit -m one\ntwo"}},
		{`echo "a \" && ./x"`, nil},
		{`echo $'it\'s; ./x'`, nil},
		{`echo $((1 + (2 * 3))) && ((i++))`, nil},
		{`for ((i=0; i<3; i++)); do echo $i; done`, nil},
		{`[[ -f a && -n $b ]] && echo`, nil},
		{`case $x in a) echo ;; *) ./deploy ;; esac`, []string{"./deploy"}},
		{`case $x in a|b) echo ;; (c) ls ;; esac; make`, []string{"make"}},
		{`f() { ./deploy; }`, nil},
		{`function f { ./deploy; }; ls`, nil},
		{`diff <(sort a) notes.txt`, nil},
		{"cat <<EOF > x\n./deploy\nEOF\nls", nil},
		{"cat <<'EOF'\n$(./token)\nEOF", nil},
		{"cat <<EOF\n$(./token)\nEOF", []string{"./token"}},
		{`x=$(./token) ls`, []string{"./token"}},
		{`command -v node`, nil},
		{`sudo -u deploy ./x`, []string{"./x"}},
		{`sudo -v`, nil},
		{`ls | xargs`, nil},
		{`nice -n 10 make`, []string{"make"}},
		{`z bikes`, nil},
		{`! ./check`, []string{"./check"}},
		{`coswitch use bikes && ./deploy`, nil},
		{`coswitch back; git commit -m x`, nil},
		{`coswitch list && ./deploy`, []string{"./deploy"}},
		{`2>/dev/null ./check`, []string{"./check"}},
		{`>out ls`, nil},
		{`make 2>&1 | tee log`, []string{"make"}},
		{`git merge --abort && git cherry-pick --quit`, nil},
		{`git merge-base a b`, nil},
		{`git revert HEAD`, []string{"git revert HEAD"}},
		{`/usr/bin/git commit -m x`, []string{"/usr/bin/git commit -m x"}},
		{`git --git-dir=.git --work-tree . commit`, []string{"git --git-dir=.git --work-tree . commit"}},
		{`echo "unfinished`, nil},
		{`make "unfinished`, []string{"make unfinished"}},
		{`ls &&`, nil},
		{`)))`, nil},
		{`echo ${x:-$(./token)}`, []string{"./token"}},
	} {
		var got []string
		for _, cmd := range (&Judge{}).Line(c.line) {
			got = append(got, strings.Join(cmd.Words, " "))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: looked at %q, want %q", c.line, got, c.want)
		}
	}
}

func TestJudgeFollowsTheLineIntoFolders(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string // each command looked at, after the folders the line goes into
	}{
		{`cd ~/work/a && ./x`, []string{"~/work/a: ./x"}},
		{`cd a; cd b && ./x`, []string{"a b: ./x"}},
		{`(cd theme && make) && ./x`, []string{"theme: make", ": ./x"}},
		{`pushd a && ./x`, []string{"a: ./x"}},
		{`cd && ./x`, []string{"~: ./x"}},
		{`cd -P -- a && ./x`, []string{"a: ./x"}},
		{`git -C theme commit -m x`, []string{"theme: git -C theme commit -m x"}},
		{`cd a && git -C b commit`, []string{"a b: git -C b commit"}},
	} {
		var got []string
		for _, cmd := range (&Judge{}).Line(c.line) {
			got = append(got, strings.Join(cmd.Dirs, " ")+": "+strings.Join(cmd.Words, " "))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.line, got, c.want)
		}
	}
}

func TestJudgeKeepsWhatIsSetInFront(t *testing.T) {
	got := (&Judge{Aliases: map[string]string{"work": "GIT_AUTHOR_EMAIL=a@b.example git"}}).Line(`env X=1 work commit -m x`)
	if len(got) != 1 || !got[0].Commit || !slices.Equal(got[0].Env, []string{"X=1", "GIT_AUTHOR_EMAIL=a@b.example"}) {
		t.Fatalf("%+v", got)
	}
}

// git's own aliases are no words the shell knows: git is asked.
func TestJudgeOpensGitAliases(t *testing.T) {
	asked := []string{}
	j := Judge{GitAlias: func(_ []string, name string) string {
		asked = append(asked, name)
		return map[string]string{"ci": "commit -v", "st": "status", "ship": "!./deploy && git push", "loop": "loop"}[name]
	}}
	for line, held := range map[string]bool{"git ci -m x": true, "git st": false, "git ship": true, "git loop": false, "git status": false, "git log": false} {
		if got := len(j.Line(line)) > 0; got != held {
			t.Errorf("%s: held %v, want %v", line, got, held)
		}
	}
	if slices.Contains(asked, "status") || slices.Contains(asked, "log") {
		t.Errorf("git was asked about its own commands: %q", asked)
	}
}

func words(cmds []Command) []string {
	var out []string
	for _, c := range cmds {
		out = append(out, strings.Join(c.Words, " "))
	}
	return out
}
