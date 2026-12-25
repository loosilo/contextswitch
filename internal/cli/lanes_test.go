package cli

import (
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func TestTakingALaneRecordsOnlyWhatDiffersAndWhereItCameFrom(t *testing.T) {
	saved := config.Settings{"aws.profile": "dev", "kubernetes.context": "dev-cluster", "kubernetes.namespace": "orders", "env.APP_ENV": "dev"}
	theirs := config.Settings{"aws.profile": "dev", "kubernetes.context": "prod-cluster", "env.APP_ENV": "prod"}
	f := (terminal.Frame{Context: "acme-dev"}).WithLane("kubectl", theirs, saved, "acme-prod")
	want := map[string]string{"kubernetes.context": "prod-cluster", "kubernetes.namespace": ""}
	if len(f.Set) != len(want) || f.Set["kubernetes.context"] != "prod-cluster" || f.Set["kubernetes.namespace"] != "" {
		t.Errorf("Set = %v, want %v (the namespace acme-prod lacks is unset, aws and variables are not touched)", f.Set, want)
	}
	if f.Lanes["kubectl"] != "acme-prod" || len(f.Lanes) != 1 {
		t.Errorf("Lanes = %v", f.Lanes)
	}
	if got := laneSources(f); got != "kubectl from acme-prod; aws, variables and folder from acme-dev" {
		t.Errorf("laneSources = %q", got)
	}
}

func TestTakingALaneFromTheTerminalsOwnContextChangesNothing(t *testing.T) {
	saved := config.Settings{"aws.profile": "dev"}
	f := (terminal.Frame{Context: "acme-dev", Set: map[string]string{"aws.profile": "staging"}}).WithLane("aws", saved, saved, "acme-dev")
	if len(f.Set) != 0 || len(f.Lanes) != 0 {
		t.Errorf("frame = %+v, want the context's own aws again", f)
	}
}

// The frames `coswitch back` returns to share their maps with the one being replaced.
func TestChangingALaneLeavesTheEarlierFrameAsItWas(t *testing.T) {
	before := terminal.Frame{Context: "acme-dev", Set: map[string]string{"aws.profile": "staging", "env.X": "1"}, Lanes: map[string]string{"aws": "acme-staging"}}
	after := before.WithoutLane("aws")
	if len(after.Set) != 1 || len(after.Lanes) != 0 {
		t.Errorf("after = %+v", after)
	}
	if before.Set["aws.profile"] != "staging" || before.Lanes["aws"] != "acme-staging" {
		t.Errorf("the earlier frame changed: %+v", before)
	}
}

func TestALaneChangedByHandIsNotFromAContext(t *testing.T) {
	f := terminal.Frame{Context: "acme-dev", Set: map[string]string{"kubernetes.namespace": "payments"}}
	if kind, _ := f.LaneSource("kubectl"); kind != "hand" {
		t.Errorf("kubectl is %q", kind)
	}
	if kind, from := f.LaneSource("aws"); kind != "context" || from != "acme-dev" {
		t.Errorf("aws is %q from %q", kind, from)
	}
}
