package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// here opens Here, the screen of what this terminal points at, and does what the person chose in
// it: switch, put back, make or edit a context, discover.
func (a *app) here(reason string) error {
	if !inShell() { // before the screen opens: choosing a context there could not switch to it
		return a.needShell()
	}
	if err := a.load(); err != nil {
		return err
	}
	for {
		d := &hereData{a: a}
		res, err := ui.Here(d, reason)
		if err != nil {
			return err
		}
		switch res.Action {
		case "use":
			if res.Reason == "" {
				res.Reason = reason
			}
			return a.useAs(res.Context, nil, res.Reason, d.report("Switched to "+res.Context, res.Context))
		case "take":
			if res.Reason == "" {
				res.Reason = reason
			}
			c := ui.HereContext{Name: res.Context}
			return a.takeAs(res.Lane, res.Context, res.Reason, d.reportLane("Took "+res.Lane+" from "+res.Context, res.Lane, c))
		case "lane":
			if res.Reason == "" {
				res.Reason = reason
			}
			c := ui.HereContext{Name: res.Value, Kind: "value"}
			return a.laneAs(res.Lane, res.Value, "", res.Reason, d.reportLane("Switched "+res.Lane+" alone", res.Lane, c))
		case "save":
			return a.save([]string{res.Context}, false, true)
		case "reset":
			cur := a.state.Frame
			return a.putBackAs(cur, sortedKeys(cur.Lanes), sortedKeys(cur.Set), true, d.report("Put back "+cur.Context, cur.Context))
		case "new", "edit":
			made, err := a.editScreen(res.Context)
			a.tell(err)
			if made != "" {
				a.cfg = nil
				if err := a.load(); err != nil {
					return err
				}
				return a.useAs(made, nil, reason, (&hereData{a: a}).report("Switched to "+made, made))
			}
		case "discover":
			var exit exitError
			if err := a.discover(discoverOpts{regions: a.cfg.Regions}); err != nil && !errors.As(err, &exit) {
				a.tell(err)
			}
		default:
			return exitError(2)
		}
		a.cfg = nil
		if err := a.load(); err != nil {
			return err
		}
	}
}

// hereReport is what is printed when Here ends in a switch: the lanes as the screen showed them, each with
// what it was when it changed.
type hereReport struct {
	title      string
	production bool
	lanes      []ui.HereLane
	again      []string // what a switch to the context the terminal has already set right
	repair     bool     // it is such a switch, so the files it rewrites are told too
}

// report is what switching to a context, or putting this terminal back to it, will print; nil when
// the lanes cannot be worked out, and the command then prints its own lines.
func (d *hereData) report(title, context string) *hereReport {
	if context == "" {
		return nil
	}
	return d.reportFrame(title, terminal.Frame{Context: context})
}

// reportFrame is report for a context with this terminal's own changes on it, as use key=value has.
func (d *hereData) reportFrame(title string, f terminal.Frame) *hereReport {
	t := d.bringFrame(f)
	if t.Problem != "" {
		return nil
	}
	return &hereReport{title: title, production: t.Production, lanes: t.Lanes}
}

// droppedCredentials names the credential variables a switch unset, which no lane shows.
func droppedCredentials(changes []terminal.Change) []string {
	var out []string
	for _, c := range changes {
		if !c.Internal && c.New == nil && c.From == "aws.profile" {
			out = append(out, c.Name)
		}
	}
	return out
}

// printReport prints the lanes, one line each in the screen's own words, and where the old value does
// not fit on the line, under it. Nothing is wider than the terminal.
func (a *app) printReport(r *hereReport, notes []string) {
	width := 80
	if a.width > 0 {
		width = min(a.width, 80)
	}
	title := a.paint("1", r.title)
	if r.production {
		title += a.paint("31", "  production")
	}
	fmt.Fprintln(a.stderr, ansi.Truncate(title, width, "…"))
	labelW := 11 // from ordinary names: one long variable name overhangs its own line, not every line
	for _, l := range r.lanes {
		if len(l.Label) <= 16 { // the settings' own names; a longer variable overhangs
			labelW = max(labelW, len(l.Label)+2)
		}
	}
	for _, l := range r.lanes {
		value := l.Value
		if value == "" {
			value = a.dim(l.DisplayValue())
		}
		if l.Role != "" {
			value += "  " + a.dim(l.Role)
		}
		line := "  " + l.Label + strings.Repeat(" ", max(2, labelW-len(l.Label)))
		line += ansi.Truncate(value, max(1, width-visible(line)), "…")
		var below string
		if l.Was != "" {
			was := a.dim("was " + l.Was)
			if visible(line)+2+visible(was) <= width {
				line += "  " + was
			} else {
				below = ansi.Truncate(strings.Repeat(" ", 2+labelW)+was, width, "…")
			}
		}
		// How long the AWS sign-in lasts, as the screen shows it beside the lane.
		var left string
		if l.Label == "AWS" && strings.HasSuffix(l.Note, " left") {
			left = a.dim(l.Note)
			if below == "" && visible(line)+2+visible(left) <= width {
				line, left = line+"  "+left, ""
			}
		}
		fmt.Fprintln(a.stderr, line)
		if below != "" {
			fmt.Fprintln(a.stderr, below)
		}
		if left != "" {
			fmt.Fprintln(a.stderr, strings.Repeat(" ", 2+labelW)+left)
		}
	}
	for _, note := range notes {
		fmt.Fprintln(a.stderr, "  "+strings.ReplaceAll(wrapWords("note: "+note, width-2), "\n", "\n  "))
	}
}

// tell prints an error that does not end coswitch: Here opens again after it.
func (a *app) tell(err error) {
	var status exitError
	if err != nil && !errors.As(err, &status) {
		fmt.Fprintln(a.stderr, "coswitch: "+err.Error())
	}
}

// editScreen returns the saved name so Here can reload it and switch.
func (a *app) editScreen(name string) (string, error) {
	draft := ui.EditDraft{Name: name, Values: map[string]string{}}
	if name != "" {
		ctx, settings, err := a.cfg.Resolve(name)
		if err != nil {
			return "", err
		}
		draft.Values = maps.Clone(settings)
		draft.Values["folder"] = ctx.Folder
	}
	return ui.Edit(&editData{a: a, original: name}, draft)
}

type editData struct {
	a        *app
	original string
}

func (d *editData) Names() []string { return d.a.cfg.Order }
func (d *editData) Choices(key string, values map[string]string) ([]ui.Item, error) {
	a := d.a
	if key == "folder" {
		seen := map[string]bool{}
		var items []ui.Item
		add := func(path string) {
			if path != "" && !seen[path] {
				seen[path] = true
				items = append(items, ui.Item{Value: path})
			}
		}
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		add(a.short(wd))
		for _, n := range a.cfg.Order {
			ctx, _, err := a.cfg.Resolve(n)
			if err == nil {
				add(ctx.Folder)
			}
		}
		return items, nil
	}
	base := a.lookup
	if a.state != nil {
		base = a.state.BaseLookup(a.lookup)
	}
	return a.choices(key, &plugins.Input{Settings: values, World: a.world, Base: base})
}
func (d *editData) Validate(key, value string, values map[string]string) error {
	if value == "" {
		return nil
	}
	switch key {
	case "folder":
		dir := value
		if dir == "~" {
			dir = d.a.home
		}
		if strings.HasPrefix(dir, "~/") {
			dir = filepath.Join(d.a.home, dir[2:])
		}
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("folder %q: use a ~/ path or an absolute path", value)
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("folder %q is not a directory; choose an existing folder", value)
		}
	case "aws.profile":
		profiles, err := aws.Load(d.a.home)
		if err != nil {
			return fmt.Errorf("read AWS profiles before saving context: %w", err)
		}
		if profiles.Profiles[value] == nil {
			return fmt.Errorf("no AWS profile %q; choose a listed profile", value)
		}
	case "kubernetes.context":
		items, err := d.Choices(key, values)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(items, func(it ui.Item) bool { return it.Value == value }) {
			return fmt.Errorf("no kube context %q; choose a listed one", value)
		}
	}
	return nil
}

func (d *editData) Suggestion(key, value string, values map[string]string) string {
	if key == "folder" {
		if !filepath.IsAbs(value) && !strings.HasPrefix(value, "~/") {
			candidate := "~/" + value
			if d.Validate(key, candidate, values) == nil {
				return candidate
			}
			return ""
		}
		value = strings.TrimRight(value, string(filepath.Separator))
		parent, name := filepath.Split(value)
		pathParent := parent
		if strings.HasPrefix(pathParent, "~/") {
			pathParent = d.a.home + string(filepath.Separator) + pathParent[2:]
		}
		entries, err := os.ReadDir(pathParent)
		if err != nil {
			return ""
		}
		limit := 2
		if len([]rune(name)) < 5 {
			limit = 1
		}
		best, bestDistance, tied := "", limit+1, false
		for _, entry := range entries {
			info, err := os.Stat(pathParent + entry.Name())
			if err != nil || !info.IsDir() {
				continue
			}
			distance := plugins.EditDistance(name, entry.Name())
			if distance < bestDistance {
				best, bestDistance, tied = entry.Name(), distance, false
			} else if distance == bestDistance {
				tied = true
			}
		}
		if best == "" || tied {
			return ""
		}
		if slices.Contains(strings.Split(parent, string(filepath.Separator)), "..") {
			actual, err := filepath.EvalSymlinks(pathParent)
			if err != nil {
				return ""
			}
			return filepath.Join(actual, best)
		}
		return parent + best
	}
	items, err := d.Choices(key, values)
	if err != nil {
		return ""
	}
	var names []string
	for _, item := range items {
		names = append(names, item.Value)
	}
	return plugins.Closest(value, names)
}

func (d *editData) Save(draft ui.EditDraft) error {
	a := d.a
	// Reload the file rather than replacing it with the form's view of a context.
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		return err
	}
	if d.original == "" && cfg.Contexts[draft.Name] != nil {
		return fmt.Errorf("context %s already exists", draft.Name)
	}
	if d.original != "" && cfg.Contexts[draft.Name] == nil {
		return fmt.Errorf("context %s was removed; press esc, then run coswitch again", draft.Name)
	}
	if draft.Name == "" {
		return fmt.Errorf("give the context a name")
	}
	for _, key := range sortedKeys(draft.Changes) {
		if err := d.Validate(key, draft.Changes[key], draft.Values); err != nil {
			return err
		}
	}
	if cfg.Contexts[draft.Name] == nil {
		cfg.SetContextKey(draft.Name, "description", "")
	}
	inherited := config.Settings{}
	inheritedFolder := ""
	if ctx := cfg.Contexts[draft.Name]; ctx != nil && ctx.Extends != "" {
		parent, settings, err := cfg.Resolve(ctx.Extends)
		if err != nil {
			return err
		}
		inherited, inheritedFolder = settings, parent.Folder
		for key := range draft.Changes {
			if name, ok := strings.CutPrefix(key, "env."); ok && inherited["secrets."+name] != "" {
				return fmt.Errorf("%s is inherited as a secret; choose secret to replace its value", name)
			}
		}
		for name := range draft.Secrets {
			if _, ok := inherited["env."+name]; ok {
				return fmt.Errorf("%s is inherited as plain text; choose plain text or change its parent with coswitch edit", name)
			}
		}
	}
	clearKey := func(key string) {
		_, supplied := inherited[key]
		if key == "folder" {
			supplied = inheritedFolder != ""
		}
		if supplied {
			cfg.Clear(draft.Name, key)
		} else if key == "folder" {
			cfg.SetContextKey(draft.Name, key, "")
		} else {
			cfg.Unset(draft.Name, key)
		}
	}
	for _, name := range sortedKeys(draft.Removed) {
		clearKey("env." + name)
		clearKey("secrets." + name)
	}
	draft.Changes = maps.Clone(draft.Changes)
	if value, ok := draft.Changes["aws.profile"]; ok && value == "" {
		draft.Changes["aws.region"] = ""
	} else if draft.ClearedLanes["aws"] {
		if _, changed := draft.Changes["aws.region"]; !changed {
			draft.Changes["aws.region"] = ""
		}
	}
	kube, changedKube := draft.Changes["kubernetes.context"]
	noneKube := changedKube && kube == ""
	if noneKube || draft.ClearedLanes["kubernetes"] {
		for _, key := range []string{"kubernetes.namespace", "kubernetes.kubeconfig", "kubernetes.kubectl_namespace", "kubernetes.kubectl"} {
			if _, changed := draft.Changes[key]; noneKube || !changed {
				draft.Changes[key] = ""
			}
		}
	}
	for _, key := range sortedKeys(draft.Changes) {
		value := draft.Changes[key]
		if value == "" && (key == "folder" || key == "aws.profile" || key == "aws.region" || strings.HasPrefix(key, "kubernetes.")) {
			clearKey(key)
			continue
		}
		if key == "folder" {
			cfg.SetContextKey(draft.Name, key, value)
		} else {
			cfg.Set(draft.Name, key, value)
		}
		if key == "aws.profile" || key == "kubernetes.context" {
			name := value
			if key == "aws.profile" {
				profiles, err := aws.Load(a.home)
				if err != nil {
					return fmt.Errorf("read AWS profiles before saving context: %w", err)
				}
				if profile := profiles.Profiles[value]; profile != nil {
					name += " " + profile.Account
				}
			}
			if production(strings.NewReplacer("/", "-", ".", "-", ":", "-").Replace(name)) {
				cfg.SetContextKey(draft.Name, "confirm", "true")
			}
		}
		if name, ok := strings.CutPrefix(key, "env."); ok {
			cfg.Unset(draft.Name, "secrets."+name)
		}
	}
	for name := range draft.Secrets {
		if !plugins.IsVariable(name) {
			return fmt.Errorf("%s is not a variable name", name)
		}
		cfg.Unset(draft.Name, "env."+name)
	}
	// Unique new items keep a refused file save from overwriting a value still used elsewhere.
	var store secret.Store
	var stored []string
	if len(draft.Secrets) > 0 {
		store, err = secret.Open()
		if err != nil {
			return fmt.Errorf("could not store %s: %w", strings.Join(sortedKeys(draft.Secrets), ", "), err)
		}
	}
	cleanup := func() string {
		var left []string
		for _, item := range stored {
			if err := store.Delete(item); err != nil {
				left = append(left, store.DeleteCommand(item))
			}
		}
		if len(left) > 0 {
			return "; remove unsaved items with: " + strings.Join(left, "; ")
		}
		return ""
	}
	// Validate the document before writing to the keychain.
	if _, err := cfg.Bytes(); err != nil {
		return err
	}
	for _, name := range sortedKeys(draft.Secrets) {
		item := draft.Name + "/" + name + "/" + rand.Text()
		if err := store.Set(item, draft.Secrets[name]); err != nil {
			return fmt.Errorf("could not store %s in %s; check that it is unlocked and available; context file kept%s", name, store.Where(), cleanup())
		}
		stored = append(stored, item)
		cfg.Set(draft.Name, "secrets."+name, item)
	}
	// Parse the pending bytes before saving: cleanup never needs a second read after the write.
	data, err := cfg.Bytes()
	if err != nil {
		return fmt.Errorf("prepare context %s: %w%s", draft.Name, err, cleanup())
	}
	next, err := config.Parse(cfg.Path, data)
	if err != nil {
		return fmt.Errorf("prepare context %s: %w%s", draft.Name, err, cleanup())
	}
	if err := cfg.Save(); err != nil {
		return fmt.Errorf("save context %s: %w%s", draft.Name, err, cleanup())
	}

	old := map[string]*config.Context{}
	if ctx := cfg.Contexts[draft.Name]; ctx != nil {
		old[draft.Name] = ctx
	}
	saved := fmt.Sprintf("Saved %s in %s", draft.Name, a.short(cfg.Path))
	if a.width > 0 {
		saved = ansi.Wrap(saved, a.width, "")
	}
	fmt.Fprintln(a.stderr, saved)
	a.pruneChangedSecrets(old, next.Contexts)
	return nil
}

// hereData is what Here shows, worked out from this terminal and the config.
type hereData struct {
	quiet bool // for the list `use` prints: run no plugin of the person's and read no secret
	a     *app
	now   *ui.HereTerminal
}

func (d *hereData) Terminal() ui.HereTerminal {
	if d.now == nil {
		t := d.a.hereTerminal(d.quiet)
		d.now = &t
	}
	return *d.now
}

// hereTerminal is this terminal's lanes, each read from the terminal itself and compared with what
// its context says.
func (a *app) hereTerminal(quiet ...bool) ui.HereTerminal {
	f := a.state.Frame
	if f.Empty() {
		return ui.HereTerminal{Lanes: a.bareLanes()}
	}
	t := ui.HereTerminal{Name: f.Context, Production: f.Guarded}
	p, err := a.plan(f, a.state.BaseLookup(a.lookup), terminalID(), quiet...)
	if err != nil {
		t.Problem = err.Error()
		return t
	}
	if p.context != nil && p.context.Confirm {
		t.Production = true
	}
	t.Lanes = a.hereLanes(p, true)
	t.Mix = len(f.Set)+len(f.Lanes) > 0
	t.Putback = t.Mix
	for _, l := range t.Lanes {
		t.Putback = t.Putback || l.Off
	}
	return t
}

// bareLanes is a terminal with no context: what it has, which nothing is checking.
func (a *app) bareLanes() []ui.HereLane {
	var out []ui.HereLane
	profile, _ := a.lookup("AWS_PROFILE")
	value, role := a.awsShown(profile)
	out = append(out, ui.HereLane{Label: "AWS", Value: value, Role: role})
	ctx, _, ok := a.kubeNow()
	k := ui.HereLane{Label: "kubectl", Value: ctx}
	if ok {
		k.Note = "~/.kube/config"
	}
	out = append(out, k)
	if wd, err := os.Getwd(); err == nil {
		out = append(out, ui.HereLane{Label: "folder", Value: a.short(wd)})
	}
	return out
}

// kubeNow is the context and namespace kubectl would use in this terminal.
func (a *app) kubeNow() (context, namespace string, ok bool) {
	kubeconfig, _ := a.lookup("KUBECONFIG")
	return kube.Read(kube.Shared(kubeconfig, a.home)).Using()
}

// awsShown is a profile as people know it: the account and its role when ~/.aws/config says them,
// else the profile's name.
func (a *app) awsShown(profile string) (value, role string) {
	if cfg, err := aws.Load(a.home); err == nil {
		if p := cfg.Profiles[profile]; p != nil && p.Account != "" && p.Role != "" {
			return p.Account, p.Role
		}
	}
	return profile, ""
}

// signedIn tells how long a profile's AWS SSO sign-in lasts, "" when it has none to tell.
func (a *app) signedIn(profile string) string {
	cfg, err := aws.Load(a.home)
	if err != nil || cfg.Profiles[profile] == nil {
		return ""
	}
	key := cfg.TokenKey(cfg.Profiles[profile])
	if key == "" {
		return ""
	}
	t := aws.ReadToken(a.home, key)
	if !t.Valid() {
		return "signed out"
	}
	return plugins.Hours(time.Until(t.Expiry())) + " left"
}

// hereLanes is what a plan sets, as lanes in a fixed order: AWS, kubectl, namespace, variables,
// anything else, then the folder. With live, each one is read from this terminal and checked: the
// lane shows what the terminal has, and what it should be when that is not the context's value.
func (a *app) hereLanes(p *plan, live bool) []ui.HereLane {
	changed := map[string]bool{}
	if live {
		for _, k := range a.state.Drift(a.lookup) {
			changed[k] = true
		}
	}
	varsOf := map[string][]terminal.Var{}
	for _, v := range p.vars() {
		varsOf[v.From] = append(varsOf[v.From], v)
	}
	off := func(key string) bool {
		for _, v := range varsOf[key] {
			if changed[v.Name] {
				return true
			}
		}
		return false
	}
	// A lane that is as it should be gets its check.
	checked := func(l ui.HereLane) ui.HereLane {
		l.Check = live && !l.Off
		return l
	}

	var out []ui.HereLane
	if profile := p.settings["aws.profile"]; profile != "" {
		l := ui.HereLane{Label: "AWS"}
		l.Value, l.Role = a.awsShown(profile)
		if live {
			have, _ := a.lookup("AWS_PROFILE")
			if have != profile {
				l.Off = true
				l.Value, l.Role = a.awsShown(have)
				l.Note = "should be " + joinShown(a.awsShown(profile))
			}
		}
		l = checked(l)
		if left := a.signedIn(profile); left != "" && !l.Off {
			l.Note = strings.TrimSpace(l.Note + "  " + left)
		}
		out = append(out, l)
	}
	if want, ns, ok := a.laneKube(p); ok {
		k, n := ui.HereLane{Label: "kubectl", Value: want}, ui.HereLane{Label: "namespace", Value: ns}
		if live {
			haveCtx, haveNs, _ := a.kubeNow()
			if haveNs == "" && haveCtx != "" {
				haveNs = "default"
			}
			if haveCtx != want {
				k.Off, k.Value, k.Note = true, haveCtx, "should be "+want
			}
			if haveNs != ns {
				n.Off, n.Value, n.Note = true, haveNs, "should be "+ns
			}
		}
		if want != "" {
			out = append(out, checked(k), checked(n))
		} else if live && (k.Off || off("kubernetes.context")) {
			k.Off, k.Note = true, "should be none"
			out = append(out, k)
		}
	}
	var rest []ui.HereLane
	a.reg.EachSet(p.settings, func(pl plugins.Plugin, _ plugins.Key, key string) {
		if _, ok := p.settings[key]; !ok || strings.HasPrefix(key, "aws.profile") || strings.HasPrefix(key, "kubernetes.") {
			return
		}
		l := ui.HereLane{Label: laneLabel(key), Value: p.shown(key, p.settings[key])}
		if strings.HasPrefix(key, "secrets.") {
			l.Value = mask
		}
		if live && off(key) {
			l.Off, l.Note = true, "changed outside coswitch"
			if pl.Name() == "env" {
				have, _ := a.lookup(l.Label)
				l.Note = "should be " + l.Value
				l.Value = a.shortValue(have)
				if p.hidden(key) || sensitiveVar(l.Label, false) {
					l.Note, l.Value = "should be "+mask, mask
				}
			}
		}
		rest = append(rest, checked(l))
	})
	out = append(out, rest...)
	if p.context != nil && p.context.Folder != "" {
		l := ui.HereLane{Label: "folder", Value: p.context.Folder}
		if live {
			if dir, err := a.folderMove(p); err != nil {
				l.Off, l.Note = true, err.Error()
			} else if dir != nil {
				was, _ := os.Getwd()
				l.Off, l.Value, l.Note = true, a.short(was), "should be "+p.context.Folder
			}
		}
		l.Check = live && !l.Off
		out = append(out, l)
	}
	sources := laneSourceNotes(p.frame)
	for i, l := range out {
		switch l.Label {
		case "AWS":
			out[i].Source = sources["aws"]
		case "kubectl":
			out[i].Source = sources["kubectl"]
		}
	}
	return out
}

// laneSourceNotes says where the AWS and kubectl lanes that differ from the heading's context come
// from, as Here shows it: "from acme-prod" (taken from that context) or "by hand". A lane that is the
// context's own says nothing, since the heading already does.
func laneSourceNotes(f terminal.Frame) map[string]string {
	notes := map[string]string{}
	for _, lane := range switchableLanes {
		switch kind, from := laneSource(f, lane); kind {
		case "other":
			notes[lane] = "from " + from
		case "hand":
			notes[lane] = "by hand"
		}
	}
	return notes
}

// joinShown is a profile's account and role on one line.
func joinShown(value, role string) string {
	if role == "" {
		return value
	}
	return value + "  " + role
}

// wantKube excludes an owned empty config when saving a namespace.
func (a *app) wantKube(p *plan) (context, namespace string, ok bool) {
	context, namespace, ok = a.plannedKube(p)
	return context, namespace, ok && context != ""
}

// plannedKube includes an owned empty config: it deliberately blocks shared-file fallback.
func (a *app) plannedKube(p *plan) (context, namespace string, ok bool) {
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

// Bring is what switching to a context would bring, and for each lane that it would change, what
// this terminal has now.
func (d *hereData) Bring(name string) ui.HereTerminal {
	return d.bringFrame(terminal.Frame{Context: name})
}

func (d *hereData) bringFrame(f terminal.Frame) ui.HereTerminal {
	a := d.a
	t := ui.HereTerminal{Name: f.Context}
	p, err := a.planHere(f)
	if err != nil {
		t.Problem = err.Error()
		return t
	}
	d.bringPlan(&t, p)
	return t
}

// bringPlan fills t with what plan p would make of this terminal.
func (d *hereData) bringPlan(t *ui.HereTerminal, p *plan) {
	a := d.a
	t.Production = p.context != nil && p.context.Confirm
	t.Lanes = a.hereLanes(p, false)
	d.markChanges(t, p)
	// A switch goes into the context's folder when the terminal is not in it already.
	for i, l := range t.Lanes {
		if l.Label == "folder" {
			t.Lanes[i].Was = ""
			if mv, err := a.folderMove(p); err == nil && mv != nil && mv.was != "" {
				t.Lanes[i].Was = a.short(mv.was)
			}
		}
	}
	// What this terminal has now and the context does not set goes back to what it had before coswitch
	// changed it, which is not always nothing: it is listed with that value, so nothing a switch
	// removes or restores is a surprise.
	vars := map[string][]string{} // lane label -> the variables its settings set now
	if cur, err := d.planNow(); err == nil {
		for _, v := range cur.vars() {
			vars[laneLabel(v.From)] = append(vars[laneLabel(v.From)], v.Name)
		}
	}
	before := a.state.BaseLookup(a.lookup)
	for _, l := range d.Terminal().Lanes {
		if slices.ContainsFunc(t.Lanes, func(x ui.HereLane) bool { return x.Label == l.Label }) || l.Label == "folder" { // a switch does not leave the folder
			continue
		}
		gone := ui.HereLane{Label: l.Label, Was: joinShown(l.Value, l.Role)}
		ctx, ns, managed := a.laneKube(p)
		if !managed {
			ctx, ns, managed = a.kubectlAfter(p)
		}
		if (l.Label == "kubectl" || l.Label == "namespace") && a.kubeconfigRelative(p) {
			continue // what kubectl reads depends on the folder it runs in
		}
		if managed {
			switch l.Label {
			case "kubectl":
				gone.Value = ctx
			case "namespace":
				gone.Value = ns
				if ctx != "" && ns == "" {
					gone.Value = "default"
				}
			}
		}
		names := vars[l.Label]
		if len(names) == 0 && l.Label != "AWS" && l.Label != "kubectl" && l.Label != "namespace" {
			names = []string{l.Label} // a variable or secret is named as its lane is
		}
		for _, name := range names {
			if v, ok := before(name); ok && l.Label != "kubectl" {
				gone.Value = a.shortValue(v)
				if sensitiveVar(name, false) || l.Value == mask {
					gone.Value = mask
				}
				if l.Label == "AWS" {
					gone.Value, gone.Role = a.awsShown(v)
				}
			}
			break
		}
		if gone.Was == joinShown(gone.DisplayValue(), gone.Role) {
			gone.Was = "" // it is still what it was: "default  was default" says nothing
		}
		t.Lanes = append(t.Lanes, gone)
	}
}

// planNow is the plan of what this terminal has.
func (d *hereData) planNow() (*plan, error) {
	if d.quiet {
		return d.a.planQuiet(d.a.state.Frame)
	}
	return d.a.planHere(d.a.state.Frame)
}

// laneKube is the cluster and namespace plan p's lanes name: what coswitch writes for kubectl, or,
// when the context names a kubeconfig of its own, what that file says.
func (a *app) laneKube(p *plan) (context, namespace string, ok bool) {
	owned := (plugins.Kubernetes{}).Kubeconfig(p.input)
	for i := len(p.effect.Vars) - 1; i >= 0; i-- {
		if v := p.effect.Vars[i]; v.Name == "KUBECONFIG" {
			if v.Value != nil && strings.HasPrefix(*v.Value+string(filepath.ListSeparator), owned+string(filepath.ListSeparator)) {
				break
			}
			return a.kubectlAfter(p)
		}
	}
	return a.plannedKube(p)
}

// kubeconfigAfter is the kubeconfig files the terminal has after a switch to p that writes none: the
// context's own KUBECONFIG, or the one from before coswitch.
func (a *app) kubeconfigAfter(p *plan) []string {
	kubeconfig, _ := a.state.BaseLookup(a.lookup)("KUBECONFIG")
	for _, v := range p.effect.Vars {
		if v.Name == "KUBECONFIG" {
			if kubeconfig = ""; v.Value != nil {
				kubeconfig = *v.Value
			}
		}
	}
	return kube.Shared(kubeconfig, a.home)
}

func (a *app) kubeconfigRelative(p *plan) bool {
	return slices.ContainsFunc(a.kubeconfigAfter(p), func(path string) bool { return !filepath.IsAbs(path) })
}

// kubectlAfter reads kubeconfigAfter as kubectl would. A relative path depends on the folder kubectl is
// run in, so nothing is claimed for one.
func (a *app) kubectlAfter(p *plan) (context, namespace string, ok bool) {
	if a.kubeconfigRelative(p) {
		return "", "", false
	}
	context, namespace, ok = kube.Read(a.kubeconfigAfter(p)).Using()
	if context != "" && namespace == "" {
		namespace = "default"
	}
	return context, namespace, ok
}

// markChanges gives each lane of t, a terminal as plan p would have it, what this terminal has now
// when that is different, and says that AWS signs in first when it must.
func (d *hereData) markChanges(t *ui.HereTerminal, p *plan) {
	a := d.a
	now := map[string]ui.HereLane{}
	for _, l := range d.Terminal().Lanes {
		now[l.Label] = l
	}
	for i, l := range t.Lanes {
		if old, ok := now[l.Label]; ok && (old.DisplayValue() != l.DisplayValue() || old.Role != l.Role) {
			t.Lanes[i].Was = strings.TrimSpace(joinShown(old.Value, old.Role))
			if old.Value == "" {
				t.Lanes[i].Was = old.DisplayValue()
			}
		}
		if l.Label == "AWS" {
			if profile := p.settings["aws.profile"]; profile != "" {
				if t.Lanes[i].Note = a.signedIn(profile); t.Lanes[i].Note == "signed out" {
					t.Lanes[i].Note = "signs in first"
				}
			}
		}
	}
}

// BringLane is this terminal with one lane taken from a context, or switched by hand to a role or kube
// context, and for each lane that changes, what this terminal has now.
func (d *hereData) BringLane(lane string, c ui.HereContext) ui.HereTerminal {
	a := d.a
	cur := a.state.Frame
	t := ui.HereTerminal{Name: cur.Context, Putback: true, Mix: true}
	var next terminal.Frame
	if c.Kind != "" {
		next = laneFrame(cur, a.savedSettings(cur.Context), lane, c.Name, "")
	} else {
		_, theirs, err := a.cfg.Resolve(c.Name)
		if err != nil {
			t.Problem = err.Error()
			return t
		}
		next = setLane(cur, lane, theirs, a.savedSettings(cur.Context), c.Name)
	}
	p, err := a.planHere(next)
	if err != nil {
		t.Problem = err.Error()
		return t
	}
	t.Production = p.context != nil && p.context.Confirm || len(a.guardingLanes(next)) > 0
	t.Lanes = a.hereLanes(p, false)
	d.markChanges(&t, p)
	for i, l := range t.Lanes {
		if l.Label == "folder" {
			t.Lanes[i].Was = "" // a lane switch stays where the terminal is
		}
	}
	return t
}

// LaneChoices is what a lane can take: the contexts that set it, then its roles or kube contexts.
func (d *hereData) LaneChoices(lane string) []ui.HereContext {
	a := d.a
	var out []ui.HereContext
	now := a.laneProfile(lane, a.rawSettings(a.state.Frame)) // `coswitch lane` does not ask for the value the lane already has
	_, all := d.Contexts()
	cfg, _ := aws.Load(a.home) // account names are only for finding
	for _, c := range all {
		if ctx, raw, err := a.cfg.Resolve(c.Name); err == nil && a.laneProfile(lane, raw) != "" {
			c.Production = c.Production && c.Name != a.state.Context // taking the lane back is no new switch to production
			// found by this lane's own values: another lane's (the AWS session for a kube context) would match what is not there
			c.Search = ctx.Description + " " + a.laneProfile(lane, raw)
			if lane == "kubectl" {
				c.Search += " " + raw["kubernetes.namespace"]
			} else if cfg != nil {
				if p := cfg.Profiles[raw["aws.profile"]]; p != nil {
					c.Search += " " + p.Account + " " + p.AccountID + " " + p.Role + " " + p.Session
				}
			}
			out = append(out, c)
		}
	}
	if lane == "aws" {
		if cfg != nil {
			for _, n := range slices.Sorted(maps.Keys(cfg.Profiles)) {
				p := cfg.Profiles[n]
				out = append(out, ui.HereContext{Name: n, Kind: "role", Production: n != now && a.productionValue(lane, n),
					Search: p.Account + " " + p.AccountID + " " + p.Role + " " + p.Session})
			}
		}
		return out
	}
	kubeconfig, _ := a.state.BaseLookup(a.lookup)("KUBECONFIG")
	files := kube.Read(plugins.SharedKubeconfigs(kubeconfig, a.world)) // with discover's clusters, as kubectl sees them
	for _, n := range slices.Sorted(maps.Keys(files.Contexts)) {
		out = append(out, ui.HereContext{Name: n, Kind: "cluster", Production: n != now && a.productionValue(lane, n), Search: files.Contexts[n].Cluster})
	}
	return out
}

// reportLane is what is printed when Here ends in a lane switch: the lanes as the screen showed them.
func (d *hereData) reportLane(title, lane string, c ui.HereContext) *hereReport {
	t := d.BringLane(lane, c)
	if t.Problem != "" {
		return nil
	}
	return &hereReport{title: title, production: t.Production, lanes: t.Lanes}
}

// CheckName says why a name cannot be the new context a mix is saved as: it has a space, which a
// shell would split, or it is a context already (the terminal's own would be saved into, not made).
func (d *hereData) CheckName(name string) string {
	if strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return "a name cannot have a space; try " + strings.Join(strings.Fields(name), "-")
	}
	if d.a.cfg.Contexts[name] != nil {
		return name + " is already a context"
	}
	return ""
}

// laneLabel is how a setting is named on a lane: a variable by its name, AWS for the profile, and
// anything else by its key.
func laneLabel(key string) string {
	switch {
	case key == "aws.profile":
		return "AWS"
	case strings.HasPrefix(key, "kubernetes."):
		return "kubectl"
	}
	return strings.TrimPrefix(strings.TrimPrefix(key, "env."), "secrets.")
}

// Contexts lists the contexts used last, then every context.
func (d *hereData) Contexts() (recent, all []ui.HereContext) {
	a := d.a
	cfg, _ := aws.Load(a.home) // account names are only for finding: a context lists without them
	byName := map[string]ui.HereContext{}
	for _, n := range a.cfg.Order {
		c := ui.HereContext{Name: n}
		ctx, raw, err := a.cfg.Resolve(n)
		if err != nil {
			byName[n] = c
			continue
		}
		c.Production = ctx.Confirm
		c.Search = ctx.Description + " " + raw["aws.profile"] + " " + raw["kubernetes.context"]
		if cfg != nil {
			if p := cfg.Profiles[raw["aws.profile"]]; p != nil {
				c.Search += " " + p.Account + " " + p.AccountID + " " + p.Role + " " + p.Session
			}
		}
		byName[n] = c
	}
	for _, n := range d.used() {
		if c, ok := byName[n]; ok && n != a.state.Context && len(recent) < 5 {
			recent = append(recent, c)
		}
	}
	for _, c := range recent {
		all = append(all, c)
	}
	for _, n := range slices.Sorted(maps.Keys(byName)) {
		if !slices.ContainsFunc(recent, func(c ui.HereContext) bool { return c.Name == n }) {
			all = append(all, byName[n])
		}
	}
	return recent, all
}

// used is the contexts switched to, the last first, each once.
func (d *hereData) used() []string {
	file, err := os.Open(d.a.historyPath())
	if err != nil {
		return nil
	}
	defer file.Close()
	var names []string
	sc := bufio.NewScanner(file)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e historyEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Command == "use" && e.Context != "" {
			names = append(slices.DeleteFunc(names, func(n string) bool { return n == e.Context }), e.Context)
		}
	}
	slices.Reverse(names)
	return names
}
