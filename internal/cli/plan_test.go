package cli

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

// A terminal's own files are found by reading the state directory, never by matching a pattern:
// with "state[dev]", a pattern would match the sibling "stated" and miss the directory itself.
func TestTerminalFilesStayInTheStateDir(t *testing.T) {
	root := t.TempDir()
	state, sibling := filepath.Join(root, "state[dev]"), filepath.Join(root, "stated")
	closed := exec.Command("true")
	if err := closed.Run(); err != nil {
		t.Fatal(err)
	}
	dead, alive := strconv.Itoa(closed.Process.Pid), strconv.Itoa(os.Getpid())
	write := func(path string) string {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	kube := write(filepath.Join(state, "kube", alive+".yaml"))
	other := write(filepath.Join(state, "other", alive+".json"))
	wanted := write(filepath.Join(state, "kept", alive+".yaml"))
	ofClosed := write(filepath.Join(state, "kube", dead+".yaml"))
	tip := write(filepath.Join(state, "told", "kubectl-question"))
	outside := []string{write(filepath.Join(sibling, "kube", alive+".yaml")), write(filepath.Join(sibling, "kube", dead+".yaml"))}

	a := &app{reg: plugins.NewRegistry(nil), world: plugins.World{StateDir: state}}
	changes := a.fileChanges(alive, []plugins.File{{Path: wanted, Data: []byte("x")}})
	var removed []string
	for _, c := range changes {
		if c.removed {
			removed = append(removed, c.Path)
		}
	}
	if len(changes) != 2 || len(removed) != 2 || removed[0] != kube || removed[1] != other {
		t.Fatalf("changes %+v", changes)
	}
	if err := a.applyFiles(changes); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{kube, other, ofClosed} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there", gone)
		}
	}
	for _, kept := range append(outside, wanted, tip) {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed", kept)
		}
	}
}

// Only the typed NAME=value is masked: a one-letter value must not eat into coswitch's own words.
func TestRedactMasksTheTypedArgumentAlone(t *testing.T) {
	args := []string{"use", "API_TOKEN=v", "DB_PASSWORD=first.second", "API_URL=x.example"}
	for in, want := range map[string]string{
		"use takes a context before key=value":                                              "use takes a context before key=value",
		`"API_TOKEN=v" is not a context`:                                                    `"API_TOKEN=••••••" is not a context`,
		`DB_PASSWORD=first.second is not a setting: there is no plugin "DB_PASSWORD=first"`: `DB_PASSWORD=•••••• is not a setting: there is no plugin "DB_PASSWORD=••••••"`,
		"API_URL=x.example is not a setting":                                                "API_URL=x.example is not a setting",
	} {
		if got := newHereWorld(t).a.redact(in, args); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTildeInAPlainVariableMeansHome(t *testing.T) {
	a := emptyApp(t, &bytes.Buffer{}, "/home/teo")
	got, err := a.expandSettings(config.Settings{
		"env.DATA": "~/data", "env.HOME_DIR": "~", "env.OTHER": "~someone/x", "env.MIDDLE": "a/~/b",
		"env.URL": "sqlite:///${env.DATA}/survey.db", "env.BOTH": "/opt/shared:${env.DATA}", "env.KEY": "${git.ssh_key}",
		"env.NOT":       "${env.OTHER}:${env.MIDDLE}",
		"secrets.TOKEN": "~/item", "git.ssh_key": "~/.ssh/k",
	}, "survey", func(string) (string, bool) { return "", false }, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := config.Settings{
		"env.DATA": "/home/teo/data", "env.HOME_DIR": "/home/teo", "env.OTHER": "~someone/x", "env.MIDDLE": "a/~/b",
		"env.URL": "sqlite:////home/teo/data/survey.db", "env.BOTH": "/opt/shared:/home/teo/data", "env.KEY": "/home/teo/.ssh/k",
		"env.NOT":       "~someone/x:a/~/b",
		"secrets.TOKEN": "~/item", "git.ssh_key": "~/.ssh/k",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}
