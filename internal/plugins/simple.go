package plugins

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// Env sets variables written by hand. Values can use other settings, as in APP_NAMESPACE:
// ${kubernetes.namespace}.
type Env struct{}

func (Env) Name() string  { return "env" }
func (Env) About() string { return "Any environment variable" }
func (Env) Keys() []Key {
	return []Key{{Name: AnyName, Help: "sets the variable NAME; ${setting} in a value is that setting's value",
		Changes: "NAME", Example: "APP_NAMESPACE: ${kubernetes.namespace}"}}
}

func (Env) Apply(in *Input, out *Effect) error {
	for _, setting := range in.Section("env") {
		out.Set(setting.Key, setting.Value, "env."+setting.Key)
	}
	return nil
}

// LooksSecret says whether a variable's name suggests its value is a secret: coswitch then masks it
// when shown, and keeps only a hash of it in the terminal's state.
func LooksSecret(name string) bool {
	n := strings.ToUpper(name)
	for _, w := range []string{"SECRET", "PASSWORD", "PASSWD", "TOKEN", "API_KEY", "APIKEY", "PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// Secrets sets variables from the system keychain. The config only names the item.
type Secrets struct{}

func (Secrets) Name() string { return "secrets" }
func (Secrets) About() string {
	return "Variables whose values live in the macOS Keychain or Secret Service"
}
func (Secrets) Keys() []Key {
	return []Key{{Name: AnyName, Help: "sets NAME from the keychain item the value names; `coswitch secret set NAME` adds one",
		Changes: "NAME", Example: "DB_PASSWORD: acme-dev/db-password"}}
}

func (Secrets) Apply(in *Input, out *Effect) error {
	items := in.Section("secrets")
	if len(items) == 0 {
		return nil
	}
	store, err := in.World.Secrets()
	if err != nil {
		return err
	}
	for _, setting := range items {
		v, err := store.Get(setting.Value)
		if errors.Is(err, secret.ErrNotFound) {
			msg := fmt.Sprintf("secrets.%s: %s has no item %q", setting.Key, store.Where(), in.Shown("secrets."+setting.Key))
			if owner := in.SecretContexts["secrets."+setting.Key]; owner != "" {
				msg += fmt.Sprintf(". Add it with `coswitch secret set %s --context %s`", setting.Key, terminal.Quote(owner))
			}
			return errors.New(msg)
		}
		if err != nil {
			return fmt.Errorf("secrets.%s: %w", setting.Key, err)
		}
		out.SetSecret(setting.Key, v, "secrets."+setting.Key)
		out.Note("secrets."+setting.Key, store.Where()+" item "+in.Shown("secrets."+setting.Key))
	}
	return nil
}

// Git sets the identity git uses in this terminal, through variables git reads before any config
// file. `git config --global` is never run.
type Git struct{}

func (Git) Name() string  { return "git" }
func (Git) About() string { return "The identity git commits with" }
func (Git) Keys() []Key {
	return []Key{
		{Name: "name", Help: "author and committer name", Changes: "GIT_AUTHOR_NAME, GIT_COMMITTER_NAME", Example: "Ada Lovelace"},
		{Name: "email", Help: "author and committer email", Changes: "GIT_AUTHOR_EMAIL, GIT_COMMITTER_EMAIL", Example: "ada@work.example"},
		{Name: "signing_key", Help: "key to sign commits with (user.signingkey)", Changes: "GIT_CONFIG_COUNT, GIT_CONFIG_KEY_0, GIT_CONFIG_VALUE_0", Example: "~/.ssh/id_work.pub"},
	}
}

func (Git) Apply(in *Input, out *Effect) error {
	if v := in.Get("git", "name"); v != "" {
		out.Set("GIT_AUTHOR_NAME", v, "git.name")
		out.Set("GIT_COMMITTER_NAME", v, "git.name")
	}
	if v := in.Get("git", "email"); v != "" {
		out.Set("GIT_AUTHOR_EMAIL", v, "git.email")
		out.Set("GIT_COMMITTER_EMAIL", v, "git.email")
	}
	if v := in.Get("git", "signing_key"); v != "" {
		out.Set("GIT_CONFIG_COUNT", "1", "git.signing_key")
		out.Set("GIT_CONFIG_KEY_0", "user.signingkey", "git.signing_key")
		out.Set("GIT_CONFIG_VALUE_0", expandHome(v, in.World.Home), "git.signing_key")
	}
	return nil
}

// Docker chooses the Docker context for this terminal. `docker context use` is never run.
type Docker struct{}

func (Docker) Name() string  { return "docker" }
func (Docker) About() string { return "The Docker engine docker talks to" }
func (Docker) Keys() []Key {
	return []Key{{Name: "context", Help: "Docker context (see `docker context ls`)", Changes: "DOCKER_CONTEXT", Example: "colima"}}
}

func (Docker) Apply(in *Input, out *Effect) error {
	if v := in.Get("docker", "context"); v != "" {
		out.Set("DOCKER_CONTEXT", v, "docker.context")
	}
	return nil
}

func (Docker) Choices(in *Input, key string) ([]Choice, error) {
	b, err := exec.Command("docker", "context", "ls", "--format", "{{.Name}}").Output()
	if err != nil {
		return nil, fmt.Errorf("could not list the Docker contexts; `docker context ls` shows why")
	}
	return lines(b), nil
}
