package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sandbox.sh must not run a tool with the caller's HOME, or with a variable that names their files.
func TestSandboxUsesItsOwnHome(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	seen := filepath.Join(bin, "seen")
	// The stubs replace every tool that could read the caller's files, the keychain's included.
	for _, name := range []string{"aws", "security", "coswitch"} {
		stub := "#!/bin/sh\necho \"" + name + " $HOME ${AWS_CONFIG_FILE-unset}\" >> '" + seen + "'\necho aws-cli/2.15.0\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(stub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AWS_CONFIG_FILE", "theirs")
	t.Setenv("AWS", filepath.Join(bin, "aws"))
	t.Setenv("COSWITCH_BINARY", filepath.Join(bin, "coswitch"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, code, err := bounded(exec.Command("./sandbox.sh", dir), 30*time.Second); err != nil || code != 0 {
		t.Fatalf("sandbox: exit %d, %v\n%s", code, err, out)
	}
	real, err := filepath.EvalSymlinks(dir) // sandbox.sh names the directory as pwd does
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		tool, got, _ := strings.Cut(line, " ")
		if got != filepath.Join(dir, "home")+" unset" && got != filepath.Join(real, "home")+" unset" {
			t.Errorf("%s ran with HOME and AWS_CONFIG_FILE %q", tool, got)
		}
	}
}

// A Go setting of the caller's that no build survives: reading their env file fails the build.
func callerWithBrokenGoSettings(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, dir := range []string{"Library/Application Support/go", ".config/go"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, dir, "env"), []byte("GOFLAGS=-not-a-flag\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "GOENV", "GOFLAGS"} {
		t.Setenv(name, "")
	}
	return home
}

func TestSandboxBuildIgnoresYourGoSettings(t *testing.T) {
	callerWithBrokenGoSettings(t)
	t.Setenv("COSWITCH_BINARY", "")
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "security"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, code, err := bounded(exec.Command("./sandbox.sh", dir), 5*time.Minute); err != nil || code != 0 {
		t.Fatalf("sandbox: exit %d, %v\n%s", code, err, out)
	}
	if !exists(filepath.Join(dir, "bin", "coswitch")) {
		t.Fatal("sandbox.sh built no coswitch")
	}
}

// start.sh builds with Go and runs docker and aws: none may get the caller's HOME or their settings.
func TestFlociStartUsesItsOwnHome(t *testing.T) {
	home := callerWithBrokenGoSettings(t)
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	stub := "#!/bin/sh\necho \"$HOME|${DOCKER_CONFIG-unset}|${DOCKER_CONTEXT-unset}\" >> '" + seen + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", filepath.Join(home, ".docker"))
	t.Setenv("DOCKER_CONTEXT", "theirs")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The suite holds the real lock: run what start.sh runs after taking it, then build as it does.
	for _, script := range []string{"cd .. && sh e2e/floci/setup.sh stop", "cd .. && e2e/gobuild.sh '" + filepath.Join(bin, "floci") + "' ./e2e/floci"} {
		if out, code, err := bounded(exec.Command("sh", "-c", script), 5*time.Minute); err != nil || code != 0 {
			t.Fatalf("%s: exit %d, %v\n%s", script, code, err, out)
		}
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		got := strings.Split(line, "|")
		if got[0] == home || got[1] != got[0]+"/.docker" || got[2] != "unset" {
			t.Errorf("docker ran with HOME|DOCKER_CONFIG|DOCKER_CONTEXT %q", line)
		}
	}
}

// Without $GOCACHE and $GOMODCACHE, a test build must not fall back to folders under your HOME.
func TestBuildUsesNothingUnderYourHome(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	seen := filepath.Join(bin, "seen")
	stub := "#!/bin/sh\nprintf '%s\\n' \"$HOME\" \"$GOCACHE\" \"$GOMODCACHE\" \"$GOPATH\" > '" + seen + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GOPATH", filepath.Join(home, "go"))
	for _, name := range []string{"GOCACHE", "GOMODCACHE", "XDG_CACHE_HOME"} {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, code, err := bounded(exec.Command("./gobuild.sh", filepath.Join(bin, "out"), "."), 30*time.Second); err != nil || code != 0 {
		t.Fatalf("gobuild: exit %d, %v\n%s", code, err, out)
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	for i, dir := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if dir == "" || strings.HasPrefix(dir, home) {
			t.Errorf("%s for go build is %q", []string{"HOME", "GOCACHE", "GOMODCACHE", "GOPATH"}[i], dir)
		}
	}
}

// A failing sandbox.sh must stop the run before any script starts; otherwise the tests can fall
// back to a coswitch already installed on PATH instead of the one sandbox.sh was to build.
func TestFailingSandboxStopsSuite(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "e2e", "testdata"), 0700); err != nil {
		t.Fatal(err)
	}
	// The subprocess builds the e2e package as it is now, with a failing sandbox and one trivial script.
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "e2e", entry.Name()), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Its own lock, so the subprocess does not wait on the suite running this test.
	lockDir := filepath.Join(root, "e2e", "internal", "flocilock")
	if err := os.MkdirAll(lockDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lockDir, "lock.go"), []byte("package flocilock\n\nimport \"os\"\n\nfunc Acquire() (*os.File, error) { return os.Open(os.DevNull) }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "e2e", "sandbox.sh"), []byte("#!/bin/sh\necho 'build failed' >&2\nexit 3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "e2e", "testdata", "only.txtar"), []byte("exec true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-v", "-count=1", "-run", "^TestScripts$/^only$", "./e2e")
	cmd.Dir = root
	out, code, err := bounded(cmd, 2*time.Minute)
	if err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
	if code == 0 {
		t.Fatalf("go test succeeded with a failing sandbox.sh\n%s", out)
	}
	if !strings.Contains(string(out), "sandbox: exit status 3") {
		t.Errorf("go test did not report the sandbox failure\n%s", out)
	}
	if !strings.Contains(string(out), "sandbox: exit status 3\nbuild failed\n") {
		t.Errorf("go test did not show what sandbox.sh printed\n%s", out)
	}
	if strings.Contains(string(out), "=== RUN   TestScripts") {
		t.Errorf("go test ran scripts after sandbox.sh failed\n%s", out)
	}
}
