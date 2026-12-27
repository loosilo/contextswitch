package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// aGh puts a gh on PATH that says it is version, and returns the file it notes each call's config folder in.
func aGh(t *testing.T, version string) (asked string) {
	t.Helper()
	bin := t.TempDir()
	asked = filepath.Join(bin, "asked")
	script := "#!/bin/sh\necho \"$GH_CONFIG_DIR\" >>'" + asked + "'\necho 'gh version " + version + " (2024-03-04)'\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return asked
}

// aFolder is a gh config folder under a made-up home, with hosts.yml holding hosts; "" for none.
func aFolder(t *testing.T, hosts string) (World, string) {
	t.Helper()
	w := World{Home: t.TempDir(), StateDir: t.TempDir()}
	folder := filepath.Join(w.Home, ".config", "gh-work")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if hosts != "" {
		if err := os.WriteFile(filepath.Join(folder, "hosts.yml"), []byte(hosts), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return w, folder
}

func githubCaution(t *testing.T, w World, settings map[string]string) string {
	t.Helper()
	var e Effect
	for _, p := range builtinTools() {
		if p.Name() == "github" {
			if err := p.Apply(input(w, settings), &e); err != nil {
				t.Fatal(err)
			}
		}
	}
	return e.Cautions["github.config"]
}

// What gh writes in a folder once signed in: with the token in the keychain, and in the folder.
const (
	inKeychain = "github.com:\n    users:\n        ada-work:\n    git_protocol: https\n    user: ada-work\n"
	inFolder   = "github.com:\n    users:\n        ada-work:\n            oauth_token: made-up\n    git_protocol: https\n    oauth_token: made-up\n    user: ada-work\n"
)

func TestGithubSaysWhenGhMixesAccounts(t *testing.T) {
	const update = "gh %s can mix up accounts; get 2.75 or newer from cli.github.com"
	const again = "gh %s can mix up accounts; get 2.75 or newer, then sign in again"
	for _, tc := range []struct {
		name, version, hosts, want string
	}{
		{"before gh used a keychain", "2.23.0", "", ""},
		{"one sign-in for a host", "2.24.0", inKeychain, again},
		{"the last gh without names on sign-ins", "2.39.2", "github.com:\n    user: ada-work\n", again},
		{"the first gh with them", "2.40.0", inKeychain, update},
		{"Ubuntu 24.04", "2.45.0", inKeychain, update},
		{"the last one that mixes", "2.74.2", inKeychain, update},
		{"the first that does not", "2.75.0", inKeychain, ""},
		{"a newer one", "2.108.0", inKeychain, ""},
		{"a later major", "3.0.0", inKeychain, ""},
		{"nobody signed in there yet", "2.45.0", "", "gh"},
		{"the folder keeps its own token", "2.45.0", inFolder, ""},
		{"its own token, written by gh 2.39", "2.39.2", "github.com:\n    oauth_token: made-up\n    user: ada-work\n", ""},
		{"one host's token in the folder, another's not", "2.45.0", inFolder + "github.acme.com:\n    user: ada\n", "gh"},
		{"a token kept for an account that is not the active one", "2.45.0",
			"github.com:\n    users:\n        ada-home:\n            oauth_token: made-up\n        ada-work:\n    user: ada-work\n", "gh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aGh(t, tc.version)
			w, folder := aFolder(t, tc.hosts)
			got := githubCaution(t, w, map[string]string{"github.config": folder})
			want := strings.Replace(tc.want, "%s", tc.version, 1)
			if tc.want == "gh" {
				want = strings.Replace(update, "%s", tc.version, 1)
			}
			if want != "" {
				want = "github: " + want
			}
			if got != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

func TestGithubSaysNothingWithoutAGhToAsk(t *testing.T) {
	w, folder := aFolder(t, inKeychain)
	settings := map[string]string{"github.config": folder}
	t.Run("no gh", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if got := githubCaution(t, w, settings); got != "" {
			t.Errorf("got %q", got)
		}
	})
	for name, script := range map[string]string{
		"gh fails":                  "echo 'gh version 2.45.0'\nexit 1",
		"a build of no version":     "echo 'gh version DEV (2026-01-01)'",
		"something else named gh":   "echo 'gh 2.45.0'",
		"gh that says nothing more": "",
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			if got := githubCaution(t, w, settings); got != "" {
				t.Errorf("got %q", got)
			}
		})
	}
}

// Without the line, and where only a terminal's settings are being read, gh is not started.
func TestGithubAsksGhOnlyForAFolderItSwitches(t *testing.T) {
	asked := aGh(t, "2.45.0")
	w, folder := aFolder(t, inKeychain)
	githubCaution(t, w, map[string]string{"github.host": "github.acme.com", "git.email": "ada@work.example"})
	quiet := input(w, map[string]string{"github.config": folder})
	quiet.Quiet = true
	for _, p := range builtinTools() {
		if p.Name() == "github" {
			var e Effect
			if err := p.Apply(quiet, &e); err != nil || len(e.Cautions) > 0 {
				t.Errorf("quiet: %v %v", e.Cautions, err)
			}
		}
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Error("gh was started")
	}
}

// gh 2.40 to 2.74 moves a folder's sign-ins on any command, --version too, and sends its token to GitHub to
// learn whose it is. So gh is asked about an empty folder of coswitch's own, not the person's.
func TestGithubAsksGhAboutNoFolderOfTheirs(t *testing.T) {
	asked := aGh(t, "2.45.0")
	w, folder := aFolder(t, inKeychain)
	t.Setenv("GH_CONFIG_DIR", folder)
	githubCaution(t, w, map[string]string{"github.config": folder})
	b, err := os.ReadFile(asked)
	if err != nil {
		t.Fatal(err)
	}
	if said := strings.TrimSpace(string(b)); !strings.HasPrefix(said, w.StateDir+string(filepath.Separator)) {
		t.Errorf("gh was given %q, not a folder under %s", said, w.StateDir)
	}
}

// A tool of the person's with the same name replaces ours, and says what it says.
func TestGithubOfTheirOwnIsNotJudged(t *testing.T) {
	aGh(t, "2.45.0")
	w, folder := aFolder(t, inKeychain)
	own, err := ParseTool("github", []byte("keys:\n  config: {sets: GH_CONFIG_DIR, path: true}\n"))
	if err != nil {
		t.Fatal(err)
	}
	own.path = "/somewhere/github.yaml"
	var e Effect
	if err := own.Apply(input(w, map[string]string{"github.config": folder}), &e); err != nil {
		t.Fatal(err)
	}
	if len(e.Cautions) > 0 {
		t.Errorf("cautions %v", e.Cautions)
	}
}

func TestAVersionIsAskedOnceUntilTheProgramChanges(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	times := 0
	version := "2.45.0"
	kept := func(path string) string {
		return keptVersion(path, filepath.Join(state, "gh-version"), func() string { times++; return version })
	}
	gh := write("gh", "\x7fELF")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(gh, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{gh, gh, link} {
		if got := kept(path); got != "2.45.0" {
			t.Fatalf("got %q", got)
		}
	}
	if times != 1 {
		t.Errorf("asked %d times for one program", times)
	}
	version = "2.108.0"
	write("gh", "\x7fELF, another")
	if got := kept(gh); got != "2.108.0" || times != 2 {
		t.Errorf("after an update: %q, asked %d times", got, times)
	}
	// A script or a manager's shim runs whichever gh it chooses, and the file says nothing about which.
	for _, path := range []string{write("shims/gh", "#!/bin/sh\n"), write("mise", "\x7fELF")} {
		times = 0
		kept(path)
		kept(path)
		if times != 2 {
			t.Errorf("%s: asked %d times in two looks", path, times)
		}
	}
}
