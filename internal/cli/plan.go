package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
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
	hide     map[string]bool
}

// terminalID names this terminal's own files.
func terminalID() string {
	if pid := os.Getenv("COSWITCH_PID"); pid != "" {
		return pid
	}
	return strconv.Itoa(os.Getppid())
}

// plan works out a frame's effect, from the terminal as it was before coswitch.
func (a *app) plan(f terminal.Frame, base func(string) (string, bool), id string) (*plan, error) {
	if err := a.load(); err != nil {
		return nil, err
	}
	p := &plan{frame: f, saved: config.Settings{}, raw: config.Settings{}, resolve: a.reg.Resolve}
	if f.Context != "" {
		ctx, s, err := a.cfg.Resolve(f.Context)
		if err != nil {
			return nil, fmt.Errorf("%v (`coswitch list` shows the contexts)", err)
		}
		p.context, p.saved = ctx, s
	}
	for k, v := range p.saved {
		p.raw[k] = v
	}
	for k, v := range f.Set {
		p.raw[k] = v
	}
	s, err := config.Expand(p.raw, f.Context, a.reg.Resolve, base)
	if err != nil {
		return nil, inContext(f.Context, err)
	}
	p.settings = s
	p.input = &plugins.Input{Settings: s, Raw: p.raw, Context: f.Context, Terminal: id, Base: base, World: a.env}
	for _, pl := range a.reg.List {
		if err := pl.Apply(p.input, &p.effect); err != nil {
			return nil, inContext(f.Context, err)
		}
	}
	return p, nil
}

// switchOpts says how switchTo reports and records a change.
type switchOpts struct {
	push   bool     // keep the old frame for `coswitch back`
	header []string // printed before the changes
	footer []string // printed after them
	quiet  bool     // say nothing when no variable or file changed
}

// switchTo moves this terminal to frame f and prints what changed.
func (a *app) switchTo(command string, f terminal.Frame, o switchOpts) error {
	code := shellCode()
	if code == nil {
		return needShell(command)
	}
	p, err := a.plan(f, a.state.BaseLookup(a.lookup), terminalID())
	if err != nil {
		return err
	}
	if p.context != nil && p.context.Expires > 0 && f.Expires == 0 {
		p.frame.Expires = time.Now().Add(p.context.Expires).Unix()
	}
	p.frame.Guarded = p.context != nil && p.context.Confirm
	if p.frame.At == 0 {
		p.frame.At = time.Now().Unix()
	}
	for _, l := range p.effect.Logins {
		fmt.Fprintf(a.stderr, "%s\n", l.About)
		if err := l.Run(); err != nil {
			return fmt.Errorf("%v; this terminal is unchanged", err)
		}
	}
	files := a.fileChanges(p.effect.Files)
	if err := a.applyFiles(files); err != nil {
		return fmt.Errorf("%v; this terminal is unchanged", err)
	}
	if o.push {
		a.state.Push(p.frame)
	} else {
		a.state.Frame = p.frame
	}
	changes := a.state.Apply(p.vars(), dirs(p.effect), a.lookup)

	for _, h := range o.header {
		fmt.Fprintln(a.stderr, h)
	}
	if !o.quiet || len(files) > 0 || hasVisible(changes) {
		a.printChanges(p, changes, files)
	}
	for _, f := range o.footer {
		fmt.Fprintln(a.stderr, f)
	}
	_, err = code.WriteString(terminal.Code(changes))
	return err
}

func inContext(context string, err error) error {
	if context == "" {
		return err
	}
	return fmt.Errorf("%s: %w", context, err)
}

// fileChange is a file coswitch wrote or removed for this terminal.
type fileChange struct {
	plugins.File
	created, removed bool
}

// fileChanges is what a plan does to this terminal's files: the files it writes, and its old
// kubeconfig when nothing needs it any more. `show` prints it; `use` and the others apply it.
func (a *app) fileChanges(want []plugins.File) []fileChange {
	var out []fileChange
	for _, f := range want {
		old, err := os.ReadFile(f.Path)
		if bytes.Equal(old, f.Data) || (err == nil && f.Same != nil && f.Same(old)) {
			continue
		}
		out = append(out, fileChange{File: f, created: os.IsNotExist(err)})
	}
	path := a.terminalKubeconfig()
	for _, f := range want {
		if f.Path == path {
			return out
		}
	}
	if _, err := os.Stat(path); err == nil {
		out = append(out, fileChange{File: plugins.File{Path: path}, removed: true})
	}
	return out
}

func (a *app) terminalKubeconfig() string {
	return filepath.Join(a.env.StateDir, "kube", terminalID()+".yaml")
}

// applyFiles writes the new files, then removes the old ones.
func (a *app) applyFiles(changes []fileChange) error {
	removeClosedTerminals(filepath.Join(a.env.StateDir, "kube"))
	for _, c := range changes {
		if !c.removed {
			if err := safefile.Write(c.Path, c.Data, 0o600); err != nil {
				return fmt.Errorf("could not write %s: %v", a.short(c.Path), err)
			}
		}
	}
	for _, c := range changes {
		if c.removed {
			os.Remove(c.Path)
		}
	}
	return nil
}

// removeClosedTerminals deletes the kubeconfigs of terminals whose shell has exited. A file is named
// after its shell's process ID.
func removeClosedTerminals(dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	for _, f := range files {
		pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".yaml"))
		if err == nil && syscall.Kill(pid, 0) == syscall.ESRCH {
			os.Remove(f)
		}
	}
}

func hasVisible(changes []terminal.Change) bool {
	for _, c := range changes {
		if !c.Internal {
			return true
		}
	}
	return false
}

// vars are the variables a plan sets. Sensitive ones are masked when shown and hashed in the
// terminal's state.
func (p *plan) vars() []terminal.Var {
	var out []terminal.Var
	for _, v := range p.effect.Vars {
		secret := sensitiveVar(v.Name, v.Secret) || p.hidden(v.From)
		out = append(out, terminal.Var{Name: v.Name, Value: v.Value, Secret: secret, From: v.From})
	}
	return out
}

func dirs(e plugins.Effect) []string {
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
			return nil, nil, fmt.Errorf("%q is not key=value; `coswitch set` lists the keys", arg)
		}
		full, err := a.reg.Resolve(strings.TrimSpace(k))
		if err != nil {
			return nil, nil, err
		}
		if _, dup := out[full]; !dup {
			order = append(order, full)
		}
		out[full] = v
	}
	return out, order, nil
}
