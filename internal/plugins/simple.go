package plugins

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// Env sets variables written by hand. Values can use other settings, as in APP_NAMESPACE:
// ${kubernetes.namespace}.
type Env struct{}

func (Env) Name() string  { return "env" }
func (Env) About() string { return "Any environment variable" }
func (Env) Part() Part    { return Part{Name: terminal.Variables, Label: terminal.Variables} }
func (Env) Keys() []Key {
	return []Key{{Name: AnyName, Empty: true, Help: "sets the variable NAME; ${setting} in a value is that setting's value",
		Changes: "NAME", Example: "API_URL: https://dev.example.com"}}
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
	bare := strings.TrimPrefix(name, "env.")
	if namesFolderOrProgram(bare) {
		return false
	}
	n := strings.ToUpper(bare)
	for _, w := range []string{"SECRET", "PASSWORD", "PASSWD", "TOKEN", "API_KEY", "APIKEY", "PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL", "CONNECTION_STRING"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	// Bitwarden's and 1Password's session tokens, and Docker's registry sign-ins, follow no rule.
	if n == "BW_SESSION" || n == "DOCKER_AUTH_CONFIG" || n == "OP_SESSION" || strings.HasPrefix(n, "OP_SESSION_") {
		return true
	}
	words := strings.Split(n, "_")
	switch words[len(words)-1] {
	case "AUTH", "AUTHKEY", "PAT", "SAS":
		return true
	case "KEY":
		// In capitals only: ssh_key and signing_key are settings, and name a file.
		if bare == n && !namesKeyFile(n) {
			return true
		}
	}
	return slices.ContainsFunc(words, func(word string) bool {
		return strings.HasPrefix(word, "PASS") && word != "PASSENGER" || strings.HasSuffix(word, "PASS") && word != "COMPASS" && word != "BYPASS" ||
			strings.HasSuffix(word, "PWD") && word != "OLDPWD"
	})
}

// namesKeyFile says whether a variable ending in _KEY is one whose tool reads a file's path from it.
func namesKeyFile(name string) bool {
	return strings.HasSuffix(name, "_CLIENT_KEY") || strings.HasSuffix(name, "_SSL_KEY") || name == "ETCDCTL_KEY" || name == "NATS_KEY"
}

// namesFolderOrProgram says whether a variable is one that reads like a password's and is none: the shell's
// two folders, and the programs git and ssh run to ask for one. Named exactly: anything else with PWD or
// ASKPASS in it may be.
func namesFolderOrProgram(name string) bool {
	return name == "PWD" || name == "OLDPWD" || name == "GIT_ASKPASS" || name == "SSH_ASKPASS"
}

// NamesNoSecret says whether a variable is known by name to hold a folder, a program or a file.
func NamesNoSecret(name string) bool {
	return namesFolderOrProgram(name) || namesKeyFile(name)
}

// Secrets sets variables from the system keychain. The config only names the item.
type Secrets struct{}

func (Secrets) Name() string { return "secrets" }
func (Secrets) Part() Part   { return Env{}.Part() } // a variable is one whether its value is secret or not
func (Secrets) About() string {
	return "Variables whose values live in the macOS Keychain or Secret Service"
}
func (Secrets) Keys() []Key {
	return []Key{{Name: AnyName, Help: "sets NAME from the keychain item the value names; `coswitch secret set NAME` adds one",
		Changes: "NAME", Example: "DB_PASSWORD: acme-dev/db-password"}}
}

func (Secrets) Apply(in *Input, out *Effect) error {
	for _, setting := range in.Section("secrets") {
		key := "secrets." + setting.Key
		v, err := in.ReadSecret(key, setting.Value)
		if err != nil {
			return err
		}
		out.SetSecret(setting.Key, v, key)
		out.Note(key, in.store.Where()+" item "+in.Shown(key))
	}
	return nil
}

// ReadSecret reads an item once per plan, whether it is first needed by a reference or by export.
func (in *Input) ReadSecret(key, item string) (string, error) {
	if v, ok := in.secrets[key]; ok {
		return v, nil
	}
	if in.store == nil {
		store, err := in.World.Secrets()
		if err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		in.store, in.secrets = store, map[string]string{}
	}
	v, err := in.store.Get(item)
	if errors.Is(err, secret.ErrNotFound) {
		shown := item
		if in.secret(key) {
			shown = Mask
		}
		msg := fmt.Sprintf("%s: %s has no item %q", key, in.store.Where(), shown)
		if in.Owner != nil {
			if owner := in.Owner(key); owner != "" {
				msg += fmt.Sprintf(". Add it with `coswitch secret set %s --context %s`", strings.TrimPrefix(key, "secrets."), terminal.Quote(owner))
			}
		}
		return "", errors.New(msg)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	if strings.ContainsRune(v, 0) {
		return "", fmt.Errorf("%s: the keychain value contains a NUL byte, which an environment variable cannot hold", key)
	}
	in.secrets[key] = v
	return v, nil
}

// Git sets the identity git uses in this terminal, through variables git reads before any config
// file. `git config --global` is never run.
type Git struct{}

func (Git) Name() string  { return "git" }
func (Git) About() string { return "Who git commits as, and the SSH key it pushes with" }
func (Git) Part() Part    { return Part{Name: "git", Label: "git", Main: "email"} }
func (Git) Keys() []Key {
	return []Key{
		{Name: "name", Help: "author and committer name", Changes: "GIT_AUTHOR_NAME, GIT_COMMITTER_NAME", Vars: []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"}, Example: "Ada Lovelace"},
		{Name: "email", Help: "author and committer email", Changes: "GIT_AUTHOR_EMAIL, GIT_COMMITTER_EMAIL", Vars: []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"}, Example: "ada@work.example"},
		{Name: "ssh_key", Label: "git SSH key", Help: "SSH key git connects with, and no other", Changes: "GIT_SSH_COMMAND", Vars: []string{"GIT_SSH_COMMAND"}, Example: "~/.ssh/id_work"},
		{Name: "signing_key", Label: "git signing key", Help: "key to sign commits with (user.signingkey)", Changes: "GIT_CONFIG_COUNT, GIT_CONFIG_KEY_0, GIT_CONFIG_VALUE_0", Vars: []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0"}, Example: "~/.ssh/id_work.pub"},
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
	if v := in.Get("git", "ssh_key"); v != "" {
		key := ExpandHome(v, in.World.Home)
		if !fileExists(key) {
			return fmt.Errorf("git.ssh_key: there is no file %s\n%s", in.Shown("git.ssh_key"), in.repair("git.ssh_key", "`ls ~/.ssh` lists your keys"))
		}
		command, copies, notes := sshCommand(in, key)
		out.Files = append(out.Files, copies...)
		out.Conflicts = append(out.Conflicts, notes...)
		out.Set("GIT_SSH_COMMAND", command, "git.ssh_key")
	}
	if v := in.Get("git", "signing_key"); v != "" {
		out.Set("GIT_CONFIG_COUNT", "1", "git.signing_key")
		out.Set("GIT_CONFIG_KEY_0", "user.signingkey", "git.signing_key")
		out.Set("GIT_CONFIG_VALUE_0", ExpandHome(v, in.World.Home), "git.signing_key")
	}
	return nil
}

func (Git) Now(lookup func(string) (string, bool), key string) string {
	v, _ := lookup(map[string]string{"name": "GIT_AUTHOR_NAME", "email": "GIT_AUTHOR_EMAIL"}[key])
	return v
}

// Docker chooses the Docker context for this terminal. `docker context use` is never run.
type Docker struct{}

func (Docker) Name() string  { return "docker" }
func (Docker) About() string { return "The Docker engine docker talks to" }
func (Docker) Keys() []Key {
	return []Key{{Name: "context", Help: "Docker context (see `docker context ls`)", Changes: "DOCKER_CONTEXT; unsets DOCKER_HOST", Vars: []string{"DOCKER_CONTEXT"}, Example: "colima"}}
}

func (Docker) Outranking(string) []string { return []string{"DOCKER_HOST"} }

func (Docker) Apply(in *Input, out *Effect) error {
	if v := in.Get("docker", "context"); v != "" {
		out.Set("DOCKER_CONTEXT", v, "docker.context")
		unsetOutranking(in, out, []string{"DOCKER_HOST"}, "docker.context")
		noteMissing(Docker{}, in, out, "docker", "context")
	}
	return nil
}

// Missing looks where docker keeps its contexts, each in a folder named by the hash of its name.
func (Docker) Missing(in *Input, _ string) string {
	name := in.Get("docker", "context")
	if name == "" || name == "default" {
		return ""
	}
	dir := in.Settings["env.DOCKER_CONFIG"]
	if dir == "" {
		dir, _ = in.Base("DOCKER_CONFIG")
	}
	if dir == "" {
		dir = filepath.Join(in.World.Home, ".docker")
	}
	if fileExists(filepath.Join(dir, "contexts", "meta", fmt.Sprintf("%x", sha256.Sum256([]byte(name))))) {
		return ""
	}
	return "docker has no context " + in.Shown("docker.context")
}

func (Docker) Now(lookup func(string) (string, bool), _ string) string {
	v, _ := lookup("DOCKER_CONTEXT")
	return v
}

func (Docker) Choices(in *Input, key string) ([]Choice, error) {
	b, err := exec.Command("docker", "context", "ls", "--format", "{{.Name}}").Output()
	if err != nil {
		return nil, fmt.Errorf("could not list the Docker contexts; `docker context ls` shows why")
	}
	return lines(b), nil
}
