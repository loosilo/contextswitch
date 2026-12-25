package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// plan is what a frame means: its settings and the effect the plugins say it has.
type plan struct {
	frame    terminal.Frame
	context  *config.Context // nil without a context
	saved    config.Settings // the context's settings, as written
	raw      config.Settings // with this terminal's changes on top
	settings config.Settings // with ${...} filled in
	effect   plugins.Effect
	input    *plugins.Input
	resolve  func(string) (string, error)
	cd       *folderMove // set by a switch that enters the context's folder
}

// folderMove is the terminal going into a context's folder.
type folderMove struct{ to, was, of string }

// terminalID names this terminal's own files.
func terminalID() string {
	if pid := os.Getenv("COSWITCH_PID"); pid != "" {
		return pid
	}
	return strconv.Itoa(os.Getppid())
}

// planHere works out a frame's effect on this terminal.
func (a *app) planHere(f terminal.Frame) (*plan, error) {
	return a.plan(f, a.state.BaseLookup(a.lookup), terminalID())
}

// planQuiet is planHere for saying what the terminal has: it runs no plugin of the person's and reads
// no secret, either of which may ask for something.
func (a *app) planQuiet(f terminal.Frame) (*plan, error) {
	return a.plan(f, a.state.BaseLookup(a.lookup), terminalID(), true)
}

// plan works out a frame's effect, from the terminal as it was before coswitch.
func (a *app) plan(f terminal.Frame, base func(string) (string, bool), id string, quiet ...bool) (*plan, error) {
	if err := a.load(); err != nil {
		return nil, err
	}
	p := &plan{frame: f, saved: config.Settings{}, resolve: a.reg.Resolve}
	if f.Context != "" {
		ctx, s, err := a.cfg.Resolve(f.Context)
		if err != nil {
			return nil, fmt.Errorf("%v (`coswitch list` shows the contexts)", err)
		}
		p.context, p.saved = ctx, s
	}
	p.raw = f.SettingsWithOverrides(p.saved)
	s, err := config.Expand(p.raw, f.Context, a.reg.Resolve, base)
	if err != nil {
		return nil, inContext(f.Context, a.expandError(f, err))
	}
	p.settings = s
	p.input = &plugins.Input{ContextName: f.Context, SecretContexts: a.secretOwners(f.Context, s), Settings: s, Terminal: id, Base: base, World: a.world}
	p.input.Secret, p.input.Now = p.sensitive, a.inputNow(base)
	p.input.Owner = func(key string) string { return a.owner(f, key) }
	p.input.AWSProfileBackup = a.awsProfileBackupSession
	for _, pl := range a.reg.List {
		if len(quiet) > 0 && quiet[0] {
			if _, theirs := pl.(*plugins.External); theirs || pl.Name() == "secrets" {
				continue
			}
		}
		if err := pl.Apply(p.input, &p.effect); err != nil {
			return nil, inContext(f.Context, a.scrub(p, err))
		}
	}
	if context, _, managed := p.plannedKube(); managed && context == "" {
		owned := (plugins.Kubernetes{}).Kubeconfig(p.input)
		for _, v := range p.effect.Vars {
			unsafe := false
			switch v.Name {
			case "KUBECONFIG":
				unsafe = v.Value == nil || *v.Value != owned
			case "KUBERNETES_MASTER", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT":
				unsafe = v.Value != nil && *v.Value != ""
			}
			if unsafe {
				repair := "leave it out of what you type"
				if owner := a.owner(f, v.From); owner != "" {
					repair = "remove it with `coswitch edit " + shellWord(owner) + "`"
				}
				return nil, inContext(f.Context, fmt.Errorf("kubectl is none here, so %s must go: it could select a cluster\n%s", v.From, repair))
			}
		}
	}
	return p, nil
}

// inputNow is the settings this terminal has, so that a plugin can say what changes without showing a
// secret one.
func (a *app) inputNow(base func(string) (string, bool)) *plugins.Input {
	raw := a.rawSettings(a.state.Frame)
	settings, err := config.Expand(raw, a.state.Context, a.reg.Resolve, base)
	if err != nil {
		settings = raw // the terminal keeps what it had when the config was changed since
	}
	return &plugins.Input{Settings: settings, Secret: func(key string) bool { return a.sensitive(raw, key) }}
}

func (a *app) secretOwners(context string, settings config.Settings) map[string]string {
	owners := map[string]string{}
	for key, item := range settings {
		if !strings.HasPrefix(key, "secrets.") {
			continue
		}
		for name := context; name != ""; name = a.cfg.Contexts[name].Extends {
			if value, ok := a.cfg.Contexts[name].Settings[key]; ok && value == item {
				owners[key] = name
				break
			}
		}
	}
	return owners
}

// folderMove is where the context's folder takes this terminal, nil when it has none or the terminal
// is in it already.
func (a *app) folderMove(p *plan) (*folderMove, error) {
	if p.context == nil || p.context.Folder == "" {
		return nil, nil
	}
	dir := p.context.Folder
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		dir = filepath.Join(a.home, rest)
	} else if dir == "~" {
		dir = a.home
	}
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("%s: folder %s must be an absolute path or start with ~/\n`coswitch edit %s` changes it", p.context.Name, p.context.Folder, shellWord(p.context.Name))
	}
	to, err := os.Stat(dir)
	if err != nil || !to.IsDir() {
		return nil, fmt.Errorf("%s: folder %s is not a directory\ncreate it, or change it with `coswitch edit %s`", p.context.Name, p.context.Folder, shellWord(p.context.Name))
	}
	was, err := os.Getwd()
	if err != nil {
		return &folderMove{to: dir, of: p.frame.Context}, nil
	}
	if within(was, dir) {
		return nil, nil
	}
	return &folderMove{to: dir, was: was, of: p.frame.Context}, nil
}

// within says whether dir is folder or lies under it, following symlinks (macOS's /var is
// /private/var).
func within(dir, folder string) bool {
	d, err1 := filepath.EvalSymlinks(dir)
	f, err2 := filepath.EvalSymlinks(folder)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(f, d)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// signIn runs the sign-ins a plan needs, saying each first.
func (a *app) signIn(logins []plugins.Login) error {
	for _, l := range logins {
		fmt.Fprintln(a.stderr, l.About)
		if err := l.Run(); err != nil {
			fmt.Fprintf(a.stderr, "coswitch: %v; sign-in needed, this terminal is unchanged\n", err)
			return exitError(4)
		}
	}
	return nil
}

// owner is the context whose file entry holds key's value for frame f, following extends; "" when the
// value was typed for this terminal and is saved nowhere.
func (a *app) owner(f terminal.Frame, key string) string {
	context := f.Context
	if _, here := f.Set[key]; here {
		kind, from := f.LaneSource(terminal.LaneOfSetting(key))
		if kind != "other" {
			return ""
		}
		context = from
	}
	for seen := map[string]bool{}; context != "" && !seen[context]; {
		seen[context] = true
		c := a.cfg.Contexts[context]
		if c == nil {
			break
		}
		if _, ok := c.Settings[key]; ok {
			return context
		}
		context = c.Extends
	}
	return ""
}

func inContext(context string, err error) error {
	if context == "" {
		return err
	}
	return fmt.Errorf("%s: %w", context, err)
}

// vars are the variables a plan sets. Sensitive ones are masked when shown and hashed in the
// terminal's state.
func (p *plan) vars() []terminal.Var {
	var out []terminal.Var
	for _, v := range p.effect.Vars {
		secret := sensitiveVar(v.Name, v.Secret) || p.sensitive(v.From)
		out = append(out, terminal.Var{Name: v.Name, Value: v.Value, Secret: secret, From: v.From})
	}
	return out
}

// dirs are the directories a plan puts first on PATH. One a sensitive setting gave is masked too.
func (p *plan) dirs() []terminal.Dir {
	var out []terminal.Dir
	for _, d := range p.effect.Path {
		out = append(out, terminal.Dir{Path: d.Path, Secret: p.sensitive(d.From)})
	}
	return out
}

func dirPaths(e plugins.Effect) []string {
	var out []string
	for _, d := range e.Path {
		out = append(out, d.Path)
	}
	return out
}

// parseAssignments reads key=value arguments into full setting names.
func (a *app) parseAssignments(args []string) (config.Settings, []string, error) {
	out := config.Settings{}
	var order []string
	for _, arg := range args {
		k, v, ok := strings.Cut(arg, "=")
		if !ok {
			return nil, nil, fmt.Errorf("%q is not key=value; `coswitch set` lists the settings", arg)
		}
		full, err := a.reg.Resolve(strings.TrimSpace(k))
		if err != nil {
			return nil, nil, fmt.Errorf("%w\n`coswitch set` lists the settings", err)
		}
		if _, dup := out[full]; !dup {
			order = append(order, full)
		}
		out[full] = v
	}
	return out, order, nil
}

// plannedKube includes an owned empty config: it deliberately blocks shared-file fallback.
func (p *plan) plannedKube() (context, namespace string, ok bool) {
	file := (plugins.Kubernetes{}).Kubeconfig(p.input)
	for _, f := range p.effect.Files {
		if f.Path == file {
			if context, namespace, ok = kube.CurrentOf(f.Data); ok {
				if context != "" && namespace == "" {
					namespace = "default"
				}
				return context, namespace, true
			}
		}
	}
	return "", "", false
}
