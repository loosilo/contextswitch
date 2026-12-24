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
	"github.com/loosilo/contextswitch/internal/ui"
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
	p.input = &plugins.Input{ContextName: f.Context, SecretContexts: a.secretOwners(f.Context, s), Settings: s, Terminal: id, Base: base, World: a.world}
	p.input.Owner = func(key string) string { return a.owner(f, key) }
	for _, pl := range a.reg.List {
		if len(quiet) > 0 && quiet[0] {
			if _, theirs := pl.(*plugins.External); theirs || pl.Name() == "secrets" {
				continue
			}
		}
		if err := pl.Apply(p.input, &p.effect); err != nil {
			return nil, inContext(f.Context, err)
		}
	}
	if context, _, managed := a.plannedKube(p); managed && context == "" {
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
	push   bool        // keep the old frame for `coswitch back`
	header []string    // printed before the changes
	footer []string    // printed after them
	quiet  bool        // say nothing when no variable or file changed
	enter  bool        // go into the context's folder, when it has one and the terminal is not in it
	report *hereReport // what Here prints instead of the header and the variable lines
	title  string      // make that report from the switch's own plan, under this title
	listed []string    // for it: footer lines that go with the list only
	again  []string    // for it: what a repeat switch set right
	repair bool        // for it: tell the files a repeat switch rewrites
}

// switchTo moves this terminal to frame f and prints what changed.
func (a *app) switchTo(command string, f terminal.Frame, o switchOpts) error {
	code := shellCode()
	if code == nil {
		return a.needShell()
	}
	p, err := a.planHere(f)
	if err != nil {
		return err
	}
	if o.enter {
		if p.cd, err = a.folderMove(p); err != nil {
			first, repair, _ := strings.Cut(err.Error(), "\n")
			return fmt.Errorf("%s; this terminal is unchanged\n%s", first, repair)
		}
	}
	// The list is made from this same plan, before anything changes: it then says what each lane was.
	if o.report == nil && o.title != "" {
		d := &hereData{a: a, quiet: true}
		t := ui.HereTerminal{}
		d.bringPlan(&t, p)
		o.report = &hereReport{title: o.title, production: t.Production, lanes: t.Lanes}
		o.footer = append(o.listed, o.footer...)
	}
	if o.report != nil {
		o.report.repair, o.report.again = o.repair, o.again
	}
	if p.context != nil && p.context.Expires > 0 && f.Expires == 0 {
		p.frame.Expires = time.Now().Add(p.context.Expires).Unix()
	}
	p.frame.Guarded = p.context != nil && p.context.Confirm || len(a.guardingLanes(p.frame)) > 0
	if p.frame.At == 0 {
		p.frame.At = time.Now().Unix()
	}
	if err := a.signIn(p.effect.Logins); err != nil {
		return fmt.Errorf("%w; this terminal is unchanged", err)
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

	if o.report != nil {
		// The list was made before any sign-in: say how long the sign-in the terminal has now lasts.
		for i, l := range o.report.lanes {
			if l.Label == "AWS" {
				o.report.lanes[i].Note = a.signedIn(p.settings["aws.profile"])
			}
		}
		notes := p.effect.Conflicts
		notes = notes[:len(notes):len(notes)]
		if gone := droppedCredentials(changes); len(gone) > 0 {
			notes = append(notes, "unset "+strings.Join(gone, ", "))
		}
		if len(o.report.again) > 0 {
			notes = append(notes, "set again: "+strings.Join(o.report.again, ", "))
		}
		if o.report.repair {
			for _, c := range files {
				if !c.removed && !c.created {
					notes = append(notes, a.short(c.Path)+": "+c.About)
				}
			}
		}
		a.printReport(o.report, notes)
	} else {
		for _, h := range o.header {
			fmt.Fprintln(a.stderr, h)
		}
		if !o.quiet || len(files) > 0 || hasVisible(changes) || p.cd != nil {
			a.printChanges(p, changes, files)
		}
	}
	for _, f := range o.footer {
		fmt.Fprintln(a.stderr, f)
	}
	shell := terminal.Code(changes)
	if p.cd != nil {
		shell += "cd " + terminal.Quote(p.cd.to) + "\n"
	}
	_, err = code.WriteString(shell)
	return err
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
		kind, from := laneSource(f, laneOf(key))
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
