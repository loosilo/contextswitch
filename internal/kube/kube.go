// Package kube reads kubeconfig files and writes the small one each terminal gets: it names the
// context and namespace, and goes first in KUBECONFIG. kubectl reads it before the shared files and
// writes `config use-context` and `set-context --namespace` back into it, so those stay in that
// terminal too.
package kube

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type Context struct {
	Name      string
	Cluster   string
	User      string
	Namespace string
	File      string
}

// Files is what a list of kubeconfig files defines, merged as kubectl merges them: the first
// definition of a name wins.
type Files struct {
	Paths    []string
	Contexts map[string]Context
	Order    []string
	Current  string
	Users    map[string]map[string]any
}

type config struct {
	APIVersion     string        `yaml:"apiVersion"`
	Kind           string        `yaml:"kind"`
	CurrentContext string        `yaml:"current-context,omitempty"`
	Clusters       []namedObject `yaml:"clusters,omitempty"`
	Contexts       []namedCtx    `yaml:"contexts,omitempty"`
	Users          []namedObject `yaml:"users,omitempty"`
}

type namedCtx struct {
	Name    string `yaml:"name"`
	Context struct {
		Cluster   string `yaml:"cluster"`
		User      string `yaml:"user"`
		Namespace string `yaml:"namespace,omitempty"`
	} `yaml:"context"`
}

type namedObject struct {
	Name    string         `yaml:"name"`
	Cluster map[string]any `yaml:"cluster,omitempty"`
	User    map[string]any `yaml:"user,omitempty"`
}

// Shared is the kubeconfig files a terminal had before coswitch: its KUBECONFIG, or ~/.kube/config.
func Shared(kubeconfig, home string) []string {
	if kubeconfig == "" {
		return []string{filepath.Join(home, ".kube", "config")}
	}
	var out []string
	for _, p := range filepath.SplitList(kubeconfig) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Read merges the files that exist; the others are skipped, as kubectl skips them.
func Read(paths []string) Files {
	f := Files{Paths: paths, Contexts: map[string]Context{}, Users: map[string]map[string]any{}}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c config
		if yaml.Unmarshal(b, &c) != nil {
			continue
		}
		if f.Current == "" {
			f.Current = c.CurrentContext
		}
		for _, x := range c.Contexts {
			if _, ok := f.Contexts[x.Name]; !ok {
				f.Contexts[x.Name] = Context{x.Name, x.Context.Cluster, x.Context.User, x.Context.Namespace, p}
				f.Order = append(f.Order, x.Name)
			}
		}
		for _, u := range c.Users {
			if _, ok := f.Users[u.Name]; !ok {
				f.Users[u.Name] = u.User
			}
		}
	}
	return f
}

// Terminal is the kubeconfig of one terminal. user, when not nil, replaces the user the context
// signs in as (an EKS cluster signing in with this terminal's AWS role).
func Terminal(c Context, namespace string, user map[string]any) []byte {
	var nc namedCtx
	nc.Name = c.Name
	nc.Context.Cluster, nc.Context.User, nc.Context.Namespace = c.Cluster, c.User, namespace
	out := config{APIVersion: "v1", Kind: "Config", CurrentContext: c.Name, Contexts: []namedCtx{nc}}
	if user != nil {
		out.Users = []namedObject{{Name: c.User, User: user}}
	}
	b, _ := yaml.Marshal(out)
	return append([]byte("# This terminal's kubeconfig, written by coswitch. kubectl changes to the context or\n# namespace land here and stay in this terminal.\n"), b...)
}

// Current reads the context and namespace a terminal's kubeconfig names, if it exists.
func Current(path string) (context, namespace string, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	return CurrentOf(b)
}

// CurrentOf reads the context and namespace a kubeconfig names.
func CurrentOf(b []byte) (context, namespace string, ok bool) {
	var c config
	if yaml.Unmarshal(b, &c) != nil {
		return "", "", false
	}
	for _, x := range c.Contexts {
		if x.Name == c.CurrentContext {
			return c.CurrentContext, x.Context.Namespace, true
		}
	}
	return c.CurrentContext, "", true
}

// SameTerminal says whether two terminal kubeconfigs make kubectl do the same: the same context,
// namespace and sign-in, however kubectl has formatted the file since.
func SameTerminal(a, b []byte) bool {
	ca, na, oka := CurrentOf(a)
	cb, nb, okb := CurrentOf(b)
	return oka && okb && ca == cb && na == nb && signIn(a) == signIn(b)
}

func signIn(b []byte) string {
	var c config
	if yaml.Unmarshal(b, &c) != nil || len(c.Users) == 0 {
		return ""
	}
	return c.Users[0].Name + "|" + Profile(c.Users[0].User)
}

// Using is what kubectl uses with these files: the current context and its namespace ("default"
// when the context names none), merged as kubectl merges them.
func (f Files) Using() (context, namespace string, ok bool) {
	if f.Current == "" {
		return "", "", false
	}
	ns := f.Contexts[f.Current].Namespace
	if ns == "" {
		ns = "default"
	}
	return f.Current, ns, true
}

// EKSUser is the user name discover gives an EKS cluster's sign-in: it carries the account, so a
// terminal can sign in with its own role in that account.
func EKSUser(accountID, region, cluster string) string {
	return "coswitch:eks:" + accountID + ":" + region + ":" + cluster
}

// EKSAccount returns the account of a user named by EKSUser.
func EKSAccount(user string) (string, bool) {
	rest, ok := strings.CutPrefix(user, "coswitch:eks:")
	if !ok {
		return "", false
	}
	account, _, _ := strings.Cut(rest, ":")
	return account, true
}

// Cluster is an EKS cluster for WriteEKS.
type Cluster struct {
	Context, AccountID, Region, Name, Endpoint, CA, Profile string
}

// EKS is the kubeconfig discover writes for the EKS clusters it found.
func EKS(clusters []Cluster) []byte {
	out := config{APIVersion: "v1", Kind: "Config"}
	for _, c := range clusters {
		user := EKSUser(c.AccountID, c.Region, c.Name)
		out.Clusters = append(out.Clusters, namedObject{Name: c.Context, Cluster: map[string]any{
			"server": c.Endpoint, "certificate-authority-data": c.CA}})
		var nc namedCtx
		nc.Name = c.Context
		nc.Context.Cluster, nc.Context.User = c.Context, user
		out.Contexts = append(out.Contexts, nc)
		out.Users = append(out.Users, namedObject{Name: user, User: map[string]any{"exec": map[string]any{
			"apiVersion": "client.authentication.k8s.io/v1beta1",
			"command":    "aws",
			"args":       []any{"eks", "get-token", "--cluster-name", c.Name, "--region", c.Region, "--output", "json"},
			"env":        []any{map[string]any{"name": "AWS_PROFILE", "value": c.Profile}},
		}}})
	}
	b, _ := yaml.Marshal(out)
	return append([]byte("# EKS clusters found by `coswitch discover`, which rewrites this file each time it runs.\n"), b...)
}

// WithProfile returns a copy of an EKS user that signs in with another AWS profile.
func WithProfile(user map[string]any, profile string) map[string]any {
	exec, _ := user["exec"].(map[string]any)
	if exec == nil {
		return nil
	}
	e := map[string]any{}
	for k, v := range exec {
		e[k] = v
	}
	e["env"] = []any{map[string]any{"name": "AWS_PROFILE", "value": profile}}
	return map[string]any{"exec": e}
}

// Profile returns the AWS_PROFILE a user's exec pins.
func Profile(user map[string]any) string {
	exec, _ := user["exec"].(map[string]any)
	envs, _ := exec["env"].([]any)
	for _, e := range envs {
		if m, ok := e.(map[string]any); ok && m["name"] == "AWS_PROFILE" {
			s, _ := m["value"].(string)
			return s
		}
	}
	return ""
}

// ReadEKS reads back the clusters of a file written by EKS.
func ReadEKS(path string) []Cluster {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var c config
	if yaml.Unmarshal(b, &c) != nil {
		return nil
	}
	servers := map[string]map[string]any{}
	for _, cl := range c.Clusters {
		servers[cl.Name] = cl.Cluster
	}
	users := map[string]map[string]any{}
	for _, u := range c.Users {
		users[u.Name] = u.User
	}
	var out []Cluster
	for _, x := range c.Contexts {
		rest, ok := strings.CutPrefix(x.Context.User, "coswitch:eks:")
		parts := strings.SplitN(rest, ":", 3)
		if !ok || len(parts) != 3 {
			continue
		}
		server, _ := servers[x.Context.Cluster]["server"].(string)
		ca, _ := servers[x.Context.Cluster]["certificate-authority-data"].(string)
		out = append(out, Cluster{Context: x.Name, AccountID: parts[0], Region: parts[1], Name: parts[2],
			Endpoint: server, CA: ca, Profile: Profile(users[x.Context.User])})
	}
	return out
}
