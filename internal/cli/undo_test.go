package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/plugins"
)

func undoApp(t *testing.T) (*app, *bytes.Buffer) {
	home := t.TempDir()
	var out bytes.Buffer
	return &app{reg: plugins.NewRegistry(nil), home: home, stderr: &out, world: plugins.World{Home: home, StateDir: filepath.Join(home, "state")}}, &out
}

func TestUndoPutsBackWhatDiscoverWroteAndRemovesWhatItCreated(t *testing.T) {
	a, out := undoApp(t)
	awsConfig, eks := filepath.Join(a.home, "aws config"), filepath.Join(a.home, "eks.kubeconfig")
	os.WriteFile(awsConfig, []byte("[profile mine]\n"), 0o600)
	writes := []write{{awsConfig, []byte("[profile mine]\n# BEGIN coswitch\n")}, {eks, []byte("clusters\n")}}
	if _, err := a.saveBackup(writes, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, w := range writes {
		os.WriteFile(w.path, w.data, 0o600)
	}

	if err := a.undoDiscover(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if b, _ := os.ReadFile(awsConfig); string(b) != "[profile mine]\n" {
		t.Errorf("aws config is %q", b)
	}
	if _, err := os.Stat(eks); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("eks.kubeconfig, which discover created, is still there: %v", err)
	}
	for _, want := range []string{"  ~ ~/aws config      put back as it was", "  - ~/eks.kubeconfig  removed: discover had created it"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}

	out.Reset()
	if err := a.undoDiscover(); err != nil {
		t.Fatalf("a second undo: %v\n%s", err, out)
	}
	if strings.Count(out.String(), "already as it was before") != 2 {
		t.Errorf("a second undo should change nothing:\n%s", out)
	}
}

func TestUndoKeepsAFileChangedSinceDiscover(t *testing.T) {
	a, out := undoApp(t)
	config := filepath.Join(a.home, "config.yaml")
	os.WriteFile(config, []byte("contexts: {}\n"), 0o600)
	dir, err := a.saveBackup([]write{{config, []byte("contexts: {dev: {}}\n")}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	edited := "contexts: {dev: {}, mine: {}}\n" // a context the person added after discover
	os.WriteFile(config, []byte(edited), 0o600)

	var exit exitError
	if err := a.undoDiscover(); !errors.As(err, &exit) || exit != 1 {
		t.Fatalf("undo over an edited file: %v, want exit status 1", err)
	}
	if b, _ := os.ReadFile(config); string(b) != edited {
		t.Errorf("the person's edit is lost: %q", b)
	}
	want := "✗ ~/config.yaml  kept: it changed after discover wrote it. Put the copy back with `cp ~/state/backups/" + filepath.Base(dir) + "/1-config.yaml ~/config.yaml`"
	if !strings.Contains(out.String(), want) {
		t.Errorf("no %q in:\n%s", want, out)
	}
}

func TestUndoWithoutABackupSaysWhere(t *testing.T) {
	a, _ := undoApp(t)
	err := a.undoDiscover()
	if err == nil || err.Error() != "nothing to undo: discover has not written any file yet (it keeps its copies in ~/state/backups)" {
		t.Errorf("got %v", err)
	}
}

func TestShellPathQuotesOnlyWhatNeedsIt(t *testing.T) {
	a := &app{reg: plugins.NewRegistry(nil), home: "/home/sam"}
	for in, want := range map[string]string{
		"/home/sam/.aws/config":       "~/.aws/config",
		"/home/sam/my files/it's.txt": `~/'my files/it'\''s.txt'`,
		"/etc/coswitch":               "/etc/coswitch",
	} {
		if got := a.shellPath(in); got != want {
			t.Errorf("shellPath(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestAWriteThatFailsHalfwayCanBeUndone(t *testing.T) {
	a, out := undoApp(t)
	t.Setenv("AWS_CONFIG_FILE", "")
	os.MkdirAll(filepath.Join(a.home, ".aws"), 0o700)
	mine := "[profile mine]\nregion = eu-west-1\n"
	os.WriteFile(filepath.Join(a.home, ".aws", "config"), []byte(mine), 0o600)
	cfg, err := aws.Load(a.home)
	if err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(a.home, "locked")
	os.MkdirAll(locked, 0o500) // nothing can be created in it
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	d := &discovery{aws: cfg, eksPath: filepath.Join(locked, "eks.kubeconfig")}
	p := &discoverPlan{writes: []write{{cfg.Path, []byte(mine + "# BEGIN coswitch\n# END coswitch\n")}, {d.eksPath, []byte("clusters\n")}}}

	_, err = a.writePlan(p, d)
	if err == nil || !strings.Contains(err.Error(), "could not write ~/locked/eks.kubeconfig: ") ||
		!strings.Contains(err.Error(), "`coswitch discover --undo` puts back the files written before it") {
		t.Fatalf("got %v", err)
	}
	if err := a.undoDiscover(); err != nil {
		t.Fatalf("undo: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(cfg.Path); string(b) != mine {
		t.Errorf("~/.aws/config after undo: %q", b)
	}
}
