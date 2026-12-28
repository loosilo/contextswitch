package cli

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// editScreen returns the saved name so Here can reload it and switch. It waits when something has to be
// done first, which the form's report says.
func (a *app) editScreen(name string) (made string, waits bool, err error) {
	draft := ui.EditDraft{Name: name, Values: map[string]string{}}
	if name != "" {
		ctx, settings, err := a.cfg.Resolve(name)
		if err != nil {
			return "", false, err
		}
		draft.Values = maps.Clone(settings)
		draft.Values["folder"] = ctx.Folder
	}
	// The saved report belongs in the shell after the form leaves the alternate screen.
	var saved bytes.Buffer
	form := *a
	form.stderr = &saved
	data := &editData{a: &form, original: name}
	made, err = ui.Edit(data, draft)
	_, writeErr := saved.WriteTo(a.stderr)
	return made, data.waits, errors.Join(err, writeErr)
}

type editData struct {
	a        *app
	original string
	settings []ui.EditSetting
	waits    bool // what was saved does not reach a program whole yet
}

func (d *editData) Names() []string { return d.a.cfg.Order }

// Settings are the keys of every plugin but the variables', which the form asks for in their own way.
func (d *editData) Settings() []ui.EditSetting {
	if d.settings != nil {
		return d.settings
	}
	reg := d.a.reg
	for _, pl := range reg.List {
		full := func(name string) string {
			if name == "" {
				return ""
			}
			return pl.Name() + "." + name
		}
		for _, k := range pl.Keys() {
			if k.Name == plugins.AnyName {
				continue
			}
			s := ui.EditSetting{Key: full(k.Name), Label: reg.Label(full(k.Name)), Ask: k.Ask, Help: k.Help, Example: k.Example, Then: full(k.Then), Secret: k.Secret, What: k.Help, Extra: reg.Main(pl) != "" && k.Name != reg.Main(pl)}
			if k.Name == reg.Main(pl) {
				s.Help = pl.About() // the part is what a person looks for
			}
			for _, name := range k.With {
				s.With = append(s.With, full(name))
			}
			d.settings = append(d.settings, s)
		}
	}
	return d.settings
}

// Shown is a variable or setting as the form may show it: the values under secrets: name keychain
// items, which stand for the values in them.
func (d *editData) Shown(key string, values map[string]string) string {
	if strings.HasPrefix(key, "secrets.") {
		return mask
	}
	return d.a.shown(values, key)
}

func (d *editData) Address(key string, values map[string]string) string {
	if !d.a.sensitive(values, key) {
		return ""
	}
	form, ok := d.a.addressOf(values, key, "${context}")
	if !ok {
		return ""
	}
	return form.shown
}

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
	return a.choices(key, &plugins.Input{Settings: values, World: a.world, Base: base,
		Secret: func(key string) bool { return a.sensitive(values, key) }})
}
func (d *editData) Validate(key, value string, values map[string]string) error {
	if value == "" {
		return nil
	}
	typed := map[string]string{}
	maps.Copy(typed, values)
	typed[key] = value
	switch key {
	case "name":
		return config.CheckName(value)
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
	default:
		plugin, _, _ := strings.Cut(key, ".")
		return d.a.part(plugin).validate(key, value, d.Shown(key, typed), func() ([]ui.Item, error) { return d.Choices(key, values) })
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
	var before config.Settings
	if d.original != "" {
		ctx, settings, err := cfg.Resolve(draft.Name)
		if err != nil {
			return err
		}
		before = settings
		before["folder"] = ctx.Folder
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
		for key, value := range draft.Changes {
			// A value the context already writes over the parent's secret is its own to change.
			_, own := ctx.Settings[key]
			if name, ok := strings.CutPrefix(key, "env."); ok && value != "" && inherited["secrets."+name] != "" && !own {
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
	made := &formLines{a: a, context: draft.Name, typed: draft.Secrets}
	lines := map[string]string{} // the variables kept as lines made with others
	draft.Changes = maps.Clone(draft.Changes)
	for _, key := range sortedKeys(draft.Changes) {
		if name, ok := strings.CutPrefix(key, "env."); ok && ui.Refers(name, draft.Changes[key]) {
			draft.Changes[key] = made.own(draft.Values, draft.Changes[key])
			lines[name] = draft.Changes[key]
		}
		value := draft.Changes[key]
		if value == "" && !strings.HasPrefix(key, "env.") { // a variable can be set to nothing

			clearKey(key)
			continue
		}
		if key == "folder" {
			cfg.SetContextKey(draft.Name, key, value)
		} else {
			cfg.Set(draft.Name, key, value)
		}
		if lane := terminal.LaneOfSetting(key); key == a.leading(lane) && a.looksProduction(lane, value) {
			cfg.SetContextKey(draft.Name, "confirm", "true")
		}
		if name, ok := strings.CutPrefix(key, "env."); ok {
			// The context's own secret goes. A parent's stays written: the value here takes its place.
			cfg.Unset(draft.Name, "secrets."+name)
		}
	}
	var filled, unfilled []string
	draft.Secrets = maps.Clone(draft.Secrets)
	made.typed = draft.Secrets
	for _, name := range sortedKeys(draft.Secrets) {
		if value := draft.Secrets[name]; ui.Refers(name, value) {
			if full, err := made.expand(draft.Values, name, made.own(draft.Values, value)); err == nil {
				draft.Secrets[name] = full
				filled = append(filled, name)
			} else {
				unfilled = append(unfilled, name)
			}
		}
	}
	for name := range draft.Secrets {
		if !plugins.IsVariable(name) {
			return errors.New("a secret has a name that is not a variable name; use UPPER_CASE, like DB_PASSWORD")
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
	var changes []ui.HereLane
	ctx, after, err := next.Resolve(draft.Name)
	if err != nil {
		return fmt.Errorf("prepare context %s: %w%s", draft.Name, err, cleanup())
	}
	if before != nil {
		after["folder"] = ctx.Folder
		changes = a.savedSettingChanges(before, after)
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
	a.printReportLanes(changes, a.reportWidth(), false)
	for _, key := range sortedKeys(draft.Changes) { // the form asks about a variable; a tool's it tells
		if name := a.plainSecret(key, draft.Changes); name != "" && !strings.HasPrefix(key, "env.") {
			fmt.Fprintln(a.stderr, a.fit(plainNote(a.reg.Said(key), name)))
		}
	}
	for _, name := range filled {
		fmt.Fprintln(a.stderr, a.fit("Stored "+name+" with ${...} filled in, so a later change to what it uses does not reach it."))
	}
	a.cfg = next // who owns a password is read from what was just saved
	seeContexts(next)
	made.typed = nil
	d.waits = made.sayFormNeeds(after, lines, unfilled)
	a.pruneChangedSecrets(old, next.Contexts)
	return nil
}

// savedSettingChanges compares the context on disk, which may differ from the live terminal.
func (a *app) savedSettingChanges(before, after config.Settings) []ui.HereLane {
	keys := map[string]bool{}
	for key := range union(before, after) {
		if name, ok := strings.CutPrefix(key, "secrets."); ok {
			key = "env." + name
		}
		keys[key] = true
	}
	var changes []ui.HereLane
	for _, key := range sortedKeys(keys) {
		oldValue, had := before[key]
		newValue, has := after[key]
		name, variable := strings.CutPrefix(key, "env.")
		var oldItem, newItem string
		if variable {
			oldItem, newItem = before["secrets."+name], after["secrets."+name]
		}
		if oldValue == newValue && had == has && oldItem == newItem {
			continue
		}
		show := func(settings config.Settings, item string) string {
			value, set := settings[key]
			switch {
			case item != "", value != "" && (oldItem != "" || newItem != ""):
				return mask
			case variable && ui.HoldsSecret(name, value):
				return mask
			case variable && set && value == "":
				return `""`
			}
			return a.word(key, a.shortValue(a.shown(settings, key)), settings)
		}
		changes = append(changes, ui.HereLane{
			Label: a.reg.Label(key),
			Value: show(after, newItem),
			Was:   show(before, oldItem),
		})
	}
	return changes
}
