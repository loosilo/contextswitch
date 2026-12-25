package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func TestReportKeepsValuesAtEveryWidth(t *testing.T) {
	old, next := "/old/first:/old/second", "/new/first:/new/second:/new/third"
	p := &plan{effect: plugins.Effect{}}
	for _, width := range []int{0, 20, 80, 100} {
		var out bytes.Buffer
		a := &app{reg: plugins.NewRegistry(nil), home: "/home/user", stderr: &out, width: width, color: true}
		a.printChanges(p, []terminal.Change{{Name: "KUBECONFIG", Old: &old, New: &next, From: "kubernetes.context"}},
			[]fileChange{{File: plugins.File{Path: "/some/very/long/file.yaml"}, About: "namespace new (was old)"}})
		plain := ansi.Strip(out.String())
		joined := strings.ReplaceAll(plain, "\n", "")
		for _, want := range []string{next, "(was " + old + ")", "/some/very/long/file.yaml", "namespace new (was old)", "kubernetes.context"} {
			if !strings.Contains(joined, want) {
				t.Errorf("width %d lost %q: %s", width, want, plain)
			}
		}
		if width > 0 {
			for _, line := range strings.Split(out.String(), "\n") {
				if ansi.StringWidth(line) > width {
					t.Errorf("width %d overflow: %q", width, line)
				}
			}
		} else if strings.Count(plain, "\n") != 2 {
			t.Errorf("redirected report was wrapped: %q", plain)
		}
	}
}

func TestGroupingKeepsSecretsSeparate(t *testing.T) {
	value, old := "dummy-secret", "old-dummy-secret"
	changes := []terminal.Change{
		{Name: "PUBLIC", New: &value, Old: &old, From: "plugin.value"},
		{Name: "API_TOKEN", New: &value, Old: &old, From: "plugin.value"},
		{Name: "LINKED", Secret: true, New: &value, Old: &old, From: "plugin.value"},
	}
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), stderr: &out, width: 100}
	a.printChanges(&plan{}, changes, nil)
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "API_TOKEN") || strings.Contains(line, "LINKED") {
			if strings.Contains(line, "PUBLIC") || strings.Contains(line, value) || strings.Contains(line, old) || !strings.Contains(line, mask) {
				t.Errorf("unsafe secret line: %q", line)
			}
		}
	}
	if !strings.Contains(out.String(), "PUBLIC=dummy-secret (was old-dummy-secret)") {
		t.Fatal(out.String())
	}
}

func TestColumnsUseDisplayWidth(t *testing.T) {
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), stderr: &out, width: 20, color: true}
	a.columns([][2]string{{"界界界界界界界界界界界", "é context"}})
	for _, line := range strings.Split(out.String(), "\n") {
		if ansi.StringWidth(line) > a.width {
			t.Errorf("line overflowed: %q", line)
		}
	}
	if got := strings.ReplaceAll(ansi.Strip(out.String()), "\n", ""); !strings.Contains(got, "界界界界界界界界界界界") {
		t.Fatal(got)
	}
}

// The README's first switch ends with `coswitch off`, whose longest line is 49 columns wide.
func TestOffAfterTheReadmeDemoPrintsOneColumn(t *testing.T) {
	var changes []terminal.Change
	for _, v := range []struct{ name, value string }{
		{"APP_ENV", "development"},
		{"GIT_AUTHOR_EMAIL", "developer@example.com"},
		{"GIT_AUTHOR_NAME", "Example Developer"},
		{"GIT_COMMITTER_EMAIL", "developer@example.com"},
		{"GIT_COMMITTER_NAME", "Example Developer"},
	} {
		changes = append(changes, terminal.Change{Name: v.name, Old: &v.value})
	}
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), stderr: &out, width: 110}
	a.printChanges(&plan{}, changes, nil)
	column := -1
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		at := strings.Index(line, "as before coswitch")
		if column >= 0 && at != column {
			t.Fatalf("lines are not in one column:\n%s", out.String())
		}
		column = at
	}
}

func TestGroupingIsOnlyForTerminalsAndEqualChanges(t *testing.T) {
	value, old, other := "eu-west-1", "eu-west-2", "us-east-1"
	for _, width := range []int{0, 100} {
		var out bytes.Buffer
		a := &app{reg: plugins.NewRegistry(nil), stderr: &out, width: width}
		a.printChanges(&plan{}, []terminal.Change{
			{Name: "AWS_REGION", New: &value, Old: &old, From: "aws.region"},
			{Name: "AWS_DEFAULT_REGION", New: &value, Old: &old, From: "aws.region"},
			{Name: "OTHER_REGION", New: &value, Old: &other, From: "aws.region"},
		}, nil)
		grouped := strings.Contains(out.String(), "AWS_REGION, AWS_DEFAULT_REGION=")
		if grouped != (width > 0) || !strings.Contains(out.String(), "OTHER_REGION=eu-west-1 (was us-east-1)") {
			t.Fatalf("width %d: %s", width, out.String())
		}
	}
}

func TestTipClaimIsExclusive(t *testing.T) {
	a := &app{reg: plugins.NewRegistry(nil), world: plugins.World{StateDir: t.TempDir()}}
	var winners atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 32 {
		wg.Go(func() {
			<-start
			if a.firstTime("kubectl-question") {
				winners.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if winners.Load() != 1 || a.firstTime("kubectl-question") {
		t.Fatalf("tip claimed %d times", winners.Load())
	}
	info, err := os.Stat(filepath.Join(a.world.StateDir, "told", "kubectl-question"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("marker permissions: %v, %v", info, err)
	}
}

func TestTipDoesNotFollowDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	a := &app{reg: plugins.NewRegistry(nil), world: plugins.World{StateDir: dir}}
	if err := os.Mkdir(filepath.Join(dir, "told"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "must-not-create")
	if err := os.Symlink(target, filepath.Join(dir, "told", "kubectl-question")); err != nil {
		t.Fatal(err)
	}
	a.firstTime("kubectl-question")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("marker wrote through a symlink: %v", err)
	}
}

func TestTipStorageFailureStillShowsTip(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "told"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &app{reg: plugins.NewRegistry(nil), world: plugins.World{StateDir: dir}}
	if !a.firstTime("kubectl-question") {
		t.Fatal("tip suppressed without saving its marker")
	}
	data, err := os.ReadFile(filepath.Join(dir, "told"))
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
}

func TestSwitchReportNotesIgnoreStandaloneDescriptions(t *testing.T) {
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), home: "/home/user", stderr: &out, width: 96}
	profile, region := "local", "eu-west-1"
	a.printChanges(&plan{}, []terminal.Change{
		{Name: "AWS_PROFILE", New: &profile, From: "aws.profile"},
		{Name: "AWS_REGION", New: &region, From: "aws.region"},
		{Name: "AWS_DEFAULT_REGION", New: &region, From: "aws.region"},
	}, []fileChange{{File: plugins.File{
		Path: "/home/user/.local/state/coswitch/kube/12345.yaml",
		From: "this terminal's kubeconfig",
	}, About: "kubectl uses context rancher-desktop, namespace orders", created: true}})
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "AWS_PROFILE=local") {
			want := "  + AWS_PROFILE=local" + strings.Repeat(" ", 26) + "aws.profile"
			if line != want {
				t.Fatalf("notes are pushed beyond the widest value:\nwant %q\ngot  %q", want, line)
			}
			return
		}
	}
	t.Fatal("missing AWS_PROFILE change")
}

// What a profile unsets is a long list: `coswitch set` breaks it between names, not inside one.
func TestListKeysKeepsVariableNamesWhole(t *testing.T) {
	var out bytes.Buffer
	a := &app{stderr: &out, width: 80, reg: plugins.NewRegistry(nil), state: &terminal.State{}}
	if err := a.listKeys(); err != nil {
		t.Fatal(err)
	}
	words := strings.Fields(strings.ReplaceAll(out.String(), ",", " "))
	for _, name := range strings.Fields(strings.ReplaceAll((plugins.AWS{}).Keys()[0].Changes, ",", " ")) {
		if !slices.Contains(words, name) {
			t.Errorf("%s was cut:\n%s", name, out.String())
		}
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "AWS_") && ansi.StringWidth(line) > a.width {
			t.Errorf("line overflowed: %q", line)
		}
	}
}
