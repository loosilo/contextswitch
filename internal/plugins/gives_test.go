package plugins

import (
	"slices"
	"testing"
)

// What a context's settings would set is told from what each plugin declares, without running anything.
func TestGivesAreTheVariablesASettingSets(t *testing.T) {
	mine, err := ParseTool("heroku", []byte("sets: HEROKU_APP\n"))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRegistry([]Plugin{mine})
	for key, want := range map[string][]string{
		"env.LABELS_TRAY":      {"LABELS_TRAY"},
		"secrets.MAIL_TOKEN":   {"MAIL_TOKEN"},
		"git.name":             {"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"},
		"git.email":            {"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"},
		"git.ssh_key":          {"GIT_SSH_COMMAND"},
		"docker.context":       {"DOCKER_CONTEXT"},
		"aws.profile":          {"AWS_PROFILE"},
		"aws.region":           {"AWS_REGION", "AWS_DEFAULT_REGION"},
		"venv.path":            {"VIRTUAL_ENV"},
		"terraform.name":       {"TF_WORKSPACE"},
		"heroku.name":          {"HEROKU_APP"},
		"versions.node":        nil, // PATH
		"kubernetes.context":   nil, // KUBECONFIG is a list
		"kubernetes.namespace": nil,
		"nothing.at_all":       nil,
	} {
		if got := r.Gives(key); !slices.Equal(got, want) {
			t.Errorf("%s gives %v, want %v", key, got, want)
		}
	}
}
