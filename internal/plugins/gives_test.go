package plugins

import (
	"slices"
	"testing"
)

// A value from outside coswitch is hidden for its looks: coswitch knows nothing of it but its name.
func TestHoldsASecretByItsLooks(t *testing.T) {
	for _, value := range []string{
		"sk_live_zzfake0", "github_pat_zzfake", "sk-proj-zzfake0", "--token=ghp_zzfake00",
		"eyJ6emZha2UiOjF9.eyJ6emZha2UiOjJ9.c2ln", "Authorization: Basic zzfake", "bearer zzfake",
		"-----BEGIN OPENSSH PRIVATE KEY-----", "zzfake9f8a7b6c5d4e3f2a1b", "https://ci.example/run/zzfake9f8a7b6c5d4e3f",
	} {
		if !ValueLooksSecret(value) {
			t.Errorf("%q is shown", value)
		}
	}
	for _, value := range []string{
		"2", "bikehire", "ASIA", "eu-west-1", "acme-dev/AdministratorAccess-123456789012",
		"old@bikehire.example", "postgres://app:••••••@db.example/shop", "550e8400-e29b-41d4-a716-446655440000",
		"~/work/bike-hire/kubeconfig", "/var/folders/td/609dj45d7gl546wl1mn7dsbh0000gn/T/kube", "ssh -i ~/.ssh/id_work",
	} {
		if ValueLooksSecret(value) {
			t.Errorf("%q is hidden", value)
		}
	}
}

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
		"git.signing_key":      {"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0"},
		"docker.context":       {"DOCKER_CONTEXT"},
		"aws.profile":          {"AWS_PROFILE"},
		"aws.region":           {"AWS_REGION", "AWS_DEFAULT_REGION"},
		"venv.path":            {"VIRTUAL_ENV"},
		"terraform.name":       {"TF_WORKSPACE"},
		"heroku.name":          {"HEROKU_APP"},
		"versions.node":        nil, // PATH
		"kubernetes.context":   {"KUBECONFIG"},
		"kubernetes.namespace": {"KUBECONFIG"},
		"kubernetes.kubectl":   nil,
		"nothing.at_all":       nil,
	} {
		if got := r.Gives(key); !slices.Equal(got, want) {
			t.Errorf("%s gives %v, want %v", key, got, want)
		}
	}
}
