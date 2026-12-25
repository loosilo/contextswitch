// The way to a first context: what doctor, edit and the "no contexts yet" messages say depends on
// what this machine already has.
package cli

import (
	"os"
	"slices"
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
	if cfg, err := aws.Load(a.home); err == nil && len(cfg.Sessions) > 0 {
		return "run `coswitch discover`, or run `coswitch edit`"
	}
	return "run `coswitch` and press +, or run `coswitch edit`"
}

// everyKey follows the starting config's example.
const everyKey = "  # Every key a context can set:\n"

// starterExample is a first context made of what this machine has, commented out. Removing "# "
// from its lines makes a context that works.
func (a *app) starterExample() string {
	context := map[string]map[string]string{}
	if cfg, err := aws.Load(a.home); err == nil && len(cfg.Order) > 0 {
		i := slices.IndexFunc(cfg.Order, func(name string) bool { return name != "default" })
		context["aws"] = map[string]string{"profile": cfg.Order[max(i, 0)]}
	}
	if files := a.kubeContexts(); len(files.Order) > 0 {
		name := files.Current
		if _, ok := files.Contexts[name]; !ok {
			name = files.Order[0]
		}
		context["kubernetes"] = map[string]string{"context": name}
	}
	from := ", from what this machine has."
	if len(context) == 0 {
		context["env"] = map[string]string{"APP_ENV": "dev"}
		from = "."
	}
	for _, keys := range context {
		for k, v := range keys {
			keys[k] = strings.ReplaceAll(v, "${", "$${") // a name is not a reference
		}
	}
	b, err := yaml.Marshal(map[string]any{"my-context": context})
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
