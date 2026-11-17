package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func TestPanelSaveQuotesContextInSwitchHint(t *testing.T) {
	cfg, err := config.Parse(filepath.Join(t.TempDir(), "config.yaml"), []byte("contexts:\n  first user's: {env: {APP: before}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COSWITCH_CONFIG", cfg.Path)
	a := &app{cfg: cfg, reg: plugins.NewRegistry(nil), state: &terminal.State{Frame: terminal.Frame{Context: "first user's"}}}
	msg, err := (panelData{a}).Save("first user's", "env.APP", "after")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "`coswitch use 'first user'\\''s'` applies it here.") {
		t.Fatalf("unquoted switch hint: %s", msg)
	}
}
