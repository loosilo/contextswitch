package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

const plainProfiles = "[default]\nregion = eu-west-1\n[profile demo-shop]\n[profile demo-data]\n"

const twoClusters = `apiVersion: v1
kind: Config
current-context: demo-data
clusters: [{name: demo, cluster: {server: "https://127.0.0.1:6443"}}]
users: [{name: demo, user: {}}]
contexts:
- {name: demo-shop, context: {cluster: demo, user: demo}}
- {name: demo-data, context: {cluster: demo, user: demo}}
`

const eksCluster = `apiVersion: v1
kind: Config
clusters: [{name: prod, cluster: {server: "https://127.0.0.1:6443"}}]
users: [{name: prod, user: {exec: {command: aws, args: [eks, get-token]}}}]
contexts: [{name: prod, context: {cluster: prod, user: prod}}]
`

// machine is a made-up home with these AWS config, kubeconfig and contexts files, "" for none,
// and a PATH holding only the named tools.
func machine(t *testing.T, awsConfig, kubeconfig, contexts string, tools ...string) (*app, *bytes.Buffer) {
	t.Helper()
	home, bin := t.TempDir(), t.TempDir()
	for path, text := range map[string]string{".aws/config": awsConfig, ".kube/config": kubeconfig, ".config/coswitch/config.yaml": contexts} {
		if text == "" {
			continue
		}
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	answers := map[string]string{"aws": "echo aws-cli/2.13.17", "kubectl": "echo Client Version: v1.37.2",
		"aws v1": "echo aws-cli/1.32.0", "broken aws": "exit 1", "broken kubectl": "exit 1"}
	for _, tool := range tools {
		name := "aws"
		if strings.HasSuffix(tool, "kubectl") {
			name = "kubectl"
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+answers[tool]+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	if len(tools) == 0 { // a developer's /usr/bin may hold aws or kubectl
		t.Setenv("PATH", bin)
	}
	for _, name := range []string{"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "KUBECONFIG", "COSWITCH_CONFIG", "XDG_CONFIG_HOME", "COSWITCH_SHELL", "ZDOTDIR", "VISUAL"} {
		t.Setenv(name, "")
	}
	t.Setenv("SHELL", "/bin/zsh")
	var out bytes.Buffer
	a := &app{home: home, stdout: &out, stderr: &out, lookup: os.LookupEnv, world: plugins.World{Home: home, ConfDir: filepath.Join(home, ".config/coswitch"), StateDir: filepath.Join(home, "state")},
		state: terminal.Load(func(string) string { return "" }), reg: plugins.NewRegistry(nil)}
	return a, &out
}

func runCommand(a *app, args ...string) error {
	root := a.commands()
	root.SetArgs(args)
	return root.Execute()
}

func TestDoctorSpeaksOnlyOfWhatThePersonUses(t *testing.T) {
	const session = "[sso-session acme]\nsso_start_url = https://acme.awsapps.com/start\n"
	const form = "next: no contexts yet; run `coswitch new` in a folder you work in, or run `coswitch edit`\n"
	for _, tt := range []struct {
		name, aws, kube, contexts string
		tools                     []string
		want, not                 []string
	}{
		{name: "SSO session", aws: session, contexts: "contexts: {}\n", tools: []string{"aws", "kubectl"},
			want: []string{"ok  AWS SSO sessions configured", "aws sso login --sso-session 'acme'",
				"next: no contexts yet; run `coswitch new` in a folder you work in, or run `coswitch edit`\n`coswitch discover` makes one for each"},
			not: []string{"configure sso"}},
		{name: "plain profiles", aws: plainProfiles, contexts: "contexts: {}\n", tools: []string{"aws", "kubectl"},
			want: []string{"ok  3 AWS profiles in ~/.aws/config", form},
			not:  []string{"SSO", "sso", "discover"}},
		{name: "plain profiles without the AWS CLI", aws: plainProfiles, contexts: "contexts: {}\n",
			want: []string{form}, not: []string{"SSO", "sso", "aws:"}},
		{name: "plain profiles with AWS CLI v1", aws: plainProfiles, contexts: "contexts: {}\n", tools: []string{"aws v1"},
			want: []string{form}, not: []string{"aws:"}},
		{name: "only kubectl, beside an AWS CLI v1", kube: twoClusters, contexts: "contexts: {}\n", tools: []string{"aws v1", "kubectl"},
			want: []string{form}, not: []string{"aws"}},
		{name: "a kubectl nobody needs does not work", aws: plainProfiles, contexts: "contexts: {}\n", tools: []string{"broken kubectl"},
			want: []string{form}, not: []string{"kubectl"}},
		{name: "SSO with AWS CLI v1", aws: session, contexts: "contexts: {}\n", tools: []string{"aws v1"},
			want: []string{"!   aws: missing or unusable (requires AWS CLI v2)"}},
		{name: "an EKS cluster without the AWS CLI", kube: eksCluster, contexts: "contexts: {}\n", tools: []string{"kubectl"},
			want: []string{"!   aws: missing or unusable; kube context prod signs in with it\n"}},
		{name: "an EKS cluster with an aws that fails", kube: eksCluster, contexts: "contexts: {}\n", tools: []string{"broken aws", "kubectl"},
			want: []string{"!   aws: missing or unusable; kube context prod signs in with it\n    run: aws --version\n"}},
		{name: "an EKS cluster with AWS CLI v1", kube: eksCluster, contexts: "contexts: {}\n", tools: []string{"aws v1", "kubectl"},
			want: []string{"ok  aws: aws-cli/1.32.0\n"}, not: []string{"!   aws"}},
		{name: "only kubectl", kube: twoClusters, contexts: "contexts: {}\n", tools: []string{"kubectl"},
			want: []string{"ok  kubectl: Client", form},
			not:  []string{"SSO", "sso", "discover", "aws", "AWS"}},
		{name: "neither tool", contexts: "contexts: {}\n",
			want: []string{form},
			not:  []string{"SSO", "sso", "brew", "curl", "aws", "AWS", "kube"}},
		{name: "a context needs a missing tool", aws: session, contexts: "contexts:\n  a: {aws: {region: eu-west-1}}\n  b: {kubernetes: {namespace: x}}\n",
			want: []string{"!   aws: missing", "!   kubectl: missing"}, not: []string{"next:"}},
		{name: "kube contexts without kubectl", kube: twoClusters, contexts: "contexts: {}\n",
			want: []string{"!   kubectl: missing"}},
		{name: "a profile names a session that is not there", aws: "[profile a]\nsso_session = gone\n", contexts: "contexts: {}\n",
			tools: []string{"aws"},
			want:  []string{"!   AWS profile a uses SSO session gone, which ~/.aws/config does not define\n    run: aws configure sso-session\n", form}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, out := machine(t, tt.aws, tt.kube, tt.contexts, tt.tools...)
			_ = runCommand(a, "doctor") // the shell checks fail in a test; the report is what matters
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing %q in:\n%s", want, out.String())
				}
			}
			report := strings.ReplaceAll(out.String(), a.home, "~")
			for _, not := range tt.not {
				// the paths of the temporary folders are not doctor's words
				for _, line := range strings.Split(report, "\n") {
					if strings.Contains(line, not) && !strings.Contains(line, "coswitch binary") {
						t.Errorf("%q in: %s", not, line)
					}
				}
			}
		})
	}
}

// editor is a script run as $EDITOR: it keeps what it was given in seen, then applies sed to it.
func editor(t *testing.T, sed string) (seen string) {
	t.Helper()
	dir := t.TempDir()
	seen = filepath.Join(dir, "seen")
	script := "#!/bin/sh\ncp \"$1\" '" + seen + "'\n"
	if sed != "" {
		script += "sed '" + sed + "' '" + seen + "' > \"$1\"\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "editor"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", filepath.Join(dir, "editor"))
	return seen
}

// copyExample does what the example asks: remove "# " from its lines.
const copyExample = `/^  # my-context:$/,/^  #$/s/^  # /  /`

func TestEditShowsAnExampleOfThisMachine(t *testing.T) {
	for _, tt := range []struct {
		name, aws, kube string
		want            map[string]string
	}{
		{"profiles and clusters", plainProfiles, twoClusters, map[string]string{"env.APP_ENV": "dev", "aws.profile": "demo-shop", "kubernetes.context": "demo-data"}},
		{"only profiles", plainProfiles, "", map[string]string{"env.APP_ENV": "dev", "aws.profile": "demo-shop"}},
		{"only kubectl", "", twoClusters, map[string]string{"env.APP_ENV": "dev", "kubernetes.context": "demo-data"}},
		{"neither", "", "", map[string]string{"env.APP_ENV": "dev"}},
		{"a name YAML would misread", "[profile *ops: #1]\n", "", map[string]string{"env.APP_ENV": "dev", "aws.profile": "*ops: #1"}},
	} {
		for _, start := range []string{"contexts: {}\n", ""} {
			t.Run(tt.name+" from "+start, func(t *testing.T) {
				a, out := machine(t, tt.aws, tt.kube, start, "sed", "cp")
				t.Setenv("PATH", "/bin:/usr/bin")
				path := filepath.Join(a.home, ".config", "coswitch", "config.yaml")
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}

				seen := editor(t, "")
				if err := runCommand(a, "edit"); err != nil {
					t.Fatal(err, out.String())
				}
				shown, err := os.ReadFile(seen)
				if err != nil || !strings.Contains(string(shown), "\n  # my-context:\n") {
					t.Fatalf("no example: %v\n%s", err, shown)
				}
				saved, err := config.Load(path)
				if err != nil || len(saved.Order) != 0 {
					t.Fatalf("saved unchanged: %v %v", err, saved.Order)
				}
				if raw, _ := os.ReadFile(path); start != "" && string(raw) != start {
					t.Fatalf("an unchanged edit rewrote the file:\n%s", raw)
				}

				if start == "" { // the second edit starts from the saved starter file
					start = string(shown)
				}
				editor(t, copyExample)
				out.Reset()
				if err := runCommand(a, "edit", "--yes"); err != nil {
					t.Fatal(err, out.String())
				}
				saved, err = config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				_, got, err := saved.Resolve("my-context")
				if err != nil {
					t.Fatal(err, out.String())
				}
				if len(got) != len(tt.want) {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
				for k, v := range tt.want {
					if got[k] != v {
						t.Fatalf("got %v, want %v", got, tt.want)
					}
				}
				if !strings.Contains(out.String(), "Switch to it with `coswitch use my-context`\n") {
					t.Fatalf("no way on: %s", out.String())
				}
			})
		}
	}
}

func TestEditLeavesAFileOfThePersonsOwn(t *testing.T) {
	for name, text := range map[string]string{
		"contexts and comments": "# mine\ncontexts:\n  dev: {env: {A: b}} # keep\n",
		"only a comment":        "# coming soon\ncontexts: {}\n",
		"only discover":         "contexts: {}\ndiscover:\n  sessions: [acme]\n",
	} {
		t.Run(name, func(t *testing.T) {
			a, out := machine(t, plainProfiles, "", text)
			t.Setenv("PATH", "/bin:/usr/bin")
			seen := editor(t, "")
			if err := runCommand(a, "edit"); err != nil {
				t.Fatal(err, out.String())
			}
			shown, _ := os.ReadFile(seen)
			raw, _ := os.ReadFile(filepath.Join(a.home, ".config", "coswitch", "config.yaml"))
			if string(shown) != text || string(raw) != text {
				t.Fatalf("shown:\n%s\nsaved:\n%s", shown, raw)
			}
		})
	}
}

func TestNoContextsYetPointsWhereThePersonCanGo(t *testing.T) {
	for _, tt := range []struct{ aws, want string }{
		{plainProfiles, "run `coswitch new` in a folder you work in, or run `coswitch edit`"},
		{"[sso-session acme]\n", "run `coswitch new` in a folder you work in, or run `coswitch edit`\n`coswitch discover` makes one for each of your AWS SSO roles"},
	} {
		a, out := machine(t, tt.aws, "", "contexts: {}\n")
		if err := runCommand(a, "list"); err != nil {
			t.Fatal(err)
		}
		if want := "No contexts in ~/.config/coswitch/config.yaml yet; " + tt.want + "\n"; out.String() != want {
			t.Errorf("list: %q, want %q", out.String(), want)
		}
		fromFile := "\nfrom a .env file: `coswitch secret import .env -c x`"
		if _, err := a.findContext("x"); err == nil || err.Error() != "there are no contexts yet; "+tt.want+fromFile {
			t.Errorf("use: %v", err)
		}
		if err := runCommand(a, "folder"); err == nil || err.Error() != "there are no contexts yet; "+tt.want {
			t.Errorf("folder: %v", err)
		}
	}
}

// The example is below the first screen of an 80x24 terminal, so an editor that can is opened on its
// last line: vi puts that at the bottom, nano in the middle, and the whole example shows either way.
func TestEditOpensAtTheExample(t *testing.T) {
	a, out := machine(t, plainProfiles, "", "contexts: {}\n")
	t.Setenv("PATH", "/bin:/usr/bin")
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$1\" > '" + dir + "/at'\nsed -n \"${1#+}p\" \"$2\" > '" + dir + "/line'\n"
	if err := os.WriteFile(filepath.Join(dir, "vi"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", filepath.Join(dir, "vi"))
	if err := runCommand(a, "edit"); err != nil {
		t.Fatal(err, out.String())
	}
	line, err := os.ReadFile(filepath.Join(dir, "line"))
	if err != nil || string(line) != "  #   aws: demo-shop\n" {
		at, _ := os.ReadFile(filepath.Join(dir, "at"))
		t.Fatalf("opened at %q: %q %v", at, line, err)
	}
}

// Plain profiles are often only in ~/.aws/credentials: doctor counts them, edit's example names
// one, and a context can use it.
func TestCredentialsFileProfilesLeadToAContext(t *testing.T) {
	a, out := machine(t, "", "", "contexts: {}\n")
	t.Setenv("PATH", "/bin:/usr/bin")
	if err := os.MkdirAll(filepath.Join(a.home, ".aws"), 0700); err != nil {
		t.Fatal(err)
	}
	keys := "[demo-shop]\naws_access_key_id = example\n[demo-data]\naws_access_key_id = example\n"
	if err := os.WriteFile(filepath.Join(a.home, ".aws", "credentials"), []byte(keys), 0600); err != nil {
		t.Fatal(err)
	}
	_ = runCommand(a, "doctor")
	if !strings.Contains(out.String(), "ok  2 AWS profiles in ~/.aws/credentials\n") {
		t.Fatal(out.String())
	}
	editor(t, copyExample)
	if err := runCommand(a, "edit", "--yes"); err != nil {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := runCommand(a, "show", "my-context"); err != nil || !strings.Contains(out.String(), "demo-shop") {
		t.Fatal(err, out.String())
	}
}

// A kubeconfig is data: a diagnostic starts nothing because one names a file by path.
func TestDoctorStartsNothingAKubeconfigNamesByPath(t *testing.T) {
	a, out := machine(t, "", "", "contexts: {}\n", "aws", "kubectl")
	mark := filepath.Join(a.home, "started")
	script := "#!/bin/sh\n: >'" + mark + "'\n"
	for name, command := range map[string]string{"tools/aws": filepath.Join(a.home, "tools/aws"), ".kube/bin/aws": "./bin/aws"} {
		kubeconfig := strings.Replace(eksCluster, "command: aws,", "command: '"+command+"',", 1)
		for file, text := range map[string]string{name: script, ".kube/config": kubeconfig} {
			path := filepath.Join(a.home, file)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0700); err != nil {
				t.Fatal(err)
			}
		}
		out.Reset()
		_ = runCommand(a, "doctor")
		if _, err := os.Stat(mark); !os.IsNotExist(err) {
			t.Fatalf("doctor started %s: %v\n%s", command, err, out)
		}
	}
}

func TestAMissingNameSaysHowToMakeIt(t *testing.T) {
	a := emptyApp(t, &bytes.Buffer{}, t.TempDir())
	addContext(a, "orchard", config.Settings{"env.APP_ENV": "dev"}, "")
	for _, typed := range []string{"yoga", "orchad"} {
		_, err := a.findContext(typed)
		if err == nil || !strings.Contains(err.Error(), "to create it, run `coswitch` and press +, or run `coswitch edit`") {
			t.Errorf("%s: %v", typed, err)
		}
		if err == nil || !strings.Contains(err.Error(), "`coswitch secret import .env -c "+typed+"`") {
			t.Errorf("%s: no way from a .env file: %v", typed, err)
		}
	}
}

func TestAMissingNameInAnEmptyConfigNamesTheImport(t *testing.T) {
	a := emptyApp(t, &bytes.Buffer{}, t.TempDir())
	for typed, want := range map[string]string{
		"yoga": "coswitch secret import .env -c yoga`", "Orin's shop": `coswitch secret import .env -c 'Orin'\''s shop'`,
	} {
		if _, err := a.findContext(typed); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", typed, err)
		}
	}
	// NAME=value typed where a context goes is often a password: it is not put in a command to run.
	if _, err := a.findContext("DB_PASSWORD=pw-fixture"); err == nil || strings.Contains(err.Error(), "secret import") {
		t.Errorf("offered to import into an assignment: %v", err)
	}
}
