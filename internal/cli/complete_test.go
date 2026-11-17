package cli

import (
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/plugins"
)

type keysOnly []plugins.Key

func (keysOnly) Name() string                                { return "infra" }
func (keysOnly) About() string                               { return "" }
func (k keysOnly) Keys() []plugins.Key                       { return k }
func (keysOnly) Apply(*plugins.Input, *plugins.Effect) error { return nil }

// Only the NAME placeholder of env and secrets is left out: a key that merely contains it is a key.
func TestCompletionKeepsKeysContainingNAME(t *testing.T) {
	a := &app{reg: plugins.NewRegistry([]plugins.Plugin{keysOnly{{Name: "CLUSTER_NAME"}, {Name: "DB_NAME"}}})}
	got := strings.Join(a.completeKeysEq(), "\n")
	for _, want := range []string{"infra.CLUSTER_NAME=", "infra.DB_NAME="} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is not offered:\n%s", want, got)
		}
	}
	if strings.Contains(got, ".NAME=") {
		t.Errorf("the NAME placeholder is offered:\n%s", got)
	}
}
