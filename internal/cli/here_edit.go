package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/ui"
)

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

// Shown is a variable or setting as the form may show it: the values under secrets: name keychain
// items, which stand for the values in them.
func (d *editData) Shown(key string, values map[string]string) string {
	if strings.HasPrefix(key, "secrets.") {
		return mask
	}
	return d.a.shown(values, key)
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
	case "aws.profile":
		profiles, err := aws.Load(d.a.home)
		if err != nil {
			return fmt.Errorf("read AWS profiles before saving context: %w", err)
		}
		if profiles.Profiles[value] == nil {
			return fmt.Errorf("no AWS profile %q; choose a listed profile", d.Shown(key, typed))
		}
	case "kubernetes.context":
		items, err := d.Choices(key, values)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(items, func(it ui.Item) bool { return it.Value == value }) {
			return fmt.Errorf("no kube context %q; choose a listed one", d.Shown(key, typed))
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
		for key, value := range draft.Changes {
			if name, ok := strings.CutPrefix(key, "env."); ok && value != "" && inherited["secrets."+name] != "" {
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
			clearKey("secrets." + name)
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
