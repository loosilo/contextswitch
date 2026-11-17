package cli

import (
	"bytes"
	"runtime/debug"
	"testing"

	"github.com/loosilo/contextswitch/internal/plugins"
)

func TestVersionWithoutConfig(t *testing.T) {
	t.Setenv("COSWITCH_CONFIG", t.TempDir()+"/missing.yaml")
	var out bytes.Buffer
	a := &app{stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
	root := a.commands()
	root.SetArgs([]string{"--version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "coswitch dev\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestReleaseVersion(t *testing.T) {
	for _, tt := range []struct{ name, linked, module, want string }{
		{"downloaded release", "v0.2.0", "v0.1.0", "v0.2.0"},
		{"go install", "dev", "v0.1.0", "v0.1.0"},
		{"local build", "dev", "(devel)", "dev"},
		{"missing module", "dev", "", "dev"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Version: tt.module}}
			if got := releaseVersion(tt.linked, info); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
	if got := releaseVersion("dev", nil); got != "dev" {
		t.Fatalf("without build info: %q", got)
	}
}
