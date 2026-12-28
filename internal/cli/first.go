// The way to a first context: what doctor, edit and the "no contexts yet" messages say depends on
// what this machine already has.
package cli

import (
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/kube"
)

// kubeContexts is the kube contexts of this terminal's own kubeconfigs, without coswitch's.
func (a *app) kubeContexts() kube.Files {
	lookup := a.lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if a.state != nil {
		lookup = a.state.BaseLookup(lookup)
	}
	kubeconfig, _ := lookup("KUBECONFIG")
	return kube.Read(kube.Shared(kubeconfig, a.home))
}

// firstContextHint is how this person can get a first context. discover needs an [sso-session].
func (a *app) firstContextHint() string {
	hint := "run `coswitch new` in a folder you work in, or run `coswitch edit`"
	if cfg, err := aws.Load(a.home); err == nil && len(cfg.Sessions) > 0 {
		hint += "\n`coswitch discover` makes one for each of your AWS SSO roles"
	}
	return hint
}

// everyKey follows the starting config's example.
const everyKey = "  # Every key a context can set:\n"

// starterExample is a first context made of what this machine has, commented out. Removing "# "
// from its lines makes a context that works.
func (a *app) starterExample() string {
	context := yaml.Node{Kind: yaml.MappingNode}
	add := func(key, value string) {
		value = strings.ReplaceAll(value, "${", "$${") // a name is not a reference
		context.Content = append(context.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &yaml.Node{Kind: yaml.ScalarNode, Value: value})
	}
	add("APP_ENV", "dev")
	from := "."
	for _, pl := range a.reg.List {
		if value := a.part(pl.Name()).example(); value != "" {
			add(pl.Name(), value)
			from = ", with what this machine has."
		}
	}
	b, err := yaml.Marshal(map[string]*yaml.Node{"my-context": &context})
	if err != nil {
		return ""
	}
	var out strings.Builder
	out.WriteString("  # A first context" + from + "\n" +
		"  # Remove the \"# \" before my-context and each line of it, then save.\n  #\n")
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		text := strings.TrimLeft(line, " ") // yaml indents by four; the file uses two
		out.WriteString("  # " + strings.Repeat(" ", (len(line)-len(text))/2) + text + "\n")
	}
	out.WriteString("  #\n")
	return out.String()
}
