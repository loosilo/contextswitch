package e2e

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

const holdPrompt = "hold> "

type holdTerminal struct {
	home, shell string
	raw         *bytes.Buffer // what timed read from the terminal, escapes and all, with a mark for each snap
	size        pty.Winsize   // of the terminal timed opens
}

func newHoldTerminal(t *testing.T, shell string, startup string) holdTerminal {
	t.Helper()
	h := newHome(t, shell)
	h.write(t, ".config/coswitch/config.yaml", `contexts:
  bikes:
    folder: ~/lindgren-bikes
    git: {email: noor@lindgren-bikes.example}
    env: {API_URL: 'https://staging.lindgren-bikes.example', DB_NAME: lindgren_bikes_staging}
  ridge:
    folder: ~/thesis
    env: {SURVEY_DATA: '~/data/ridge', MIN_COUNT: '5'}
  estuary:
    folder: ~/thesis
    env: {SURVEY_DATA: '~/data/estuary', MIN_COUNT: '10'}
  stg:
    folder: ~/parcels
    shipit: stg-eu
    env: {DATABASE_URL: 'postgres://db.stg.parcels.example/parcels', API_BASE: 'https://stg.parcels.example', PENV: stg}
  sidequest:
    folder: ~/sidequest
    env: {API_BASE: 'http://localhost:9999', PENV: side}
`, 0600)
	h.write(t, ".config/coswitch/plugins/shipit.yaml", "about: Where shipit sends work\nsets: SHIP_TARGET\n", 0600)
	h.write(t, "lindgren-bikes/README.md", "# Notes\n", 0600)
	h.write(t, "lindgren-bikes/check", "#!/bin/sh\nprintf 'check ran with %s\\n' \"${DB_NAME-unset}\"\n", 0700)
	h.write(t, "thesis/summary.py", "import os\nprint(os.environ['SURVEY_DATA'] + ' -> 17 plants')\n", 0600)
	h.write(t, "sidequest/shipit", "#!/bin/sh\nprintf 'shipit: sent to %s\\n' \"${SHIP_TARGET-nowhere}\"\n", 0700)
	h.write(t, "parcels/.keep", "", 0600)
	h.write(t, "."+shell+"rc", startup+"\n"+`eval "$(coswitch init `+shell+`)"
PS1='`+holdPrompt+`'
PS2='more> '
alias gs='git status' gc='git commit'
`, 0600)
	h.repository(t, "lindgren-bikes")
	return h
}

// newHome is a home with coswitch on its PATH and a git identity, and nothing else yet.
func newHome(t *testing.T, shell string) holdTerminal {
	t.Helper()
	h := holdTerminal{home: t.TempDir(), shell: shell, raw: &bytes.Buffer{}, size: pty.Winsize{Rows: 34, Cols: 100}}
	if err := os.Mkdir(filepath.Join(h.home, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(world, "bin", "coswitch"), filepath.Join(h.home, "bin", "coswitch")); err != nil {
		t.Fatal(err)
	}
	h.write(t, ".gitconfig", "[user]\nname = Noor\nemail = noor@haddadweb.example\n", 0600)
	return h
}

// repository makes folder a git repository with one commit of what is in it.
func (h holdTerminal) repository(t *testing.T, folder string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "Start"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = filepath.Join(h.home, folder), h.env()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func (h holdTerminal) write(t *testing.T, name, data string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(h.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func (h holdTerminal) env() []string {
	return []string{
		"HOME=" + h.home, "ZDOTDIR=" + h.home, "SHELL=" + h.shell, "TERM=xterm-256color",
		"NO_COLOR=1", "LANG=en_US.UTF-8", "GIT_CONFIG_NOSYSTEM=1", "BASH_SILENCE_DEPRECATION_WARNING=1",
		"GIT_PAGER=cat",          // less, on its way out, can take the first key of the next line a test types
		"skip_global_compinit=1", // as sandbox.sh: Ubuntu's compinit can stop a new zsh at a question
		"PATH=" + filepath.Join(h.home, "bin") + ":" + filepath.Join(h.home, "sidequest") + ":/usr/local/bin:/usr/bin:/bin",
	}
}

func (h holdTerminal) run(t *testing.T, answers []string) string {
	t.Helper()
	args := []string{"-i"}
	if h.shell == "bash" {
		args = append([]string{"--noprofile", "--rcfile", filepath.Join(h.home, ".bashrc")}, args...)
	}
	cmd := exec.Command(h.shell, args...)
	cmd.Dir, cmd.Env = h.home, h.env()
	out, code, err := typed(cmd, answers, 25*time.Second)
	if code != 0 || err != nil {
		t.Fatalf("%s exit %d: %v\n%s", h.shell, code, err, out)
	}
	return string(out)
}

func TestHoldAccidents(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"zsh", "bash"} {
		for _, scene := range []struct {
			name, setup, command, title, result, after string
		}{
			{"commit", "cd lindgren-bikes", "git commit -qm 'Phone number' --allow-empty && printf '\\n== commit-finished ==\\n'", "The commit would be from:",
				"sent as noor@lindgren-bikes.example", "git log -1 --format='sent as %ae'; git rev-list --count HEAD"},
			{"figures", "cd thesis", "python3 summary.py", "SURVEY_DATA would be:", "/data/ridge -> 17 plants", ""},
			{"deploy", "coswitch use stg >/dev/null 2>&1; cd ../sidequest", "shipit", "shipit would be:", "shipit: sent to nowhere", ""},
		} {
			t.Run(shell+"/"+scene.name, func(t *testing.T) {
				t.Parallel()
				h := newHoldTerminal(t, shell, "")
				answers := []string{holdPrompt, "coswitch hold on", "Hold is on.", scene.setup,
					holdPrompt, scene.command, "don't run it", "=1"}
				if scene.after != "" {
					// Wait for output from the original commit and then ask Git what it recorded.
					answers = append(answers, "\n== commit-finished ==\n", scene.after,
						scene.result+"\n2\n", "=", // "=" sends nothing: the prompt after the count is awaited too
						holdPrompt, "exit")
				} else {
					answers = append(answers, scene.result, "exit")
				}
				out := h.run(t, answers)
				t.Logf("\n%s", out)
				for _, want := range []string{"Not run yet.", scene.title, scene.result} {
					if strings.Count(out, want) != 1 {
						t.Errorf("expected exactly one %q in:\n%s", want, out)
					}
				}
				if scene.after != "" && !strings.Contains(out, "\n2\n") {
					t.Errorf("expected one new commit:\n%s", out)
				}
			})
		}
	}
}

// These are the lines typed into both shells in the design's proto/lines.py.
func TestHoldDesignLines(t *testing.T) {
	t.Parallel()
	pass := []string{
		"ls | wc -l", "cat README.md | head -1", "git log | head", "git status && git diff | cat", "ps",
		"sort README.md", "node --version", "git tag -l", "git tag v1", "git stash list", "gs",
		"[ -f README.md ] && cat README.md", "for f in *.md; do echo $f; done", `echo "a && ./check; b"`,
		"find . -name '*.md' | xargs wc -l", "echo hi > note.txt; cat note.txt", "git add . && git status",
		"date; whoami", "sed -n 1p README.md | tr a-z A-Z", "env | sort | head -2",
	}
	wait := []string{
		"./check", "cat README.md | ./check", "ls && ./check", "ls; ./check",
		"git status && git commit -qm x", "git tag -a v2 -m two", "gc -m x", "FOO=1 ./check",
		"for f in *.md; do ./check; done", "find . -name '*.md' | xargs ./check", "time ./check", "python3 -c 1",
	}
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			startup := ""
			if shell == "bash" {
				startup = `hook() { :; }
if (( BASH_VERSINFO[0] >= 5 )); then PROMPT_COMMAND=(hook); else PROMPT_COMMAND=hook; fi
trap 'case "$BASH_COMMAND" in "echo debug-probe") echo seen >>"$HOME/debug.log";; esac' DEBUG`
			}
			h := newHoldTerminal(t, shell, startup)
			args := []string{holdPrompt, "coswitch hold on", "Hold is on.", "cd lindgren-bikes"}
			for i, line := range pass {
				args = append(args, holdPrompt, fmt.Sprintf("%s; printf '\\n== harmless-%02d ==\\n'", line, i))
			}
			for i, line := range wait {
				if i == 0 {
					args = append(args, holdPrompt, line)
				}
				next := "exit"
				if i+1 < len(wait) {
					next = wait[i+1]
				} else if shell == "bash" {
					next = "echo debug-probe; exit"
				}
				keys := "="
				if shell == "zsh" {
					keys += "\x15" // the held line is still in the editor after Escape
				}
				args = append(args, "don't run it", "={esc}", holdPrompt, keys+next+"{enter}")
			}
			out := h.run(t, args)
			if n := strings.Count(out, "Not run yet."); n != len(wait) {
				t.Errorf("held %d lines, want %d:\n%s", n, len(wait), out)
			}
			for i := range pass {
				if want := fmt.Sprintf("\n== harmless-%02d ==\n", i); !strings.Contains(out, want) {
					t.Errorf("no result for %q:\n%s", pass[i], out)
				}
			}
			if strings.Contains(out, "check ran with") {
				t.Errorf("a cancelled command ran:\n%s", out)
			}
			if shell == "bash" {
				got, err := os.ReadFile(filepath.Join(h.home, "debug.log"))
				if err != nil || string(got) != "seen\n" {
					t.Errorf("user DEBUG action: %q, %v", got, err)
				}
			}
			log := exec.Command("git", "rev-list", "--count", "HEAD")
			log.Dir, log.Env = filepath.Join(h.home, "lindgren-bikes"), h.env()
			if out, err := log.Output(); err != nil || string(out) != "1\n" {
				t.Errorf("a cancelled commit ran: %s (%v)", out, err)
			}
		})
	}
}

func TestHoldAnswers(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		asked := func(key string) at { return at{after: "don't run it", pause: 300 * time.Millisecond, send: key} }
		out := h.timed(t, started(
			// A 1 typed ahead, then Enter, which is no answer, then Esc.
			at{after: holdPrompt, pause: 0, send: "./check\r1"},
			asked("\r"),
			at{after: "", pause: 900 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, pause: 0, send: clearLine(shell) + "./check\r"},
			asked("\x03"),
			at{after: holdPrompt, pause: 0, send: clearLine(shell) + "./check\r"},
			asked("r"),
			at{after: "check ran with unset", pause: 0, send: ""},
			at{after: holdPrompt, pause: 0, send: "./check\r"},
			at{after: "check ran with unset", pause: 0, send: ""},
			at{after: holdPrompt, pause: 0, send: "git commit -qm test --allow-empty\r"},
			asked("r"),
			at{after: holdPrompt, pause: 0, send: "exit\r"},
		))
		if strings.Count(out, "check ran with") != 2 || strings.Count(out, "Not run yet.") != 4 ||
			strings.Contains(out, "Switched to") || strings.Contains(out, "check ran with lindgren") {
			t.Fatalf("ahead key, Esc, Ctrl-C or r mishandled:\n%s", out)
		}
	})
}

func TestHoldCancelledOrFailedSwitchDoesNotRunTheLine(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"zsh", "bash"} {
		for _, action := range []string{"cancelled", "failed"} {
			t.Run(shell+"/"+action, func(t *testing.T) {
				t.Parallel()
				h := newHoldTerminal(t, shell, "")
				if action == "cancelled" {
					h.write(t, ".config/coswitch/config.yaml", "contexts:\n  bikes: {confirm: true, folder: ~/lindgren-bikes, DB_NAME: bikes}\n", 0600)
				} else {
					h.replaceBinary(t, `case "$*" in "hold switch "*) echo "test switch failed" >&2; exit 1 ;; esac`)
				}
				answers := []string{holdPrompt, "coswitch hold on", "Hold is on.", "cd lindgren-bikes",
					holdPrompt, "./check", "don't run it", "=1"}
				if action == "cancelled" {
					answers = append(answers, "Reason (empty to cancel): ", "={enter}", "Cancelled;")
				} else {
					answers = append(answers, "test switch failed")
				}
				clear := ""
				if shell == "zsh" {
					clear = "\x15"
					answers = append(answers, "=", holdPrompt+"./check")
				}
				answers = append(answers, "="+clear+"exit{enter}")
				out := h.run(t, answers)
				if strings.Contains(out, "check ran with") {
					t.Fatalf("the line ran after the %s switch:\n%s", action, out)
				}
			})
		}
	}
}

// replaceBinary adds a test-only stage in front of the built binary, with the installed name.
func (h holdTerminal) replaceBinary(t *testing.T, action string) {
	t.Helper()
	if err := os.Remove(filepath.Join(h.home, "bin", "coswitch")); err != nil {
		t.Fatal(err)
	}
	h.write(t, "bin/coswitch", "#!/bin/sh\n"+action+"\nexec "+fmt.Sprintf("%q", filepath.Join(world, "bin", "coswitch"))+" \"$@\"\n", 0700)
}

func TestHoldFailsOpenWhenTheBinaryChanges(t *testing.T) {
	// Not parallel, unlike the rest: it bounds how long a line takes beside a binary that hangs.
	old, err := released()
	if err != nil {
		t.Fatal(err)
	}
	if !old {
		t.Fatal("the 0.2.1 source tag is needed for the hold compatibility test")
	}
	for _, shell := range []string{"zsh", "bash"} {
		for _, mode := range []string{"missing", "hanging", "chatty", "0.2.1"} {
			t.Run(shell+"/"+mode, func(t *testing.T) {
				t.Parallel()
				h := newHoldTerminal(t, shell, "")
				replace := "rm ~/bin/coswitch"
				switch mode {
				case "hanging", "chatty": // chatty says something first, as a broken wrapper might
					script := "#!/bin/sh\nexec /bin/sleep 15\n"
					if mode == "chatty" {
						script = "#!/bin/sh\necho warning\nexec /bin/sleep 15\n"
					}
					h.write(t, "replacement/coswitch", script, 0700)
					replace += "; mv ~/replacement/coswitch ~/bin/coswitch"
				case "0.2.1":
					replace += fmt.Sprintf("; ln -s %q ~/bin/coswitch", filepath.Join(world, "coswitch-0.2.1"))
				}
				var entered, ran time.Time
				out := h.timed(t, started(
					at{after: holdPrompt, send: replace + "\r"},
					at{after: holdPrompt, send: "./check\r", when: &entered},
					at{after: "check ran with unset", when: &ran},
					at{after: holdPrompt, send: "exit\r"},
				))
				if strings.Contains(out, "Not run yet.") || strings.Count(out, "check ran with unset") != 1 {
					t.Fatalf("changed binary interrupted the line:\n%s", out)
				}
				if took := ran.Sub(entered); took >= 3*time.Second {
					t.Fatalf("the line took %s with a %s binary", took, mode)
				}
			})
		}
	}
}

func TestHoldOffAndRightFolderStartNoProbe(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, shell, "")
			h.replaceBinary(t, `case "$*" in "hold ask "*|"hold places") echo probed >>"$HOME/probes" ;; esac`)
			out := h.run(t, []string{
				holdPrompt, "cd lindgren-bikes", holdPrompt, "./check", "check ran with unset", "coswitch use bikes",
				"Switched to bikes", "coswitch hold on", "Hold is on.", "./check",
				"check ran with lindgren_bikes_staging", "coswitch hold off", "Hold is off", "./check",
				"check ran with lindgren_bikes_staging", "exit",
			})
			got, err := os.ReadFile(filepath.Join(h.home, "probes"))
			if !os.IsNotExist(err) || strings.Contains(out, "Not run yet.") {
				t.Fatalf("hold did work on the fast path: probes %q (%v)\n%s", got, err, out)
			}
		})
	}
}

func TestHoldZshJudgesTheTargetDirectoryAndKeepsTheOriginalLine(t *testing.T) {
	t.Parallel()
	for _, line := range []struct{ command, homeCheck string }{
		{"cd lindgren-bikes && ./check", "echo cwd:${PWD##*/}"},
		{"git -C lindgren-bikes commit -qm target --allow-empty && echo committed", "echo cwd:${PWD##*/}"},
	} {
		t.Run(strings.Fields(line.command)[0], func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, "zsh", "")
			result := "\ncommitted\n"
			if strings.HasPrefix(line.command, "cd ") {
				result = "check ran with lindgren_bikes_staging"
			}
			out := h.run(t, []string{
				holdPrompt, "coswitch hold on", "Hold is on.", line.command,
				"don't run it", "=1", result, line.homeCheck,
				"\ncwd:", "exit",
			})
			dir := filepath.Base(h.home)
			if strings.HasPrefix(line.command, "cd ") {
				dir = "lindgren-bikes"
			}
			if !strings.Contains(out, "\ncwd:"+dir+"\n") || strings.Count(out, "Not run yet.") != 1 {
				t.Fatalf("the target directory was applied twice or judged from the wrong place:\n%s", out)
			}
		})
	}
}

func TestHoldDoesNotHookAScriptOrAnInteractiveShellFromRun(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, shell, "")
			startup := filepath.Join(h.home, "."+shell+"rc")
			f, err := os.OpenFile(startup, os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = fmt.Fprintln(f, `[ -z "${in_coswitch_run-}" ] || PS1='inside> '`)
			if closing := f.Close(); err != nil || closing != nil {
				t.Fatalf("set nested prompt: %v %v", err, closing)
			}
			nested, script := shell+" -d -i", shell+" -f ~/script"
			if shell == "bash" {
				nested, script = "bash --noprofile --rcfile ~/.bashrc -i", "bash --noprofile ~/script"
			}
			h.write(t, "script", `eval "$(coswitch init `+shell+`)"
./check
`, 0600)
			out := h.run(t, []string{
				holdPrompt, "coswitch hold on", "Hold is on.", "cd lindgren-bikes",
				holdPrompt, "coswitch run stg -- " + script, "check ran with unset", "coswitch run stg -- " + nested,
				"inside> ", "./check", "check ran with unset", "exit", holdPrompt, "exit",
			})
			if strings.Count(out, "check ran with unset") != 2 || strings.Contains(out, "Not run yet.") {
				t.Fatalf("a non-interactive or nested shell had hold installed:\n%s", out)
			}
		})
	}
}

func TestHoldProbeDoesNotRunInsideAPlugin(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "zsh", "")
	h.write(t, ".config/coswitch/config.yaml", "contexts:\n  bikes: {folder: ~/lindgren-bikes, probed: bikes}\n", 0600)
	h.write(t, ".config/coswitch/plugins/probed", `#!/bin/sh
case "$1" in
  describe) printf 'destination\tThe project\n' ;;
  apply)
    # A nested apply would fail before it could launch another process.
    mkdir "$HOME/probe-started" || exit 9
    printf './check' | coswitch hold ask zsh 80 plain > "$HOME/plugin-reply" || exit
    printf 'DB_NAME=%s\n' "$COSWITCH_DESTINATION"
    ;;
esac
`, 0700)
	out := h.run(t, []string{
		holdPrompt, "coswitch hold on", "Hold is on.", "cd lindgren-bikes",
		// Enter runs no plugin: it is the switch that does.
		holdPrompt, "./check", "don't run it", "=1", "check ran with", "exit",
	})
	result, err := os.ReadFile(filepath.Join(h.home, "plugin-reply"))
	if err != nil || string(result) != "\x00" || strings.Count(out, "Not run yet.") != 1 { // a NUL alone: the line may run
		t.Fatalf("the plugin's coswitch answered hold: %q, %v\n%s", result, err, out)
	}
}

func TestHoldBashSwitchBeforePipelineCommand(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "bash", "set -u")
	out := h.run(t, []string{
		holdPrompt, `eval "$(coswitch init bash)"`, holdPrompt, "coswitch hold on",
		"Hold is on.", "cd lindgren-bikes", holdPrompt, "cat README.md | ./check",
		"don't run it", "=1", "check ran with lindgren_bikes_staging", "exit",
	})
	if strings.Count(out, "check ran with") != 1 || strings.Count(out, "Not run yet.") != 1 {
		t.Fatalf("the pipeline command did not run once after switching:\n%s", out)
	}
}

func TestHoldSuggestsTheReloadInAnOpenTerminalAfterUpdate(t *testing.T) {
	t.Parallel()
	old, err := released()
	if err != nil || !old {
		t.Fatalf("the 0.2.1 source tag is needed for the hold update test: %v", err)
	}
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, shell, "")
			reload := `eval "$(coswitch init ` + shell + `)"`
			startup := fmt.Sprintf("eval \"$(%q init %s)\"\nPS1='%s'\n", filepath.Join(world, "coswitch-0.2.1"), shell, holdPrompt)
			h.write(t, "."+shell+"rc", startup, 0600)
			out := h.run(t, []string{
				holdPrompt, "coswitch hold on", reload, reload, holdPrompt, "cd lindgren-bikes", holdPrompt, "./check",
				"don't run it", "=1", "check ran with lindgren_bikes_staging", "exit",
			})
			if strings.Count(out, "check ran with lindgren_bikes_staging") != 1 {
				t.Fatalf("the suggested reload did not add hold to the old terminal:\n%s", out)
			}
		})
	}
}

func TestHoldIgnoresAnArrowKey(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		out := h.timed(t, started(
			at{after: holdPrompt, pause: 0, send: "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b[B"},
			at{after: "", pause: 900 * time.Millisecond, send: "1"},
			at{after: "check ran with lindgren_bikes_staging", pause: 0, send: ""},
			at{after: holdPrompt, pause: 0, send: "exit\r"},
		))
		if strings.Count(out, "check ran with") != 1 {
			t.Fatalf("the arrow key changed what ran:\n%s", out)
		}
	})
}

// zsh redraws the prompt after the answer, and must not go up over what has been said by then.
func TestHoldLeavesWhatItSaidOnTheScreen(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"zsh", "bash"} {
		for name, prompt := range map[string]string{"one line prompt": holdPrompt, "three line prompt": `\nfirst\nsecond\n` + holdPrompt} {
			t.Run(shell+"/"+name, func(t *testing.T) {
				t.Parallel()
				h := newHoldTerminal(t, shell, "")
				h.after(t, "PS1=$'"+prompt+"'")
				const config = `contexts:
  bikes: {folder: ~/lindgren-bikes, DB_NAME: bikes, docker: {context: bikes-server}}
  live: {folder: ~/parcels, DB_NAME: live, confirm: true}
`
				h.write(t, ".config/coswitch/config.yaml", config, 0600)
				asked := func(key string) at { return at{after: "don't run it", pause: 300 * time.Millisecond, send: key} }
				settled := func(snap, send string) at {
					return at{after: holdPrompt, pause: 500 * time.Millisecond, snap: snap, send: send}
				}
				changed := asked("1")
				changed.do = func() { h.write(t, ".config/coswitch/config.yaml", config+"# changed\n", 0600) }
				h.timed(t, started(
					at{after: holdPrompt, send: "./check\r"},
					asked("1"),
					at{after: "check ran with bikes"},
					settled("note", "cd ../parcels\r"),
					at{after: holdPrompt, send: "python3 -c 1\r"},
					asked("1"),
					at{after: "Reason (empty to cancel): ", send: "\r"},
					at{after: "Cancelled;"},
					settled("cancel", clearLine(shell)+"python3 -c 2\r"),
					changed,
					at{after: "contexts changed"},
					settled("error", clearLine(shell)+"exit 0\r"),
				))
				screens := h.screens(t)
				for snap, wants := range map[string][]string{
					"note":   {"switch to bikes, then run it", "note: docker has no context bikes-server", "check ran with bikes"},
					"cancel": {"Reason (empty to cancel):", "Cancelled; this terminal is unchanged."},
					"error":  {"contexts changed while the line was waiting; run the command again"},
				} {
					for _, want := range wants {
						if !strings.Contains(screens[snap], want) {
							t.Errorf("%q is not on the screen after the %s:\n%s", want, snap, screens[snap])
						}
					}
				}
			})
		}
	}
}

// With nothing of the folder's to switch to, the question offers no number and a number does nothing.
func TestHoldAsksWhenNoContextCanBeSwitchedTo(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		h.write(t, ".config/coswitch/config.yaml",
			"contexts:\n  bikes: {folder: ~/lindgren-bikes, DB_NAME: bikes, venv: {path: ~/no-venv}}\n", 0600)
		asked := func(key string) at { return at{after: "don't run it", pause: 300 * time.Millisecond, send: key} }
		out := h.timed(t, started(
			at{after: holdPrompt, send: "./check\r"},
			asked("1"),
			at{pause: 900 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, send: clearLine(shell) + "./check\r"},
			asked("r"),
			at{after: "check ran with unset"},
			at{after: holdPrompt, send: "exit 0\r"},
		))
		if !strings.Contains(out, "bikes can't be switched to:") || strings.Contains(out, "then run it") ||
			strings.Count(out, "check ran with") != 1 || strings.Count(out, "Not run yet.") != 2 {
			t.Fatalf("a context that cannot be switched to was mishandled:\n%s", out)
		}
	})
}

// at is one thing typed: once the terminal shows after, and a pause has passed, send goes in as it is.
type at struct {
	after string
	pause time.Duration
	send  string
	when  *time.Time // if set, when send went in
	do    func()     // if set, done before send goes in
	snap  string     // if set, the screen as it is then is kept under this name, for screens
}

// screens is what a terminal showed at each snap of timed, by name.
func (h holdTerminal) screens(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	recording := filepath.Join(dir, "recording")
	if err := os.WriteFile(recording, h.raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "frames")
	if log, err := exec.Command("go", "run", "./render", recording, out).CombinedOutput(); err != nil {
		t.Fatalf("render: %v\n%s", err, log)
	}
	files, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	screens := map[string]string{}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(out, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		screens[strings.TrimSuffix(f.Name(), ".txt")] = string(data)
	}
	return screens
}

// timed is run for keys that must arrive apart, or while nothing new is drawn.
func (h holdTerminal) timed(t *testing.T, steps []at) string {
	t.Helper()
	args := []string{"-i"}
	if h.shell == "bash" {
		args = []string{"--noprofile", "--rcfile", filepath.Join(h.home, ".bashrc"), "-i"}
	}
	cmd := exec.Command(h.shell, args...)
	cmd.Dir, cmd.Env = h.home, h.env()
	tty, err := pty.StartWithSize(cmd, &h.size)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	var mu sync.Mutex
	var shown []byte
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			mu.Lock()
			h.raw.Write(buf[:n])
			shown = escapes.ReplaceAll(append(shown, buf[:n]...), nil)
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	late := time.AfterFunc(30*time.Second, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	defer late.Stop()
	text := func() string { mu.Lock(); defer mu.Unlock(); return string(shown) }
	from := 0
	for _, step := range steps {
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if i := strings.Index(text()[from:], step.after); i >= 0 {
				from += i + len(step.after)
				break
			}
			if time.Now().After(deadline) {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				t.Fatalf("%s never showed %q:\n%s", h.shell, step.after, text())
			}
		}
		time.Sleep(step.pause)
		if step.snap != "" {
			mu.Lock()
			fmt.Fprintf(h.raw, "@@FRAME %s@@\n", step.snap)
			mu.Unlock()
		}
		if step.do != nil {
			step.do()
		}
		if _, err := tty.WriteString(step.send); err != nil {
			t.Fatalf("type %q: %v\n%s", step.send, err, text())
		}
		if step.when != nil {
			*step.when = time.Now()
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%s: %v\n%s", h.shell, err, text())
	}
	<-read
	return text()
}

// started is what every terminal of these tests begins with: hold on, in bikes' folder, not switched.
func started(more ...at) []at {
	return append([]at{
		{after: holdPrompt, send: "coswitch hold on\r"},
		{after: "Hold is on."},
		{after: holdPrompt, send: "cd lindgren-bikes\r"},
	}, more...)
}

func eachShell(t *testing.T, test func(t *testing.T, shell string)) {
	t.Helper()
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			test(t, shell)
		})
	}
}

// A terminal can report no size at all, as one that nobody sized does. zsh then puts its own terminal
// settings back after each program it runs while Enter is being handled.
func TestHoldAsksOnATerminalWithNoSize(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		h.size = pty.Winsize{}
		out := h.timed(t, started(
			at{after: holdPrompt, send: "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, send: clearLine(shell) + "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "1"},
			at{after: "check ran with lindgren_bikes_staging", send: "exit\r"},
		))
		if strings.Count(out, "check ran with") != 1 {
			t.Errorf("the refused line ran:\n%s", out)
		}
	})
}

// clearLine takes back the line zsh leaves in the editor after Escape.
func clearLine(shell string) string {
	if shell == "zsh" {
		return "\x15"
	}
	return ""
}

func TestHoldSeesACommandTypedOverSeveralLines(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		steps := []at{
			{after: holdPrompt, send: "for n in one two; do\r"},
			{after: "more> ", send: "./check\r"},
		}
		if shell == "zsh" { // it is asked before the loop is closed, and Ctrl-C leaves the loop
			steps = append(steps,
				at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
				at{pause: 300 * time.Millisecond, send: "\x03"},
				at{after: holdPrompt, send: "exit 0\r"})
		} else {
			steps = append(steps,
				at{after: "more> ", send: "done\r"},
				at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
				at{after: holdPrompt, send: "exit 0\r"})
		}
		out := h.timed(t, started(steps...))
		if strings.Contains(out, "check ran with") {
			t.Fatalf("the loop ran without an answer:\n%s", out)
		}
	})
}

func TestHoldLetsAFolderNameThrough(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "zsh", "")
	h.write(t, "lindgren-bikes/theme/.keep", "", 0600)
	startup, err := os.ReadFile(filepath.Join(h.home, ".zshrc"))
	if err != nil {
		t.Fatal(err)
	}
	h.write(t, ".zshrc", "setopt autocd\n"+string(startup)+"alias -g ...='../..'\n", 0600)
	out := h.timed(t, started(
		at{after: holdPrompt, pause: 0, send: "theme\r"},
		at{after: holdPrompt, pause: 0, send: "..\r"},
		at{after: holdPrompt, pause: 0, send: "theme/\r"},
		at{after: holdPrompt, pause: 0, send: "...\r"},
		at{after: holdPrompt, pause: 0, send: "echo in:${PWD##*/}\r"},
		at{after: holdPrompt, pause: 0, send: "exit\r"},
	))
	if strings.Contains(out, "Not run yet.") || !strings.Contains(out, "\nin:"+filepath.Base(h.home)+"\n") {
		t.Fatalf("moving around by folder name was stopped:\n%s", out)
	}
}

// Tools added after coswitch hook the prompt, as direnv asks to be: their hooks are not typed lines.
func TestHoldLeavesPromptHooksAlone(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "bash", "")
	startup, err := os.ReadFile(filepath.Join(h.home, ".bashrc"))
	if err != nil {
		t.Fatal(err)
	}
	h.write(t, ".bashrc", string(startup)+`
before_hook() { printf 'b'; }
after_hook() { printf 'a'; }
PROMPT_COMMAND="before_hook;${PROMPT_COMMAND}"
PROMPT_COMMAND="${PROMPT_COMMAND};after_hook"
`, 0600)
	out := h.timed(t, started(
		at{after: holdPrompt, pause: 0, send: "echo one\r"},
		at{after: holdPrompt, pause: 0, send: "echo two\r"},
		at{after: holdPrompt, pause: 0, send: "./check\r"},
		at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
		at{after: holdPrompt, pause: 0, send: "exit\r"},
	))
	if n := strings.Count(out, "Not run yet."); n != 1 || strings.Contains(out, "check ran with") {
		t.Fatalf("held %d times, want only ./check:\n%s", n, out)
	}
}

// Bash 5.1 runs each element of a PROMPT_COMMAND array, and tools append to it after coswitch. An older
// Bash runs the first element alone, so coswitch has to be all in that one.
func TestHoldLeavesPromptHooksInAnArrayAlone(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "bash", "early_hook() { printf 'e'; }\nPROMPT_COMMAND=(early_hook)")
	startup, err := os.ReadFile(filepath.Join(h.home, ".bashrc"))
	if err != nil {
		t.Fatal(err)
	}
	h.write(t, ".bashrc", string(startup)+"late_hook() { printf 'l'; }\nPROMPT_COMMAND+=(late_hook)\n", 0600)
	out := h.timed(t, started(
		at{after: holdPrompt, pause: 0, send: "echo one\r"},
		at{after: holdPrompt, pause: 0, send: "./check\r"},
		at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
		at{after: holdPrompt, pause: 0, send: "exit 0\r"},
	))
	if n := strings.Count(out, "Not run yet."); n != 1 || strings.Contains(out, "check ran with") {
		t.Fatalf("held %d times, want only ./check:\n%s", n, out)
	}
}

func TestHoldKeepsTheLastArgumentAndTheExitStatus(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		for name, startup := range map[string]string{"plain": "", "own DEBUG trap": `trap 'true; : other' DEBUG`} {
			if shell == "zsh" && startup != "" {
				continue
			}
			h := newHoldTerminal(t, shell, startup)
			out := h.timed(t, started(
				at{after: holdPrompt, pause: 0, send: "echo first\r"},
				at{after: holdPrompt, pause: 0, send: "echo last=$_\r"},
				at{after: holdPrompt, pause: 0, send: "false\r"},
				at{after: holdPrompt, pause: 0, send: "echo status=$?\r"},
				at{after: holdPrompt, pause: 0, send: "exit\r"},
			))
			if !strings.Contains(out, "\nlast=first\n") || !strings.Contains(out, "\nstatus=1\n") {
				t.Errorf("%s: $_ or $? changed:\n%s", name, out)
			}
		}
	})
}

func TestHoldTakesNoPasteForAnAnswer(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		out := h.timed(t, started(
			at{after: holdPrompt, pause: 0, send: "./check\r"},
			// As a terminal with bracketed paste sends it, and as one without.
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b[200~rm -rf build\x1b[201~"},
			at{after: "", pause: 900 * time.Millisecond, send: "r1 and more\r"},
			at{after: "", pause: 900 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, pause: 0, send: clearLine(shell) + "exit\r"},
		))
		if strings.Contains(out, "check ran with") || strings.Contains(out, "Switched to") {
			t.Fatalf("a paste answered the question:\n%s", out)
		}
	})
}

func TestHoldSaysWhenItThrowsAwayWhatWasTypedAhead(t *testing.T) {
	t.Parallel()
	// zsh with bracketed paste has the whole paste as one line; bash 3.2 has not.
	h := newHoldTerminal(t, "bash", "")
	out := h.timed(t, started(
		at{after: holdPrompt, pause: 0, send: "./check\recho pasted-after\r"},
		at{after: "don't run it", pause: 900 * time.Millisecond, send: "\x1b"},
		at{after: holdPrompt, pause: 0, send: "exit\r"},
	))
	if !strings.Contains(out, "What you typed after it was thrown away.") || strings.Contains(out, "\npasted-after\n") {
		t.Fatalf("typed lines were dropped without a word, or ran:\n%s", out)
	}
}

// A shell that exits on errors must not exit because a line was held or refused.
func TestHoldWithAShellThatStopsOnErrors(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		startup, err := os.ReadFile(filepath.Join(h.home, "."+shell+"rc"))
		if err != nil {
			t.Fatal(err)
		}
		h.write(t, "."+shell+"rc", string(startup)+"set -eu\n", 0600)
		out := h.timed(t, started(
			at{after: holdPrompt, pause: 0, send: "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, pause: 0, send: clearLine(shell) + "[ -e nothing ] && echo there\r"},
			at{after: holdPrompt, pause: 0, send: "echo alive\r"},
			at{after: holdPrompt, pause: 0, send: "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "r"},
			at{after: holdPrompt, pause: 0, send: "echo still; exit 0\r"},
		))
		if !strings.Contains(out, "\nalive\n") || !strings.Contains(out, "\nstill\n") || strings.Count(out, "check ran with unset") != 1 {
			t.Fatalf("the shell did not live through it:\n%s", out)
		}
	})
}

// What is asked on Enter must not be able to open a dialog, sign in or run code of the person's own.
func TestHoldAsksWithoutAPluginOrTheKeychain(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		h.write(t, ".config/coswitch/config.yaml", `contexts:
  bikes:
    folder: ~/lindgren-bikes
    theirs: bikes-project
    DB_NAME: bikes
    secrets: {DB_PASSWORD: bikes/db}
`, 0600)
		h.write(t, ".config/coswitch/plugins/theirs", `#!/bin/sh
case "$1" in
  describe) printf 'project\tThe project\n' ;;
  *) echo "$1" >>"$HOME/ran" ; echo THEIRS=x ;;
esac
`, 0700)
		for _, tool := range []string{"security", "secret-tool"} {
			h.write(t, "bin/"+tool, "#!/bin/sh\necho keychain >>\"$HOME/ran\"\nexit 1\n", 0700)
		}
		out := h.timed(t, started(
			at{after: holdPrompt, pause: 0, send: "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, pause: 0, send: clearLine(shell) + "exit\r"},
		))
		ran, err := os.ReadFile(filepath.Join(h.home, "ran"))
		if !os.IsNotExist(err) {
			t.Errorf("Enter ran %q (%v)", ran, err)
		}
		if !strings.Contains(out, "DB_NAME would be:") || !strings.Contains(out, "Switching also changes") {
			t.Errorf("the line was not held with what it could say:\n%s", out)
		}
	})
}

// A key answers only when it comes alone. Bytes right behind it are a paste or somebody typing on, and
// the question stays open for a key that is meant for it.
func TestHoldTakesAKeyOnlyWhenItComesAlone(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		burst := func(keys string) at { return at{after: "", pause: 900 * time.Millisecond, send: keys} }
		steps := []at{
			{after: holdPrompt, send: "./check\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "git commit -m bread\r"},
			burst("r\r"), burst("1\r"), burst("r\ngit push\necho done\n"),
		}
		// Typed at a person's speed, with no paste about it: the r of "bread" is not an answer either.
		for i, key := range "git bread" {
			pause := 150 * time.Millisecond
			if i == 0 {
				pause = 900 * time.Millisecond
			}
			steps = append(steps, at{after: "", pause: pause, send: string(key)})
		}
		out := h.timed(t, started(append(steps,
			burst("1"),
			at{after: "check ran with lindgren_bikes_staging", send: ""},
			at{after: holdPrompt, send: "exit\r"},
		)...))
		if strings.Count(out, "check ran with") != 1 || strings.Count(out, "Not run yet.") != 1 {
			t.Fatalf("keys that did not come alone answered the question:\n%s", out)
		}
	})
}

func TestHoldTakesCtrlCFromAmongOtherKeys(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		out := h.timed(t, started(
			at{after: holdPrompt, send: "./check\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "x\x03echo left-behind\r"},
			at{after: holdPrompt, send: clearLine(shell) + "exit 0\r"},
		))
		if strings.Contains(out, "check ran with") || strings.Contains(out, "\nleft-behind") {
			t.Fatalf("ctrl-c among other keys did not end it:\n%s", out)
		}
	})
}

// after appends lines to the startup file, after the one that sets coswitch up.
func (h holdTerminal) after(t *testing.T, lines string) {
	t.Helper()
	name := "." + h.shell + "rc"
	rc, err := os.ReadFile(filepath.Join(h.home, name))
	if err != nil {
		t.Fatal(err)
	}
	h.write(t, name, string(rc)+lines+"\n", 0600)
}

// bash-preexec runs an extended pattern over all of PROMPT_COMMAND as it loads, which on Bash 3.2 takes
// many seconds once there are a few hundred characters in it. The loop below is its own.
func TestHoldKeepsPromptCommandShort(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "bash", "")
	h.after(t, `echo "added ${#PROMPT_COMMAND}"
shopt -s extglob
t=$PROMPT_COMMAND nl=$'\n'
while u="${t//?(+([[:blank:]]))[";$nl"]*([[:blank:]]):*([[:blank:]])[";$nl"]*([[:blank:]])/$nl}"; [[ $u != "$t" ]]; do t=$u; done
shopt -u extglob`)
	var shown time.Time
	start := time.Now()
	out := h.timed(t, []at{{after: holdPrompt, send: "exit\r", when: &shown}})
	if took := shown.Sub(start); took > 5*time.Second {
		t.Fatalf("the first prompt took %s:\n%s", took, out)
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(strings.SplitN(out, "added ", 2)[1], "\n", 2)[0]))
	if err != nil || n > 120 {
		t.Fatalf("coswitch put %d characters in PROMPT_COMMAND (%v)", n, err)
	}
}

// A startup file that sets PROMPT_COMMAND itself takes both hooks away when it is read again.
func TestHoldKeepsItsHooksWhenTheStartupFileIsReadAgain(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		startup := ""
		if shell == "bash" {
			// An array, where Bash has them there: assigning a string replaces only its first element.
			startup = "declare -a PROMPT_COMMAND\nPROMPT_COMMAND='history -a'"
		}
		h := newHoldTerminal(t, shell, startup)
		h.write(t, ".config/coswitch/config.yaml", `contexts:
  brief: {expires: 2s, env: {KEPT: brief}}
  bikes: {folder: ~/lindgren-bikes, env: {DB_NAME: bikes}}
`, 0600)
		// Somebody who has said no: the update's question has its own tests.
		h.write(t, ".local/state/coswitch/hold-enabled", "off\n", 0600)
		again := "source ~/." + shell + "rc\r"
		out := h.timed(t, []at{
			{after: holdPrompt, send: again},
			{after: holdPrompt, send: "coswitch use brief\r"},
			{after: holdPrompt, pause: 3 * time.Second, send: "\r"},
			{after: holdPrompt, send: "echo after=${KEPT-gone}\r"},
			{after: holdPrompt, send: "coswitch hold on\r"},
			{after: holdPrompt, send: "cd lindgren-bikes\r"},
			{after: holdPrompt, send: again},
			{after: holdPrompt, send: "./check\r"},
			{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			{after: holdPrompt, send: clearLine(shell) + "exit 0\r"},
		})
		if !strings.Contains(out, "after=gone") || strings.Contains(out, "check ran with") || strings.Count(out, "Not run yet.") != 1 {
			t.Fatalf("reading the startup file again lost a hook:\n%s", out)
		}
	})
}

// A DEBUG trap set while coswitch's own is in place is the person's, or their tool's, and stays.
func TestHoldKeepsADebugTrapSetWhileItIsWatching(t *testing.T) {
	t.Parallel()
	const trap = `trap 'printf "seen:%s\n" "$BASH_COMMAND" >>~/trapped' DEBUG`
	for _, how := range []string{"typed", "by a prompt hook"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, "bash", "")
			first := at{after: holdPrompt, send: trap + "\r"}
			if how == "by a prompt hook" {
				// As bash-preexec does at the first prompt after it was loaded.
				h.after(t, `_late='`+strings.ReplaceAll(trap, `'`, `'\''`)+`'
PROMPT_COMMAND+=$'\n''if [[ -z ${late-} && ${PWD##*/} == lindgren-bikes ]]; then late=1; eval "$_late"; fi'`)
				first = at{after: holdPrompt, send: "\r"}
			}
			out := h.timed(t, started(
				first,
				at{after: holdPrompt, send: "true second\r"},
				at{after: holdPrompt, send: "./check\r"},
				at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
				at{after: holdPrompt, send: "cd\r"},
				at{after: holdPrompt, send: "true third\r"},
				at{after: holdPrompt, send: "trap - DEBUG\r"},
				at{after: holdPrompt, send: "cat ~/trapped\r"},
				at{after: holdPrompt, send: "exit 0\r"},
			))
			if !strings.Contains(out, "seen:true second") || !strings.Contains(out, "seen:true third") || strings.Contains(out, "check ran with") {
				t.Fatalf("their trap was lost, or hold stopped beside it:\n%s", out)
			}
		})
	}
}

// Other tools put a widget of their own on Enter, and put it there again when the startup file is read
// again. Hold stays, and Enter never goes round in a circle.
func TestHoldStaysOnEnterWhenTheStartupFileIsReadAgain(t *testing.T) {
	t.Parallel()
	for tool, startup := range map[string]struct{ before, after string }{
		"a tool before that replaces Enter": {before: "tool-accept() { zle .accept-line }\nzle -N accept-line tool-accept"},
		"a tool before that wraps Enter":    {before: "zle -A accept-line tool-orig\ntool-accept() { zle tool-orig }\nzle -N accept-line tool-accept"},
		"a tool after that wraps Enter": {after: `(( $+widgets[late-orig] )) || { zle -A accept-line late-orig
late-accept() { zle late-orig }
zle -N accept-line late-accept }`},
	} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, "zsh", startup.before)
			h.after(t, startup.after)
			out := h.timed(t, started(
				at{after: holdPrompt, send: "source ~/.zshrc\r"},
				at{after: holdPrompt, send: "./check\r"},
				at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
				at{after: holdPrompt, send: "\x15echo alive=$((1+1))\r"},
				at{after: "alive=2"},
				at{after: holdPrompt, send: "exit 0\r"},
			))
			if strings.Count(out, "Not run yet.") != 1 || strings.Contains(out, "check ran with") {
				t.Fatalf("hold left Enter, or asked twice:\n%s", out)
			}
		})
	}
}

// bash-preexec (under atuin, iTerm2 and others) and, on older Bash, starship take the first command after
// their own prompt hook to be the one typed. coswitch's hook comes after theirs when they are set up
// first, and must hand that mark back: else a line goes unrecorded, or starship counts the time the
// prompt sat idle as the next command's.
func TestHoldLeavesAnotherToolItsFirstCommand(t *testing.T) {
	t.Parallel()
	for tool, startup := range map[string]string{
		"starship": `starship_precmd() { STARSHIP_PREEXEC_READY=true; }
trap '[[ ${STARSHIP_PREEXEC_READY-} != true ]] || { STARSHIP_PREEXEC_READY=false; printf "typed:%s\n" "$BASH_COMMAND" >>~/typed; }' DEBUG
PROMPT_COMMAND=starship_precmd`,
		"bash-preexec": `__bp_interactive_mode() { __bp_preexec_interactive_mode=on; }
trap '[[ -z ${__bp_preexec_interactive_mode-} ]] || { __bp_preexec_interactive_mode=; case $BASH_COMMAND in eval*|__bp*) ;; *) printf "typed:%s\n" "$BASH_COMMAND" >>~/typed ;; esac; }' DEBUG
PROMPT_COMMAND=__bp_interactive_mode`,
	} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			h := newHoldTerminal(t, "bash", startup)
			out := h.timed(t, started(
				at{after: holdPrompt, send: "true beside\r"},
				at{after: holdPrompt, send: "cd\r"},
				at{after: holdPrompt, send: "true home\r"},
				at{after: holdPrompt, send: "cat ~/typed\r"},
				at{after: holdPrompt, send: "exit 0\r"},
			))
			for _, want := range []string{"typed:coswitch hold on", "typed:true beside", "typed:true home"} {
				if !strings.Contains(out, want) {
					t.Fatalf("%s never saw %q:\n%s", tool, want, out)
				}
			}
		})
	}
}

// VS Code's terminal runs what the startup file left in PROMPT_COMMAND inside a function of its own, and
// has a DEBUG trap that marks where each command's output starts. The first lines here are its shape.
func TestHoldWorksWhereAToolRunsThePromptHooksInAFunction(t *testing.T) {
	t.Parallel()
	h := newHoldTerminal(t, "bash", "")
	h.after(t, `editor_precmd() { editor_running=0; }
editor_prompt() { local c; for c in "${__vsc_original_prompt_command[@]}"; do eval "${c:-}"; done; editor_precmd; }
__vsc_prompt_cmd_original() { editor_prompt; }
trap '[[ ${editor_running-} != 0 ]] || { editor_running=1; printf "typed:%s\n" "$BASH_COMMAND" >>~/typed; }' DEBUG
__vsc_original_prompt_command=$PROMPT_COMMAND
PROMPT_COMMAND=__vsc_prompt_cmd_original`)
	out := h.timed(t, started(
		at{after: holdPrompt, send: "true beside\r"},
		at{after: holdPrompt, send: "./check\r"},
		at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
		at{after: holdPrompt, send: "cd\r"},
		at{after: holdPrompt, send: "false\r"},
		at{after: holdPrompt, send: "echo status=$?\r"},
		at{after: holdPrompt, send: "cat ~/typed\r"},
		at{after: holdPrompt, send: "exit 0\r"},
	))
	for _, want := range []string{"status=1", "typed:true beside", "typed:false", "typed:echo status"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q beside a function that runs the prompt hooks:\n%s", want, out)
		}
	}
	if strings.Contains(out, "check ran with") || strings.Contains(out, "typed:eval") {
		t.Fatalf("the line ran, or coswitch's own hook passed for a command:\n%s", out)
	}
}

const holdUnchecked = "hold: this commit was not checked in time. See git log before you push."

// standInGit puts a git in front of the real one, which does what first says before handing over.
func (h holdTerminal) standInGit(t *testing.T, first string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	h.write(t, "bin/git", "#!/bin/sh\n"+first+"\nexec "+fmt.Sprintf("%q", real)+" \"$@\"\n", 0700)
}

func (h holdTerminal) commits(t *testing.T, folder string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-list", "--count", "HEAD")
	cmd.Dir, cmd.Env = filepath.Join(h.home, folder), h.env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// A git that takes a while, on a cold start or a slow disk, is waited for. Three contexts share the
// folder, as the local, staging and live version of one app do: asking git about them one after another
// would take too long.
func TestHoldWaitsForSlowGit(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		h.write(t, ".config/coswitch/config.yaml", `contexts:
  bikes-local: {folder: ~/lindgren-bikes, git: {email: local@lindgren-bikes.example}}
  bikes-staging: {folder: ~/lindgren-bikes, git: {email: staging@lindgren-bikes.example}}
  bikes-live: {folder: ~/lindgren-bikes, git: {email: live@lindgren-bikes.example}}
`, 0600)
		h.standInGit(t, "/bin/sleep 0.4")
		out := h.timed(t, started(
			at{after: holdPrompt, send: "git commit -qm slow --allow-empty\r"},
			at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
			at{after: holdPrompt, send: clearLine(shell) + "exit\r"},
		))
		for _, want := range []string{"Not run yet.", "local@lindgren-bikes.example", "staging@lindgren-bikes.example", "live@lindgren-bikes.example"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
		if n := h.commits(t, "lindgren-bikes"); n != "1" {
			t.Errorf("the held commit ran: %s commits", n)
		}
	})
}

// A git that does not answer lets the commit run, and hold says so: once for each typed line, however
// many commits are on it, and only where it had something to ask. This one is a script whose child
// outlives it, as a wrapper around git can: the line must not wait for that child.
func TestHoldSaysWhenGitDoesNotAnswer(t *testing.T) {
	t.Parallel()
	eachShell(t, func(t *testing.T, shell string) {
		h := newHoldTerminal(t, shell, "")
		cmd := exec.Command("git", "init", "-q", filepath.Join(h.home, "parcels"))
		cmd.Env = h.env()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		h.standInGit(t, `case " $* " in *" var "*) echo >>"$HOME/asked"; /bin/sleep 20; exit 1 ;; esac`)
		commit := func(name string) string {
			return "git commit -qm " + name + " --allow-empty && printf '\\n== " + name + " ==\\n'\r"
		}
		var sent, ran time.Time
		out := h.timed(t, started(
			at{after: holdPrompt, send: "ls; printf '\\n== listed ==\\n'\r"},
			at{after: "\n== listed ==", send: ""},
			at{after: holdPrompt, send: commit("one"), when: &sent},
			at{after: "\n== one ==", send: "", when: &ran},
			at{after: holdPrompt, send: commit("two")},
			at{after: "\n== two ==", send: ""},
			// Two commits on one line: one line says it, and git is not waited for a second time.
			at{after: holdPrompt, send: ": >~/asked && git commit -qm five --allow-empty && git commit -qm six --allow-empty && printf '\\n== asked %d ==\\n' \"$(wc -l <~/asked)\"\r"},
			at{after: "\n== asked", send: ""},
			// The contexts of this folder name no address: switching would not change the commit.
			at{after: holdPrompt, send: "cd ../parcels; " + commit("three")},
			at{after: "\n== three ==", send: ""},
			at{after: holdPrompt, send: commit("four")},
			at{after: "\n== four ==", send: "exit\r"},
		))
		if strings.Count(out, holdUnchecked) != 3 || strings.Contains(out, "Not run yet.") {
			t.Fatalf("want the line for each of the three typed lines, and no question:\n%s", out)
		}
		// Each line's notice stands before what its commit printed.
		rest := out
		for _, name := range []string{"one", "two"} {
			before, after, found := strings.Cut(rest, "\n== "+name+" ==")
			if !found || strings.Count(before, holdUnchecked) != 1 {
				t.Fatalf("want the line before commit %s:\n%s", name, out)
			}
			rest = after
		}
		// One commit asks git twice: for the terminal and for the folder's one context.
		if m := regexp.MustCompile(`\n== asked (\d+) ==`).FindStringSubmatch(out); m == nil || m[1] > "2" || len(m[1]) != 1 {
			t.Errorf("git was asked again about the second commit of a line: %q", m)
		}
		// Git gets 1.4 s. The rest is for a busy machine, and far short of the child's 20 s.
		if waited := ran.Sub(sent); waited > 8*time.Second {
			t.Errorf("the commit ran %s after Enter", waited.Round(time.Millisecond))
		}
		if n := h.commits(t, "lindgren-bikes"); n != "5" {
			t.Errorf("want all four commits to run, got %s commits", n)
		}
	})
}

// coswitch itself not answering is said too. One that is gone is not: there is no hold to speak for.
func TestHoldSaysWhenNothingAnswers(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"zsh", "bash"} {
		for _, mode := range []string{"hanging", "gone"} {
			t.Run(shell+"/"+mode, func(t *testing.T) {
				t.Parallel()
				h := newHoldTerminal(t, shell, "")
				replace := "rm ~/bin/coswitch"
				if mode == "hanging" {
					h.write(t, "replacement/coswitch", "#!/bin/sh\nexec /bin/sleep 15\n", 0700)
					replace += "; mv ~/replacement/coswitch ~/bin/coswitch"
				}
				out := h.timed(t, started(
					at{after: holdPrompt, send: replace + "\r"},
					at{after: holdPrompt, send: "git commit -qm x --allow-empty && git commit -qm y --allow-empty && printf '\\n== ran ==\\n'\r"},
					at{after: "\n== ran ==", send: "exit\r"},
				))
				want := 0
				if mode == "hanging" {
					want = 1
				}
				if strings.Count(out, holdUnchecked) != want {
					t.Fatalf("want the line %d times:\n%s", want, out)
				}
			})
		}
	}
}

const holdUncheckedCommand = "hold: this command was not checked in time. It runs as this terminal is set."

// breakLooks puts a coswitch in front of the built one. While ~/broken is there, the hold command named
// by look does what instead says before the answer, or in place of it.
func (h holdTerminal) breakLooks(t *testing.T, look, instead string) {
	t.Helper()
	if err := os.Remove(filepath.Join(h.home, "bin", "coswitch")); err != nil { // a link to the built one
		t.Fatal(err)
	}
	h.write(t, "bin/coswitch", fmt.Sprintf(`#!/bin/sh
if [ "$1 $2" = "hold %s" ] && [ -f "$HOME/broken" ]; then %s; fi
exec %q "$@"
`, look, instead, filepath.Join(world, "bin", "coswitch")), 0700)
}

// marked types line and then prints name on a line of its own, so that what the line said can be told
// from what the others said.
func marked(name, line string) string { return line + "; printf '\\n== " + name + " ==\\n'\r" }

// said splits out at the marks, one part for each name: what was shown up to its mark.
func said(t *testing.T, out string, names ...string) map[string]string {
	t.Helper()
	parts := map[string]string{}
	for _, name := range names {
		before, after, found := strings.Cut(out, "\n== "+name+" ==")
		if !found {
			t.Fatalf("no %q line:\n%s", name, out)
		}
		parts[name], out = before, after
	}
	return parts
}

// The shell reads which folders have a context before it can tell whether a line needs a look. When that
// read is slow or fails, a line hold would have looked at must not run without a word.
func TestHoldSaysWhenTheFoldersAreNotRead(t *testing.T) {
	t.Parallel()
	for _, how := range []struct{ name, instead string }{{"slow", "/bin/sleep 3"}, {"fails", "exit 1"}} {
		t.Run(how.name, func(t *testing.T) {
			t.Parallel()
			eachShell(t, func(t *testing.T, shell string) {
				h := newHoldTerminal(t, shell, "")
				h.breakLooks(t, "places", how.instead)
				names := []string{"edited", "listed", "status", "one", "two", "checked"}
				var asked, answered time.Time
				out := h.timed(t, started(
					// An edit makes the kept list of folders old. Bash 3.2 compares whole seconds.
					at{after: holdPrompt, send: marked("edited", "sleep 1.1; echo >>~/.config/coswitch/config.yaml; : >~/broken")},
					at{after: "\n== edited ==", send: ""},
					at{after: holdPrompt, send: marked("listed", "ls")},
					at{after: "\n== listed ==", send: ""},
					at{after: holdPrompt, send: marked("status", "git status --short"), when: &asked},
					at{after: "\n== status ==", send: "", when: &answered},
					at{after: holdPrompt, send: marked("one", "git commit -qm one --allow-empty")},
					at{after: "\n== one ==", send: ""},
					at{after: holdPrompt, send: marked("two", "git commit -qm two --allow-empty")},
					at{after: "\n== two ==", send: ""},
					at{after: holdPrompt, send: marked("checked", "./check")},
					at{after: "\n== checked ==", send: ""},
					// Once the list is read again, hold asks as before.
					at{after: holdPrompt, send: "rm ~/broken\r"},
					at{after: holdPrompt, send: "git commit -qm three --allow-empty\r"},
					at{after: "don't run it", pause: 300 * time.Millisecond, send: "\x1b"},
					at{after: holdPrompt, send: clearLine(shell) + "exit\r"},
				))
				parts := said(t, out, names...)
				for name, want := range map[string]string{"edited": "", "listed": "", "status": "", "one": holdUnchecked, "two": holdUnchecked, "checked": holdUncheckedCommand} {
					n := strings.Count(parts[name], "was not checked")
					if want == "" && n != 0 || want != "" && (n != 1 || !strings.Contains(parts[name], want)) {
						t.Errorf("at %q want %q, got:\n%s", name, want, parts[name])
					}
				}
				if waited := answered.Sub(asked); how.name == "slow" && waited > 1500*time.Millisecond {
					t.Errorf("an ordinary line waited %s for a list that was slow before", waited.Round(time.Millisecond))
				}
				if n := h.commits(t, "lindgren-bikes"); n != "3" {
					t.Errorf("want commits one and two to run and three to wait, got %s commits", n)
				}
				if !strings.Contains(out, "Not run yet.") {
					t.Errorf("no question once the list is read again:\n%s", out)
				}
			})
		})
	}
}

// The look at a line itself can fail too: coswitch does not answer, cannot read the contexts, finds them
// changed under it, or git is slow to say what an alias is.
func TestHoldSaysWhenTheLineIsNotLookedAt(t *testing.T) {
	t.Parallel()
	for _, how := range []struct {
		name, before, ask, git string
		lines                  []string // what is typed, each with the notice it must get
		want                   []string
	}{
		{name: "no answer", before: ": >~/broken", ask: "/bin/sleep 5",
			lines: []string{"./check", "git merge -q HEAD"}, want: []string{holdUncheckedCommand, holdUnchecked}},
		{name: "fails", before: ": >~/broken", ask: "exit 1",
			lines: []string{"ls", "git status --short", "./check", "git commit -qm x --allow-empty"},
			want:  []string{"", "", holdUncheckedCommand, holdUnchecked}},
		// A plugin that a context uses is gone: the contexts file is the same and can no longer be read.
		{name: "plugin gone", before: "rm ~/.config/coswitch/plugins/shipit.yaml",
			lines: []string{"ls", "./check", "git commit -qm x --allow-empty"},
			want:  []string{"", holdUncheckedCommand, holdUnchecked}},
		// coswitch is still installed, and a PATH set since the terminal opened no longer leads to it.
		{name: "off the PATH", before: "PATH=/usr/bin:/bin",
			lines: []string{"ls", "./check", "git commit -qm x --allow-empty"},
			want:  []string{"", holdUncheckedCommand, holdUnchecked}},
		{name: "off the PATH after an edit", before: "sleep 1.1; echo >>~/.config/coswitch/config.yaml; PATH=/usr/bin:/bin",
			lines: []string{"ls", "git commit -qm x --allow-empty"}, want: []string{"", holdUnchecked}},
		// Uninstalled with the terminal still open: there is nothing left to speak of.
		{name: "removed", before: "rm ~/bin/coswitch",
			lines: []string{"./check", "git commit -qm x --allow-empty"}, want: []string{"", ""}},
		{name: "contexts change", git: `case " $* " in *" var "*) echo >>"$HOME/.config/coswitch/config.yaml" ;; esac`,
			lines: []string{"git commit -qm x --allow-empty"}, want: []string{holdUnchecked}},
		{name: "slow alias", before: "git config --global alias.ci commit", git: `case " $* " in *" --get alias.ci "*) /bin/sleep 20 ;; esac`,
			lines: []string{"git ci -qm x --allow-empty"}, want: []string{holdUnchecked}},
	} {
		t.Run(how.name, func(t *testing.T) {
			t.Parallel()
			eachShell(t, func(t *testing.T, shell string) {
				h := newHoldTerminal(t, shell, "")
				if how.ask != "" {
					h.breakLooks(t, "ask", how.ask)
				}
				if how.git != "" {
					h.standInGit(t, how.git)
				}
				steps := []at{{after: holdPrompt, send: marked("before", cmp.Or(how.before, ":"))}, {after: "\n== before ==", send: ""}}
				names := []string{"before"}
				for i, line := range how.lines {
					name := fmt.Sprint("line", i)
					names = append(names, name)
					steps = append(steps, at{after: holdPrompt, send: marked(name, line)}, at{after: "\n== " + name + " ==", send: ""})
				}
				out := h.timed(t, started(append(steps, at{after: holdPrompt, send: "exit\r"})...))
				parts := said(t, out, names...)
				for i, want := range how.want {
					part := parts[fmt.Sprint("line", i)]
					n := strings.Count(part, "was not checked")
					if want == "" && n != 0 || want != "" && (n != 1 || !strings.Contains(part, want)) {
						t.Errorf("%s: want %q, got:\n%s", how.lines[i], want, part)
					}
				}
				if strings.Contains(out, "Not run yet.") {
					t.Errorf("held a line that nothing could look at:\n%s", out)
				}
			})
		})
	}
}
