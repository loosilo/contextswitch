// End-to-end tests: coswitch in real zsh and bash, with the real aws CLI and kubectl, against
// Floci, a local AWS emulator whose EKS clusters are real k3s servers. Each test is a script in
// testdata/ (see testdata/README.md). Start Floci first:
//
//	e2e/floci/start.sh && go test ./e2e/
//
// Without Floci, the scripts that need AWS are skipped.
package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/loosilo/contextswitch/e2e/internal/flocilock"
	"github.com/rogpeppe/go-internal/testscript"
)

var (
	world   string // made by sandbox.sh: bin/ with coswitch, aws and kubectl, home/, env.sh
	flociUp bool
)

func TestMain(m *testing.M) {
	testscript.Main(sandbox{m}, map[string]func(){"terminal": terminal})
}

type sandbox struct{ m *testing.M }

func isolatedSecretService() bool {
	return runtime.GOOS == "linux" && os.Getenv("COSWITCH_REQUIRE_SECRET_SERVICE") == "1"
}

func (s sandbox) Run() int {
	lock, err := flocilock.Acquire()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer lock.Close()
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://localhost:4566/_floci/health")
	flociUp = err == nil && resp.StatusCode == http.StatusOK
	if resp != nil {
		resp.Body.Close()
	}
	if !flociUp && os.Getenv("COSWITCH_REQUIRE_FLOCI") == "1" {
		fmt.Println("Floci is not running at localhost:4566; start it with e2e/floci/start.sh")
		return 1
	}
	if os.Getenv("COSWITCH_REQUIRE_SECRET_SERVICE") == "1" {
		if !isolatedSecretService() || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			fmt.Println("Linux secrets tests need a D-Bus session; run dbus-run-session -- bash e2e/secret-service.sh")
			return 1
		}
		if _, err := exec.LookPath("secret-tool"); err != nil {
			fmt.Println("Linux secrets tests need secret-tool; install libsecret-tools")
			return 1
		}
	}
	world, _ = os.MkdirTemp("", "coswitch-e2e-")
	defer os.RemoveAll(world)
	if out, err := makeWorld(world); err != nil {
		fmt.Printf("sandbox: %v\n%s", err, out)
		return 1
	}
	if kc := filepath.Join(world, "coswitch.keychain-db"); exists(kc) {
		// delete-keychain rewrites the search list under HOME: the sandbox's, not yours.
		del := exec.Command("security", "delete-keychain", kc)
		del.Env = append(os.Environ(), "HOME="+filepath.Join(world, "home"))
		defer bounded(del, 5*time.Second)
	}
	// The scripts that need kubectl skip without it, and aws.txtar dies halfway with "command not
	// found". A run that must be complete says so up front instead.
	if os.Getenv("COSWITCH_REQUIRE_FLOCI") == "1" {
		for _, tool := range []string{"aws", "kubectl"} {
			if !exists(filepath.Join(world, "bin", tool)) {
				fmt.Printf("e2e: %s is not on PATH; put it there or set $%s to its path\n", tool, strings.ToUpper(tool))
				return 1
			}
		}
	}
	return s.m.Run()
}

// makeWorld runs sandbox.sh in dir and returns what it printed. A non-zero exit is an error even
// though bounded reports it as an exit code rather than an error.
func makeWorld(dir string) ([]byte, error) {
	out, code, err := bounded(exec.Command("./sandbox.sh", dir), 5*time.Minute)
	if err != nil {
		return out, err
	}
	if code != 0 {
		return out, fmt.Errorf("exit status %d", code)
	}
	return out, nil
}

func TestScripts(t *testing.T) {
	testscript.Run(t, scriptParams())
}

func scriptParams() testscript.Params {
	return testscript.Params{
		Dir: "testdata",
		Setup: func(env *testscript.Env) error {
			env.Setenv("WORLD", world)
			if isolatedSecretService() {
				for _, name := range []string{"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "XDG_DATA_HOME"} {
					if value := os.Getenv(name); value != "" {
						env.Setenv(name, value)
					}
				}
			}
			// The script's own files are already there; the sandbox's must not have the same names.
			return os.CopyFS(filepath.Join(env.WorkDir, "home"), os.DirFS(filepath.Join(world, "home")))
		},
		Condition: func(cond string) (bool, error) {
			switch cond {
			case "floci":
				return flociUp, nil
			case "kubectl":
				return exists(filepath.Join(world, "bin", "kubectl")), nil
			case "keychain":
				_, err := exec.LookPath("secret-tool")
				return runtime.GOOS == "darwin" || (isolatedSecretService() && err == nil), nil
			case "v0.2.1":
				return released()
			}
			return false, fmt.Errorf("unknown condition %q", cond)
		},
	}
}

// released builds the released 0.2.1 as $WORLD/coswitch-0.2.1, for what a person who kept it has, and as
// $WORLD/coswitch-unknown, whose build information does not say that it is coswitch. It takes the tag, which a
// shallow clone lacks; CI fetches it.
var released = sync.OnceValues(func() (bool, error) {
	src := filepath.Join(world, "v0.2.1")
	if err := os.Mkdir(src, 0o700); err != nil {
		return false, err
	}
	if out, code, err := bounded(exec.Command("sh", "-c", `git -C .. archive -o "$1.tar" v0.2.1 && tar -xf "$1.tar" -C "$1"`, "sh", src), time.Minute); err != nil || code != 0 {
		if os.Getenv("CI") == "" {
			return false, nil
		}
		return false, fmt.Errorf("the tag v0.2.1 is not here: %v\n%s", err, out)
	}
	build, err := filepath.Abs("gobuild.sh")
	if err != nil {
		return false, err
	}
	if err := os.CopyFS(filepath.Join(src, "cmd", "unknown"), os.DirFS(filepath.Join(src, "cmd", "coswitch"))); err != nil {
		return false, err
	}
	for name, main := range map[string]string{"coswitch-0.2.1": "./cmd/coswitch", "coswitch-unknown": "./cmd/unknown"} {
		// As a release is built.
		cmd := exec.Command(build, filepath.Join(world, name), "-trimpath", "-ldflags", "-s -w", main)
		cmd.Dir = src
		if out, code, err := bounded(cmd, 5*time.Minute); err != nil || code != 0 {
			return false, fmt.Errorf("build 0.2.1: %v\n%s", err, out)
		}
	}
	return true, nil
})

func TestScriptsDoNotUseDesktopKeyring(t *testing.T) {
	t.Setenv("COSWITCH_REQUIRE_SECRET_SERVICE", "")
	for _, name := range []string{"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "XDG_DATA_HOME"} {
		t.Setenv(name, "desktop-keyring-must-not-be-used")
	}
	params := scriptParams()
	params.Dir = t.TempDir()
	// An installed tool must not enable the Linux test against a desktop bus.
	if err := os.WriteFile(filepath.Join(params.Dir, "secret-tool"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", params.Dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `[linux] [keychain] exec false
exec env
! stdout '^DBUS_SESSION_BUS_ADDRESS='
! stdout '^XDG_RUNTIME_DIR='
! stdout '^XDG_DATA_HOME='
`
	if err := os.WriteFile(filepath.Join(params.Dir, "session.txtar"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	testscript.Run(t, params)
}

// terminal [-tty] zsh|bash FILE [SHOWN TYPED]... runs FILE in a new shell with the sandbox's
// env.sh, $WORK/home as HOME and coswitch's shell function: see testdata/README.md. The shell's
// process ID, which names its own kubeconfig, is shown as $$.
func terminal() {
	args := os.Args[1:]
	tty := len(args) > 0 && args[0] == "-tty"
	if tty {
		args = args[1:]
	}
	if len(args) < 2 || len(args)%2 != 0 || (args[0] != "zsh" && args[0] != "bash") || (!tty && len(args) > 2) {
		fmt.Fprintln(os.Stderr, "usage: terminal [-tty] zsh|bash FILE [SHOWN TYPED]...")
		os.Exit(2)
	}
	limit, err := time.ParseDuration(os.Getenv("TERMINAL_TIMEOUT"))
	if err != nil {
		limit = 30 * time.Second
	}
	script := `. "$WORLD/env.sh"; export HOME="$WORK/home" ZDOTDIR="$WORK/home"; eval "$(coswitch init ` + args[0] + `)"; . "./$0"`
	flags := []string{"-f"}
	if args[0] == "bash" {
		flags = []string{"--norc", "--noprofile"}
	}
	cmd := exec.Command(args[0], append(flags, "-c", script, args[1])...)
	var out []byte
	var code int
	if tty {
		out, code, err = typed(cmd, args[2:], limit)
	} else {
		cmd.Stdin = os.Stdin
		out, code, err = bounded(cmd, limit)
	}
	if cmd.Process != nil {
		label := os.Getenv("TERMINAL_PID_LABEL")
		if label == "" {
			label = "$$"
		}
		out = regexp.MustCompile(`\b`+strconv.Itoa(cmd.Process.Pid)+`\b`).ReplaceAllLiteral(out, []byte(label))
	}
	os.Stdout.Write(out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "terminal: %s %v\n", args[1], err)
		os.Exit(1)
	}
	os.Exit(code)
}

// bounded runs cmd with stdout and stderr in one stream. At the limit it kills its process group,
// so an aws or kubectl child cannot keep it waiting.
func bounded(cmd *exec.Cmd, limit time.Duration) ([]byte, int, error) {
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, -1, err
	}
	late := time.AfterFunc(limit, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	err := cmd.Wait()
	if !late.Stop() {
		return out.Bytes(), -1, fmt.Errorf("did not finish in %s", limit)
	}
	return exitCode(out.Bytes(), err)
}

// arrows are the keys a script names in braces in what it types: what a terminal sends for them.
var arrows = strings.NewReplacer("{up}", "\x1b[A", "{down}", "\x1b[B", "{right}", "\x1b[C", "{left}", "\x1b[D", "{esc}", "\x1b", "{enter}", "\r", "{tab}", "\t", "{ctrl-c}", "\x03")

var escapes = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78]|\r`)

// typed runs cmd in a 34x110 pseudo-terminal, typing each answer once the screen shows its
// question, and returns what the terminal showed without escape sequences. At the limit it
// kills the terminal's processes.
func typed(cmd *exec.Cmd, answers []string, limit time.Duration) ([]byte, int, error) {
	cols := uint16(110)
	if value := os.Getenv("TERMINAL_COLUMNS"); value != "" {
		n, err := strconv.ParseUint(value, 10, 16)
		if err != nil || n == 0 {
			return nil, -1, fmt.Errorf("invalid TERMINAL_COLUMNS %q", value)
		}
		cols = uint16(n)
	}
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 34, Cols: cols})
	if err != nil {
		return nil, -1, err
	}
	defer tty.Close()
	late := time.AfterFunc(limit, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	var mu sync.Mutex
	var shown []byte
	closed := false
	read := make(chan struct{})
	go func() { // until EOF, or EIO on Linux once the shell has exited
		defer close(read)
		buf := make([]byte, 4096)
		for from, err := 0, error(nil); err == nil; {
			var n int
			n, err = tty.Read(buf)
			mu.Lock()
			shown = escapes.ReplaceAll(append(shown, buf[:n]...), nil)
			for ; len(answers) > 0; answers = answers[2:] {
				i := bytes.Index(shown[from:], []byte(answers[0]))
				if i < 0 {
					break
				}
				from += i + len(answers[0])
				if answers[1] == "{close}" && len(answers) == 2 {
					answers = nil
					closed = tty.Close() == nil
					break
				}
				answer := arrows.Replace(answers[1])
				if keys, raw := strings.CutPrefix(answers[1], "="); raw { // keys of a screen that stays open: no Enter after them
					answer = arrows.Replace(keys)
				} else if len(answer) != 1 || answer[0] >= 32 {
					answer += "\r"
				}
				tty.WriteString(answer)
			}
			mu.Unlock()
		}
	}()
	err = cmd.Wait()
	timedOut := !late.Stop()
	select {
	case <-read:
	case <-time.After(time.Second):
	}
	mu.Lock()
	defer mu.Unlock()
	switch {
	case len(answers) > 0:
		return shown, -1, fmt.Errorf("never showed %q", answers[0])
	case timedOut:
		return shown, -1, fmt.Errorf("did not finish in %s", limit)
	case closed:
		return shown, 0, nil
	}
	return exitCode(shown, err)
}

func exitCode(out []byte, err error) ([]byte, int, error) {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out, exit.ExitCode(), nil
	}
	return out, 0, err
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }
