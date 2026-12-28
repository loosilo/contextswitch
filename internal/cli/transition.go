package cli

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// switchOpts says how switchTo reports and records a change.
type switchOpts struct {
	push    bool        // keep the old frame for `coswitch back`
	header  []string    // printed before the changes
	footer  []string    // printed after them
	quiet   bool        // say nothing when no variable or file changed
	enter   bool        // check the context's folder and go into it if needed
	stay    bool        // hold runs the original line from where it was typed
	undo    bool        // this is `coswitch back`: drop the terminal's frame for the one before it
	expired bool        // an automatic undo leaves the directory alone
	report  *hereReport // what Here prints instead of the header and the variable lines
	title   string      // make that report from the switch's own plan, under this title
	listed  []string    // for it: footer lines that go with the list only
	again   []string    // for it: what a repeat switch set right
	repair  bool        // for it: tell the files a repeat switch rewrites
	warn    bool        // of use and back: say last what is another context's in the terminal
}

func writeShellChanges(code *os.File, changes []terminal.Change, move *folderMove) error {
	shell := terminal.Code(changes)
	if move != nil {
		shell += "cd " + terminal.Quote(move.to) + "\n"
	}
	_, err := code.WriteString(shell)
	return err
}

// switchTo moves this terminal to frame f and prints what changed.
func (a *app) switchTo(f terminal.Frame, o switchOpts) error {
	code := shellCode()
	if code == nil {
		return a.needShell()
	}
	p, err := a.planHere(f)
	a.sayNameNotes(f, err != nil)
	if err != nil {
		return err
	}
	if o.enter {
		if p.cd, err = a.folderMove(p); err != nil {
			first, repair, _ := strings.Cut(err.Error(), "\n")
			return fmt.Errorf("%s; this terminal is unchanged\n%s", first, repair)
		}
		if o.stay {
			p.cd = nil
		}
	}
	var undone *hereReport
	if o.undo {
		if moved := a.state.Frame.Moved; moved != nil || a.state.Context != f.Context {
			p.cd, p.folderNote, p.folderWhy = a.folderBack(moved, p.context, o.expired)
		}
		undone = a.undoList(p)
		undone.title = strings.Join(o.header, "\n")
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
	p.kubeIs = a.kubeAgain(p, files)
	applied := a.applyFiles(files)
	if !switched(applied) {
		return fmt.Errorf("%v; this terminal is unchanged", applied)
	}
	files = made(files, applied) // a file left behind is told at the end, never as removed
	switch {
	case o.undo: // the frame returned to keeps its own move
	case p.cd != nil && p.cd.was != "":
		o.push = true // so a reset that only changed folder can be undone too
		p.frame.Moved = &terminal.Move{From: p.cd.was, To: p.cd.to}
	case o.push:
		p.frame.Moved = nil
	default:
		p.frame.Moved = a.state.Frame.Moved
	}
	if p.cd != nil && p.cd.was != "" {
		a.moved(p.cd.was, p.cd.to, o.undo)
	}
	a.recordSettings(p)
	behind := map[string]string{}
	maps.Copy(behind, a.state.By)
	maps.Copy(behind, terminal.Behind(p.vars()))
	switch {
	case o.undo:
		a.state.Pop()
		a.state.Frame = p.frame
	case o.push:
		a.state.Push(p.frame)
	default:
		a.state.Frame = p.frame
	}
	changes := a.state.Apply(p.vars(), p.dirs(), a.lookup)
	var cautions []string
	if !o.undo { // going back is to where they were told on the way in
		cautions = a.cautions(p)
	}
	var left, whose string
	if o.warn {
		after := func(name string) (string, bool) {
			for _, c := range changes {
				if c.Name == name {
					if c.New == nil {
						return "", false
					}
					return *c.New, true
				}
			}
			return a.lookup(name)
		}
		left = a.leftoverLine(a.leftovers(p, after), p.frame.Context, 4)
		whose = a.elsewhere(endsIn(p), p.frame.Context)
		if whose != "" && !p.folderWhy {
			p.folderNote = "" // the warning says where the terminal stays, and whose that is
		}
	}

	if undone != nil {
		a.printUndone(undone, p, changes, behind, files)
	} else if o.report != nil {
		for _, part := range a.parts() {
			part.switched(p, o.report.lanes)
		}
		notes := append(append(missing(p, changes), cautions...), p.effect.Conflicts...)
		gone := unsetBySettings(changes)
		if len(gone) > 0 {
			notes = append(notes, "unset "+strings.Join(gone, ", "))
		}
		// What was just unset was not set again.
		again := slices.DeleteFunc(slices.Clone(o.report.again), func(name string) bool { return slices.Contains(gone, name) })
		if len(again) > 0 {
			notes = append(notes, "set again: "+strings.Join(again, ", "))
		}
		if o.report.repair {
			for _, c := range files {
				if !c.removed && !c.created {
					notes = append(notes, a.short(c.Path)+": "+c.About)
				}
			}
		}
		a.markReplaced(o.report.lanes, changes)
		a.markHidden(o.report.lanes, changes, behind)
		a.printReport(o.report, notes)
	} else {
		a.printLines(o.header)
		if !o.quiet || len(files) > 0 || hasVisible(changes) || p.cd != nil {
			a.printChanges(p, changes, files)
		}
		a.sayNotes(cautions)
	}
	a.printLines(o.footer)
	a.warn(left)
	a.warn(whose)
	if err := writeShellChanges(code, changes, p.cd); err != nil {
		return err
	}
	return applied
}

// off needs nothing but the terminal's own state: it works with a broken or missing config.
func (a *app) off(header string, expired bool) error {
	code := shellCode()
	if code == nil {
		return a.needShell()
	}
	left := &plan{}
	if a.state.Folder != nil {
		left.cd, left.folderNote, _ = a.folderBack(a.state.Folder, nil, expired)
	}
	// The lanes need the config. Without one, off still works, and names the variables instead.
	bare, err := a.planQuiet(terminal.Frame{})
	if err != nil {
		bare = nil
	}
	undone := a.undoList(bare)
	undone.title = header
	behind := maps.Clone(a.state.By)
	a.state.Frame = terminal.Frame{}
	a.state.Back, a.state.Folder, a.state.Given = nil, nil, nil
	files := a.fileChanges(terminalID(), nil)
	left.kubeIs = a.kubeAgain(&plan{}, files)
	changes := a.state.Apply(nil, nil, a.lookup)
	applied := a.applyFiles(files)
	if !switched(applied) {
		return applied
	}
	a.printUndone(undone, left, changes, behind, made(files, applied))
	if err := writeShellChanges(code, changes, left.cd); err != nil {
		return err
	}
	return applied
}

// unsetBySettings names the variables a switch unset because of what the context sets, like credentials
// that would outrank its profile. No lane shows them.
func unsetBySettings(changes []terminal.Change) []string {
	var out []string
	for _, c := range changes {
		if !c.Internal && c.New == nil && c.From != "" {
			out = append(out, c.Name)
		}
	}
	return out
}

func hasVisible(changes []terminal.Change) bool {
	for _, c := range changes {
		if !c.Internal {
			return true
		}
	}
	return false
}
