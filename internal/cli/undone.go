package cli

import (
	"cmp"
	"os"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// back and off print the list use prints: a line a lane, what it is and what it was, the folder among
// them. What no lane accounts for keeps a line of its own.

// undoList is that list for going to plan to, made before anything changes so that it says what each
// lane was. It has no lanes when they cannot be told, as with a config that no longer reads: the
// changes are then told one variable at a time.
func (a *app) undoList(to *plan) *hereReport {
	r := &hereReport{undone: true}
	// A terminal switched by a coswitch that did not keep the setting behind each variable gets the
	// variables: a line could not say which of them it speaks for.
	if to == nil || a.state.Frame.Empty() || a.state.By == nil {
		return r
	}
	d := &hereData{a: a, quiet: true}
	if d.Terminal().Problem != "" {
		return r
	}
	t := ui.HereTerminal{}
	d.bringPlan(&t, to)
	r.production, r.lanes, r.had = t.Production, t.Lanes, d.Terminal().Lanes
	for _, part := range a.parts() {
		part.switched(to, r.lanes)
	}
	for i := range r.lanes {
		r.lanes[i].Value, r.lanes[i].Was = a.shortValue(r.lanes[i].Value), a.shortValue(r.lanes[i].Was)
	}
	return r
}

// printUndone prints the list once it is known what changed. behind is the setting behind each variable
// that was or now is coswitch's.
func (a *app) printUndone(r *hereReport, p *plan, changes []terminal.Change, behind map[string]string, files []fileChange) {
	// Whether anything moved is for the changes to say, not the lines: one that only appears has no "was".
	r.nothing = !hasVisible(changes) && len(files) == 0 && p.cd == nil
	named := len(r.lanes) > 0
	var rest []terminal.Change
	var unset []string
	for _, c := range changes {
		switch {
		case c.Internal || named && a.saidByLane(r, p, c, behind[c.Name]):
		case named && c.New == nil && c.From != "": // unset because of what the context sets
			unset = append(unset, c.Name)
		default:
			rest = append(rest, c)
		}
	}
	if named { // what a lane's tool is given to read is that lane's business, as in use's list
		files = slices.DeleteFunc(slices.Clone(files), func(f fileChange) bool { return !f.removed })
	}
	a.undoneFolder(r, p)
	r.rows = a.wrapRows(a.changeRows(p, rest, files))
	r.stays = p.folderNote

	notes := append(missing(p, changes), p.effect.Conflicts...)
	if len(unset) > 0 {
		notes = append(notes, "unset "+strings.Join(unset, ", "))
	}
	a.dropUnmoved(r, p, changes, behind)
	a.markHidden(r.lanes, changes, behind)
	a.printReport(r, notes)
}

// saidByLane says whether a line of the list tells change c, whose variable setting key is behind, and
// completes that line from the change. A secret reads as dots in both columns: two secrets look alike,
// so a lane does not see one replace the other.
func (a *app) saidByLane(r *hereReport, p *plan, c terminal.Change, key string) bool {
	if c.Name == "PATH" { // a repeat of the same directories in another order is told as it was
		return len(c.Added)+len(c.Removed) > 0
	}
	// Where kubectl reads from again is not a lane, though a lane's setting chose it.
	if _, restored := a.kubeRestore(p, c); restored || c.Name == "KUBECONFIG" && p.kubeIs != "" {
		return false
	}
	if key == "" {
		return false
	}
	plugin, _, _ := strings.Cut(key, ".")
	if _, plain := a.part(plugin).(plainPart); !plain { // its lanes speak for all its settings
		return slices.ContainsFunc(r.lanes, func(l ui.HereLane) bool { return strings.HasPrefix(l.Key, plugin+".") })
	}
	// A secret, or as much of an address as may be shown.
	hidden := func(v *string) string {
		if v == nil {
			return "not set"
		}
		return a.said(c.Name, *v, true)
	}
	i := slices.IndexFunc(r.lanes, func(l ui.HereLane) bool { return l.Key == key })
	secret := sensitiveVar(c.Name, c.Secret)
	if i < 0 {
		had := slices.IndexFunc(r.had, func(l ui.HereLane) bool { return l.Key == key })
		if had < 0 || !secret {
			return false
		}
		r.lanes = append(r.lanes, ui.HereLane{Key: key, Label: r.had[had].Label})
		i = len(r.lanes) - 1
	}
	l := &r.lanes[i]
	switch {
	// What the terminal had stays dots where it may be the secret, though the config's line would draw it.
	case secret && (l.Was == "" || l.Was == mask || l.Was != "not set" && c.Old != nil && mayBeSecret(c.Name, *c.Old)):
		l.Value = hidden(c.New)
		if c.Old != nil { // one that only now appears says no "was", like any new line
			l.Was = beside(hidden(c.Old), l.Value)
		}
	case !secret && l.Was != mask && l.Value != mask:
		if old, told := a.terminalHad(key, c); told {
			whole := a.shortValue(old)
			if whole == cmp.Or(l.Whole, l.Value) {
				l.Was = ""
			} else {
				l.Was = beside(plugins.HidePasswords(c.Name, whole), l.Value)
			}
		}
	}
	// A plugin of the person's and a secret are not asked what they would have, so a value that was
	// there before coswitch is read from what comes back.
	if _, theirs := a.reg.Get(plugin).(*plugins.External); (theirs || plugin == "secrets") && l.Value == "" && c.New != nil && !secret {
		whole := a.shortValue(*c.New)
		l.Value = plugins.HidePasswords(c.Name, whole)
		l.Whole = partly(l.Value, whole)
	}
	return true
}

// terminalHad is what the terminal had for the setting behind change c, "" for nothing: as its plugin
// reads it, or the variable itself. The config the line was read from may have been edited since the
// switch. told is false where the terminal cannot say, and only the config can.
func (a *app) terminalHad(key string, c terminal.Change) (old string, told bool) {
	plugin, name, _ := strings.Cut(key, ".")
	if reader, ok := a.reg.Get(plugin).(plugins.Reader); ok {
		return reader.Now(a.lookup, name), true
	}
	if key != "env."+c.Name {
		return "", false
	}
	if c.Old != nil {
		old = *c.Old
	}
	return old, true
}

// dropUnmoved takes the "was" from a line the terminal can speak for when nothing behind it changed,
// and the line itself when the plan does not set it either: only an edit of the config put it there.
func (a *app) dropUnmoved(r *hereReport, p *plan, changes []terminal.Change, behind map[string]string) {
	moved := map[string]bool{}
	for _, c := range changes {
		moved[behind[c.Name]] = true
	}
	kept := r.lanes[:0]
	for _, l := range r.lanes {
		plugin, _, _ := strings.Cut(l.Key, ".")
		if _, reads := a.reg.Get(plugin).(plugins.Reader); (reads || plugin == "env") && !moved[l.Key] {
			if _, set := p.settings[l.Key]; !set {
				continue
			}
			l.Was = ""
		}
		kept = append(kept, l)
	}
	r.lanes = kept
}

// undoneFolder makes the folder's line say what happened to the terminal. Where it stayed somewhere
// else, the line that says so takes its place.
func (a *app) undoneFolder(r *hereReport, p *plan) {
	r.lanes = slices.DeleteFunc(r.lanes, func(l ui.HereLane) bool { return l.Key == "" && l.Label == "folder" })
	l := ui.HereLane{Label: "folder"}
	switch {
	case p.cd != nil:
		l.Value, l.Was = a.short(p.cd.to), a.short(p.cd.was)
	case p.folderNote == "" && p.context != nil && p.context.Folder != "":
		if wd, err := os.Getwd(); err != nil || !within(wd, a.folderPath(p.context.Folder)) {
			return
		}
		l.Value = p.context.Folder
	default:
		return
	}
	r.lanes = append(r.lanes, l)
}

// wrapRows breaks rows at their spaces to the terminal's width: a line that is too wide would be cut in
// the middle of a word. A word too long to be indented moves left, so that it stays whole.
func (a *app) wrapRows(rows [][2]string) [][2]string {
	if a.width <= 4 {
		return rows
	}
	for i := range rows {
		if visible(rows[i][0]) <= a.width-4 {
			continue
		}
		lines := wrapSpaces(rows[i][0], a.width-4)
		for j := 1; j < len(lines); j++ {
			lines[j] = strings.Repeat(" ", max(0, min(4, a.width-visible(lines[j])))) + lines[j]
		}
		rows[i][0] = strings.Join(lines, "\n")
	}
	return rows
}
