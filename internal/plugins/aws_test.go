package plugins

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func awsApply(t *testing.T, settings, before map[string]string) *Effect {
	t.Helper()
	w := world(t)
	os.MkdirAll(filepath.Join(w.Home, ".aws"), 0o700)
	os.WriteFile(filepath.Join(w.Home, ".aws", "config"),
		[]byte("[profile client-b]\nregion = eu-central-1\n[profile bare]\n"), 0o600)
	in := input(w, settings)
	in.Base = func(k string) (string, bool) { v, ok := before[k]; return v, ok }
	var e Effect
	if err := (AWS{}).Apply(in, &e); err != nil {
		t.Fatal(err)
	}
	return &e
}

func unset(e *Effect) []string {
	var out []string
	for _, v := range e.Vars {
		if v.Value == nil {
			out = append(out, v.Name)
		}
	}
	slices.Sort(out)
	return out
}

// Each of these makes at least one AWS tool act as someone other than AWS_PROFILE says.
func TestAWSProfileUnsetsWhatWouldWinOverIt(t *testing.T) {
	win := []string{
		"AWS_ACCESS_KEY", "AWS_ACCESS_KEY_ID", "AWS_BEARER_TOKEN_BEDROCK", "AWS_DEFAULT_PROFILE",
		"AWS_ROLE_ARN", "AWS_SECRET_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_SESSION_TOKEN",
		"AWS_WEB_IDENTITY_TOKEN_FILE",
	}
	before := map[string]string{"AWS_CONTAINER_CREDENTIALS_FULL_URI": "http://127.0.0.1/creds"}
	for _, k := range win {
		before[k] = "old"
	}
	before["AWS_DEFAULT_PROFILE"] = "" // set but empty still counts

	e := awsApply(t, map[string]string{"aws.profile": "client-b"}, before)
	if got := unset(e); !slices.Equal(got, win) {
		t.Errorf("unset %v, want %v", got, win)
	}
	changes := AWS{}.Keys()[0].Changes
	for _, k := range win {
		if !strings.Contains(changes+",", " "+k+",") {
			t.Errorf("Changes does not list %s: %s", k, changes)
		}
	}
	if got := unset(awsApply(t, map[string]string{"aws.profile": "client-b"}, nil)); len(got) > 0 {
		t.Errorf("a terminal with none of them: unset %v", got)
	}
}

func TestAWSNamesARegionLeftInTheTerminal(t *testing.T) {
	both := map[string]string{"AWS_REGION": "eu-west-1", "AWS_DEFAULT_REGION": "us-east-1"}
	for name, c := range map[string]struct {
		settings, before map[string]string
		want             []string
	}{
		"both differ from the profile": {map[string]string{"aws.profile": "client-b"}, both, []string{
			"AWS_REGION=eu-west-1 stays: some tools use it, not eu-central-1",
			"AWS_DEFAULT_REGION=us-east-1 stays: some tools use it, not eu-central-1",
		}},
		"the profile has no region": {map[string]string{"aws.profile": "bare"},
			map[string]string{"AWS_REGION": "eu-west-1"}, []string{"AWS_REGION=eu-west-1 stays: the context sets no region"}},
		"same as the profile's": {map[string]string{"aws.profile": "client-b"},
			map[string]string{"AWS_REGION": "eu-central-1", "AWS_DEFAULT_REGION": ""}, nil},
		"the context sets the region": {map[string]string{"aws.profile": "client-b", "aws.region": "eu-west-2"}, both, nil},
		"the context sets the variables": {map[string]string{"aws.profile": "client-b",
			"env.AWS_REGION": "eu-west-2", "env.AWS_DEFAULT_REGION": "eu-west-2"}, both, nil},
		"no profile": {map[string]string{}, both, nil},
	} {
		if got := awsApply(t, c.settings, c.before).Conflicts; !slices.Equal(got, c.want) {
			t.Errorf("%s: notes %q, want %q", name, got, c.want)
		}
	}
}
