package aws

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The stderr below is what the named AWS CLI versions printed for made-up accounts.

const denial = "User: arn:aws:sts::111122223333:assumed-role/ReadOnly/sam is not authorized to perform: eks:ListClusters on resource: arn:aws:eks:eu-west-1:111122223333:cluster/*"

const denied2_13 = `
An error occurred (AccessDeniedException) when calling the ListClusters operation (reached max retries: 0): ` + denial + `
`

const denied2_34_0 = `
aws: [ERROR]: An error occurred (AccessDeniedException) when calling the ListClusters operation (reached max retries: 0): ` + denial + `

Additional error details:
message: ` + denial + `
`

const denied2_44 = `
aws: [ERROR]: An error occurred (AccessDeniedException) when calling the ListClusters operation (reached max retries: 0): ` + denial + `
`

const failed2_13 = `
An error occurred (ClientException) when calling the DescribeCluster operation (reached max retries: 0): The account is not authorized for this cluster.
`

const failed2_34_0 = `
aws: [ERROR]: An error occurred (ClientException) when calling the DescribeCluster operation (reached max retries: 0): The account is not authorized for this cluster.

Additional error details:
clusterName: acme
subscriptionId: s-1
message: The account is not authorized for this cluster.
`

const failed2_44 = `
aws: [ERROR]: An error occurred (ClientException) when calling the DescribeCluster operation (reached max retries: 0): The account is not authorized for this cluster.

Additional error details:
clusterName: acme
subscriptionId: s-1
`

// 2.44.8 with cli_error_format = json in the config, despite --output json.
const deniedAsJSON = `{
    "Message": "` + denial + `",
    "Code": "AccessDeniedException",
    "message": "` + denial + `"
}
`

// fakeAWS puts an aws on PATH whose refusal of the ReadOnly role is refusal, printed as JSON
// unless the call asks for the text format, and whose describe-cluster fails with failure.
func fakeAWS(t *testing.T, refusal, failure string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"refusal": refusal, "failure": failure, "json": deniedAsJSON,
		"aws": `#!/bin/sh
dir=${0%/*}
case "$2 $4" in
"list-clusters ReadOnly")
	if [ "$AWS_CLI_ERROR_FORMAT" = enhanced ]; then cat "$dir/refusal" >&2; else cat "$dir/json" >&2; fi
	exit 254 ;;
list-clusters*) echo '{"clusters": ["acme"]}' ;;
*) [ -s "$dir/failure" ] && { cat "$dir/failure" >&2; exit 254; }
	echo '{"cluster": {"endpoint": "https://acme"}}' ;;
esac
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AWS_CLI_ERROR_FORMAT", "json")
}

func scanAcme() Scan {
	profiles := []*Profile{
		{Name: "ReadOnly", AccountID: "111122223333", Role: "ReadOnly"},
		{Name: "Admin", AccountID: "111122223333", Role: "AdministratorAccess"},
	}
	return Clusters(CLIWith(os.DevNull), []Account{{ID: "111122223333", Name: "acme"}}, profiles, []string{"eu-west-1"})
}

func TestARefusedRoleIsSkippedWhateverTheCLIPrintsAfterIt(t *testing.T) {
	for version, stderr := range map[string]string{"2.13.17": denied2_13, "2.34.0": denied2_34_0, "2.44.8": denied2_44} {
		t.Run(version, func(t *testing.T) {
			fakeAWS(t, stderr, "")
			s := scanAcme()
			if len(s.Problems) != 0 || len(s.Clusters) != 1 || s.Clusters[0].Profile != "Admin" {
				t.Errorf("clusters %v, problems %q; want the one cluster through Admin, no problem", s.Clusters, s.Problems)
			}
		})
	}
}

func TestAFailedCallIsReportedInOneLine(t *testing.T) {
	want := []string{"cluster acme of acme: aws eks describe-cluster: An error occurred (ClientException) when calling the DescribeCluster operation (reached max retries: 0): The account is not authorized for this cluster."}
	for version, stderr := range map[string]string{"2.13.17": failed2_13, "2.34.0": failed2_34_0, "2.44.8": failed2_44} {
		t.Run(version, func(t *testing.T) {
			fakeAWS(t, denied2_13, stderr)
			if s := scanAcme(); !slices.Equal(s.Problems, want) {
				t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(s.Problems, "\n"), want[0])
			}
		})
	}
}

// Failures that are not AWS answering keep their last line, as before.
func TestAnErrorThatIsNotAnAnswerKeepsItsLastLine(t *testing.T) {
	fakeAWS(t, `
aws: [ERROR]: Could not connect to the endpoint URL: "https://eks.eu-west-1.amazonaws.com/clusters"
`, "")
	want := []string{`clusters of acme in eu-west-1: aws eks list-clusters: Could not connect to the endpoint URL: "https://eks.eu-west-1.amazonaws.com/clusters"`}
	if s := scanAcme(); !slices.Equal(s.Problems, want) {
		t.Errorf("problems %q, want %q", s.Problems, want)
	}
}
