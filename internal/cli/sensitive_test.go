package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

// A mistyped argument is repeated in errors, quoted: no command may print its value that way.
func TestNoCommandPrintsAMistypedSecretArgument(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(config.Dir(home), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config.Dir(home), "config.yaml"), []byte("contexts: {dev: {}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var commands [][]string
	app, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	root := app.commands()
	root.InitDefaultHelpCmd()
	commands = append(commands, nil)
	for _, c := range root.Commands() {
		commands = append(commands, []string{c.Name()})
		for _, sub := range c.Commands() {
			commands = append(commands, []string{c.Name(), sub.Name()})
		}
	}
	commands = append(commands, []string{"use", "dev"}, []string{"lane", "aws"}, []string{"take", "aws"}, []string{"secret", "set", "MESSAGE"})

	output, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	defer func() { os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr }()

	for _, arg := range []string{`a"TOKEN=zz-secret`, `a\TOKEN=zz-secret`, `a'TOKEN=zz-secret`, "a\tTOKEN=zz-secret", `TOKEN=zz-"secret`} {
		for _, command := range commands {
			args := append(append([]string{}, command...), arg)
			if err := output.Truncate(0); err != nil {
				t.Fatal(err)
			}
			if _, err := output.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			os.Stdin, os.Stdout, os.Stderr = stdin, output, output
			Main(args)
			os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr
			printed, err := os.ReadFile(output.Name())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(printed), "zz-") {
				t.Errorf("coswitch %q printed the value:\n%s", args, printed)
			}
		}
	}
}

// A program that asks for a password is not one.
func TestAskpassIsShownAndSecretsStayMasked(t *testing.T) {
	for _, name := range []string{"GIT_ASKPASS", "SSH_ASKPASS", "env.GIT_ASKPASS"} {
		if plugins.LooksSecret(name) {
			t.Errorf("%s is masked; it names no secret", name)
		}
	}
	for _, name := range []string{"GH_TOKEN", "DB_PASSWORD", "API_KEY", "DBPASS", "PGPASSWORD", "ROOTPWD", "ASKPASS_TOKEN", "GIT_ASKPASS_PASSWORD",
		"PRIVATE_ASKPASS", "env.PRIVATE_ASKPASS", "SUDO_ASKPASS", "SSH_ASKPASS_REQUIRE", "MY_GIT_ASKPASS", "git_askpass"} {
		if !plugins.LooksSecret(name) {
			t.Errorf("%s is shown", name)
		}
	}
}

// Variables whose tool says they hold a password, token or key, and the ones beside them that do not.
func TestToolsOwnSecretVariablesAreMasked(t *testing.T) {
	for _, name := range []string{"MYSQL_PWD", "env.MYSQL_PWD", "DB_PWD", "REDISCLI_AUTH", "COMPOSER_AUTH", "CONSUL_HTTP_AUTH",
		"NOMAD_HTTP_AUTH", "npm_config__auth", "DOCKER_AUTH_CONFIG", "AZURE_STORAGE_KEY", "AZURE_STORAGE_CONNECTION_STRING",
		"AZURE_DEVOPS_EXT_PAT", "GITHUB_PAT", "AZURE_ACCOUNT_KEY", "AZURE_ACCOUNT_SAS", "B2_ACCOUNT_KEY", "B2_APPLICATION_KEY",
		"ST_KEY", "RAILS_MASTER_KEY", "SOPS_AGE_KEY", "TS_AUTHKEY", "BW_SESSION", "OP_SESSION", "OP_SESSION_acme",
		"SECRET_CLIENT_KEY", "git.pwd"} {
		if !plugins.LooksSecret(name) {
			t.Errorf("%s is shown", name)
		}
	}
	for _, name := range []string{"PWD", "OLDPWD", "env.PWD", "env.OLDPWD", "GIT_ASKPASS", "SSH_ASKPASS",
		"GIT_SSL_KEY", "VAULT_CLIENT_KEY", "CONSUL_CLIENT_KEY", "NOMAD_CLIENT_KEY", "ETCDCTL_KEY", "NATS_KEY",
		"git.ssh_key", "ssh_key", "signing_key", "git.signing_key", "SSH_AUTH_SOCK", "XAUTHORITY", "PATH", "GIT_CONFIG_KEY_0",
		"SOPS_AGE_KEY_FILE", "DESKTOP_SESSION", "MONKEY"} {
		if plugins.LooksSecret(name) {
			t.Errorf("%s is masked", name)
		}
	}
}
