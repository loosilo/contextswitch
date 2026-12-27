package plugins

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Tool is a plugin written as a few lines of YAML: which variable each of its settings sets. Most
// command-line tools need nothing more to be switched:
//
//	about: The Heroku app the heroku command works on
//	sets: HEROKU_APP
//
// makes `heroku: acme-staging` a part of any context. A tool with several settings lists them under
// keys, and the first one leads:
//
//	about: The gcloud configuration and project
//	keys:
//	  config: {sets: CLOUDSDK_ACTIVE_CONFIG_NAME, choices: "gcloud config configurations list --format='value(name)'"}
//	  project: {sets: CLOUDSDK_CORE_PROJECT}
type Tool struct {
	name, path string // path is the file it was read from, "" for one coswitch brings
	about      string
	keys       []toolKey

	// The version of the gh here, asked once a run: doctor and Here plan one context after another.
	ghAsked   sync.Once
	ghVersion string
}

type toolKey struct {
	Key
	vars    []string // the variables it sets
	unsets  []string // the variables the tool would listen to first
	path    bool     // the value is a path: ~ is the home directory
	choices string   // a shell command that prints what the value can be, one per line
	check   string   // a quick shell command that fails when there is no $VALUE
	missing string   // what is said then
}

// toolName is the key of a tool that has one setting.
const toolName = "name"

func (t *Tool) Name() string { return t.name }
func (t *Tool) Keys() []Key {
	var out []Key
	for _, k := range t.keys {
		out = append(out, k.Key)
	}
	return out
}

func (t *Tool) About() string {
	if t.about == "" {
		return "Your plugin, " + t.path
	}
	return t.about
}

func (t *Tool) Apply(in *Input, out *Effect) error {
	for _, k := range t.keys {
		v := in.Get(t.name, k.Name)
		if v == "" {
			continue
		}
		if k.path {
			v = ExpandHome(v, in.World.Home)
		}
		for _, name := range k.vars {
			out.Set(name, v, t.name+"."+k.Name)
		}
		own := func(name string) bool { // a key beside it, as gcloud's project is, sets it
			return slices.ContainsFunc(t.keys, func(k toolKey) bool { return in.Get(t.name, k.Name) != "" && slices.Contains(k.vars, name) })
		}
		unsetOutranking(in, out, slices.DeleteFunc(slices.Clone(k.unsets), own), t.name+"."+k.Name)
		noteMissing(t, in, out, t.name, k.Name)
		noteCaution(t, in, out, t.name, k.Name)
	}
	return nil
}

func (t *Tool) Missing(in *Input, key string) string {
	v := in.Get(t.name, key)
	for _, k := range t.keys {
		if k.Name != key || v == "" {
			continue
		}
		if k.path && !fileExists(ExpandHome(v, in.World.Home)) {
			return in.Shown(t.name+"."+key) + " is not there yet"
		}
		if k.check != "" && inCall() == nil { // in a call it could go on without end, and says nothing
			ctx, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			cmd := exec.CommandContext(ctx, "sh", "-c", k.check)
			for _, variable := range os.Environ() { // as the terminal is without the context it is leaving
				name, _, _ := strings.Cut(variable, "=")
				if was, ok := in.Base(name); ok {
					cmd.Env = append(cmd.Env, name+"="+was)
				}
			}
			for _, variable := range in.Section("env") { // the tool will look where the context sends it
				cmd.Env = append(cmd.Env, variable.Key+"="+variable.Value)
			}
			cmd.Env = append(cmd.Env, "VALUE="+v)
			startCall(cmd, t.name, "check", nil)
			cmd.Cancel = func() error { stopCall(cmd); return nil }
			var failed *exec.ExitError
			if err := cmd.Run(); errors.As(err, &failed) && failed.ExitCode() > 0 && failed.ExitCode() < 126 { // one cut short, or that could not run, says nothing
				return strings.ReplaceAll(cmp.Or(k.missing, "there is no $VALUE"), "$VALUE", in.Shown(t.name+"."+key))
			}
		}
	}
	return ""
}

// Caution is what code knows of a tool coswitch brings. One of the person's own says only what its file does.
func (t *Tool) Caution(in *Input, key string) string {
	if v := in.Get(t.name, key); t.path == "" && t.name == "github" && key == "config" && v != "" {
		t.ghAsked.Do(func() { t.ghVersion = ghVersion(in.World.StateDir) })
		return ghCaution(ExpandHome(v, in.World.Home), t.ghVersion)
	}
	return ""
}

func (t *Tool) Outranking(key string) []string {
	for _, k := range t.keys {
		if k.Name == key {
			return k.unsets
		}
	}
	return nil
}

func (t *Tool) Now(lookup func(string) (string, bool), key string) string {
	for _, k := range t.keys {
		if k.Name == key {
			v, _ := lookup(k.vars[0])
			return v
		}
	}
	return ""
}

func (t *Tool) Choices(_ *Input, key string) ([]Choice, error) {
	for _, k := range t.keys {
		if k.Name != key || k.choices == "" {
			continue
		}
		if err := cannotRun(t.name); err != nil {
			return nil, err
		}
		cmd := exec.Command("sh", "-c", k.choices)
		startCall(cmd, t.name, "choices", nil)
		b, err := answer(cmd, t.name)
		var refused refusal
		if errors.As(err, &refused) {
			return nil, err
		}
		if err != nil {
			if t.path == "" {
				return nil, nil // the tool may not be installed: a value can still be typed
			}
			return nil, &ForeignError{Before: fmt.Sprintf("%s: `%s` failed: ", t.name, k.choices), Said: firstLine(err)}
		}
		return lines(b), nil
	}
	return nil, nil
}

// Broken is a plugin of the person's whose file cannot be read. It keeps its name, so that a context using
// it is told why, and every other context goes on.
type Broken struct {
	name, path string
	err        error
}

func (b *Broken) Name() string  { return b.name }
func (b *Broken) About() string { return "Your plugin, " + b.path }
func (b *Broken) Part() Part    { return Part{Name: b.name, Label: b.name, Main: toolName} }
func (b *Broken) Keys() []Key   { return nil }

func (b *Broken) Apply(in *Input, _ *Effect) error {
	if len(in.Section(b.name)) == 0 {
		return nil
	}
	return fmt.Errorf("%s: %w", tilde(b.path, in.World.Home), b.err)
}

// ParseTool reads a tool's YAML.
func ParseTool(name string, b []byte) (*Tool, error) {
	type setting struct {
		Help, Label, Example, Choices, Then string
		Check, Missing                      string
		Sets                                yaml.Node
		Unsets                              []string
		Path                                bool
	}
	var file struct {
		About   string
		Keys    yaml.Node
		setting `yaml:",inline"`
	}
	if err := decodeStrict(b, &file); err != nil {
		return nil, err
	}
	t := &Tool{name: name, about: file.About}
	add := func(key string, s setting) error {
		vars := []string{s.Sets.Value}
		if s.Sets.Kind == yaml.SequenceNode {
			if err := s.Sets.Decode(&vars); err != nil {
				return err
			}
		}
		for _, v := range vars {
			switch {
			case v == "":
				return fmt.Errorf("say which variable it sets, as in `sets: HEROKU_APP`")
			case !IsVariable(v):
				return fmt.Errorf("sets: %q is not a variable name; use UPPER_CASE", v)
			case v == "PATH" || strings.HasPrefix(v, "COSWITCH_"):
				return fmt.Errorf("sets: %s cannot be set this way", v)
			}
		}
		for _, v := range s.Unsets {
			if !IsVariable(v) || v == "PATH" || strings.HasPrefix(v, "COSWITCH_") || slices.Contains(vars, v) {
				return fmt.Errorf("unsets: %q cannot be unset this way; name the variables the tool would listen to first", v)
			}
		}
		k := toolKey{vars: vars, unsets: s.Unsets, path: s.Path, choices: s.Choices, check: s.Check, missing: s.Missing}
		k.Key = Key{Name: key, Label: s.Label, Then: s.Then, Help: s.Help, Changes: strings.Join(vars, ", "), Vars: vars, Example: s.Example}
		k.Secret = slices.ContainsFunc(vars, LooksSecret)
		if k.Help == "" {
			k.Help = "sets " + k.Changes
		}
		if len(s.Unsets) > 0 {
			k.Changes += "; unsets " + strings.Join(s.Unsets, ", ")
		}
		if k.Example == "" {
			k.Example = "acme-dev"
		}
		t.keys = append(t.keys, k)
		return nil
	}
	if file.Keys.Kind == 0 {
		return t, add(toolName, file.setting)
	}
	if file.Sets.Kind != 0 {
		return nil, errors.New("use sets: for a tool with one setting, or keys: for one with several")
	}
	if file.Keys.Kind != yaml.MappingNode || len(file.Keys.Content) == 0 {
		return nil, errors.New("keys must be a map of settings, as in `keys: {project: {sets: ACME_PROJECT}}`")
	}
	for i := 0; i < len(file.Keys.Content); i += 2 {
		key := file.Keys.Content[i].Value
		if !plainName.MatchString(key) || strings.Contains(key, ".") {
			return nil, fmt.Errorf("%q cannot be a setting's name; use letters, digits, - and _", key)
		}
		var s setting
		one, err := yaml.Marshal(file.Keys.Content[i+1])
		if err != nil {
			return nil, err
		}
		if err := decodeStrict(one, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if err := add(key, s); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	return t, nil
}

// decodeStrict refuses a key it does not know: a misspelt one would otherwise do nothing, silently.
func decodeStrict(b []byte, into any) error {
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	err := d.Decode(into)
	var wrong *yaml.TypeError
	if errors.As(err, &wrong) { // yaml's words name Go types
		if m := unknownField.FindStringSubmatch(wrong.Errors[0]); m != nil {
			return fmt.Errorf("line %s: no plugin file has %q; it takes about, sets, unsets, help, example, choices, check, missing, path, label, then and keys", m[1], m[2])
		}
	}
	if errors.Is(err, io.EOF) {
		return errors.New("the file is empty; say which variable it sets, as in `sets: HEROKU_APP`")
	}
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	return nil
}

var unknownField = regexp.MustCompile(`^line (\d+): field (.+) not found in type`)

//go:embed tools/*.yaml
var toolFiles embed.FS

// builtinTools are the tools coswitch brings, in name order: the files of tools/.
func builtinTools() []Plugin {
	entries, err := toolFiles.ReadDir("tools")
	if err != nil {
		panic(err)
	}
	var out []Plugin
	for _, e := range entries {
		b, err := toolFiles.ReadFile("tools/" + e.Name())
		if err == nil {
			var t *Tool
			if t, err = ParseTool(strings.TrimSuffix(e.Name(), ".yaml"), b); err == nil {
				out = append(out, t)
				continue
			}
		}
		panic(fmt.Sprintf("tools/%s: %v", e.Name(), err)) // a test reads them all
	}
	return out
}

// Source says where a plugin comes from: "" for one coswitch brings, else its file.
func Source(p Plugin) string {
	switch p := p.(type) {
	case *Tool:
		return p.path
	case *External:
		return p.path
	case *Broken:
		return p.path
	}
	return ""
}

// WriteTool writes a new tool's file, refusing one that is there.
func WriteTool(path, about string, vars []string) error {
	sets := vars[0]
	if len(vars) > 1 {
		sets = "[" + strings.Join(vars, ", ") + "]"
	}
	text := "about: " + quoteYAML(about) + "\nsets: " + sets + "\n" +
		"# choices: a command that lists what it can be, one per line\n" +
		"# path: true        # when the value is a file or a folder, so that ~ works\n"
	if _, err := ParseTool("x", []byte(text)); err != nil {
		return err
	}
	return writeNew(path, text, 0o600)
}

func quoteYAML(s string) string {
	b, err := yaml.Marshal(s)
	if err != nil {
		return `""`
	}
	return strings.TrimSpace(string(b))
}

// WriteScript writes a new executable plugin's file, refusing one that is there.
func WriteScript(path, name string) error {
	return writeNew(path, strings.ReplaceAll(scriptPlugin, "@", strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || r == '.' {
			return '_'
		}
		return r
	}, name))), 0o700)
}

const scriptPlugin = `#!/bin/sh
# A coswitch plugin. It sets variables only, so ` + "`coswitch back` and `coswitch off`" + ` undo it.
case "$1" in
describe)
	# One line for each setting: its name, a tab, what it does.
	printf 'name\twhat this terminal should use\n'
	;;
choices)
	# What the setting in $2 can be, one per line. Leave it out if there is no list.
	;;
apply)
	# Each setting arrives as COSWITCH_<ITS NAME>. Print the variables the terminal needs.
	echo "@_NAME=$COSWITCH_NAME"
	;;
esac
`

func writeNew(path, text string, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
