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

// planHere works out a frame's effect on this terminal.
func (a *app) planHere(f terminal.Frame) (*plan, error) {
	return a.plan(f, a.state.BaseLookup(a.lookup), terminalID())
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
	p.input = &plugins.Input{SecretContexts: a.secretOwners(f.Context, s), Settings: s, Terminal: id, Base: base, World: a.world}
	for _, pl := range a.reg.List {
		if err := pl.Apply(p.input, &p.effect); err != nil {
			return nil, inContext(f.Context, err)
		}
	}
	return p, nil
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
	p, err := a.planHere(f)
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
	if err := a.signIn(p.effect.Logins); err != nil {
		return fmt.Errorf("%v; this terminal is unchanged", err)
	}
	files := a.fileChanges(terminalID(), p.effect.Files)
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

// signIn runs the sign-ins a plan needs, saying each first.
func (a *app) signIn(logins []plugins.Login) error {
	for _, l := range logins {
		fmt.Fprintln(a.stderr, l.About)
		if err := l.Run(); err != nil {
			return err
		}
	}
	return nil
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
	About            string
	created, removed bool
}

// fileChanges is what a plan does to the files of terminal id: the files it writes, and the ones
// kept for the terminal (plugins.Input.TerminalFile) that nothing needs any more. `show` prints it;
// `use` and the others apply it.
func (a *app) fileChanges(id string, want []plugins.File) []fileChange {
	var out []fileChange
	wanted := map[string]bool{}
	for _, f := range want {
		wanted[f.Path] = true
		old, err := os.ReadFile(f.Path)
		if bytes.Equal(old, f.Data) || (err == nil && f.Same != nil && f.Same(old)) {
			continue
		}
		c := fileChange{File: f, created: os.IsNotExist(err)}
		if f.Describe != nil {
			c.About = f.Describe(old)
		}
		out = append(out, c)
	}
	for _, k := range keptFiles(a.world.StateDir) {
		if k.terminal == id && !wanted[k.path] {
			out = append(out, fileChange{File: plugins.File{Path: k.path}, removed: true})
		}
	}
	return out
}

// keptFile is a file kept for one terminal: StateDir/<dir>/<terminal>.<ext>.
type keptFile struct{ path, terminal string }

// keptFiles lists the files kept for terminals, in name order. It reads the directories rather than
// matching a pattern, so a state directory with * or [ in its path is taken as it is.
func keptFiles(stateDir string) []keptFile {
	var out []keptFile
	dirs, _ := os.ReadDir(stateDir)
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(stateDir, d.Name()))
		for _, f := range files {
			if ext := filepath.Ext(f.Name()); ext != "" && !f.IsDir() {
				out = append(out, keptFile{filepath.Join(stateDir, d.Name(), f.Name()), strings.TrimSuffix(f.Name(), ext)})
			}
		}
	}
	return out
}

// applyFiles writes the new files, then removes the old ones.
func (a *app) applyFiles(changes []fileChange) error {
	removeClosedTerminals(a.world.StateDir)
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

// removeClosedTerminals deletes the files kept for terminals whose shell has exited. A file is named
// after its shell's process ID.
func removeClosedTerminals(stateDir string) {
	for _, k := range keptFiles(stateDir) {
		pid, err := strconv.Atoi(k.terminal)
		if err == nil && syscall.Kill(pid, 0) == syscall.ESRCH {
			os.Remove(k.path)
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
