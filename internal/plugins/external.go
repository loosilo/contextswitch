package plugins

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// External is a plugin the user wrote: an executable in ~/.config/coswitch/plugins, or coswitch-<name>
// on PATH, other than a copy of coswitch. It is asked three things:
//
//	<plugin> describe   prints one line per key: the key, a tab, what it does (optional)
//	<plugin> apply      gets its settings as COSWITCH_<KEY> variables and prints NAME=value lines
//	<plugin> choices KEY  prints what KEY can be, one per line, for pickers (optional)
//
// It sets variables only, so `coswitch back` and `coswitch off` undo it like any other plugin.
type External struct {
	name, path string
	once       sync.Once
	keys       []Key
	secret     map[[2]string]bool // a key and a value it was run with: whether that went into a secret's variable
}

func (e *External) told(key, value string) bool { _, ok := e.secret[[2]string{key, value}]; return ok }

func (e *External) leaks(key, value string) bool {
	secret, told := e.secret[[2]string{key, value}]
	return secret || !told
}

func (e *External) Name() string  { return e.name }
func (e *External) About() string { return "Your plugin, " + e.path }

// Part does not say which key leads: that would run the plugin. Registry.Main asks when it is needed.
func (e *External) Part() Part { return Part{Name: e.name, Label: e.name} }
func (e *External) Keys() []Key {
	e.once.Do(func() { e.keys = describe(e.path) })
	return e.keys
}

func (e *External) Apply(in *Input, out *Effect) error {
	settings := in.Section(e.name)
	if len(settings) == 0 {
		return nil
	}
	cmd := exec.Command(e.path, "apply")
	cmd.Env = os.Environ()
	for _, setting := range settings {
		cmd.Env = append(cmd.Env, "COSWITCH_"+envKey(setting.Key)+"="+setting.Value)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		why := strings.TrimSpace(stderr.String())
		var exited *exec.ExitError
		var path *fs.PathError
		switch {
		case why != "":
		case errors.As(err, &exited) && exited.ExitCode() >= 0:
			why = "it said nothing"
		case errors.As(err, &path): // it could not start
			why = path.Err.Error()
		default:
			why = err.Error()
		}
		return fmt.Errorf("plugin %s (%s) failed: %s", e.name, e.path, why)
	}
	secret := map[[2]string]bool{}
	from := e.name
	if len(settings) == 1 {
		from += "." + settings[0].Key
	}
	for i, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || !IsVariable(k) {
			// The line is not quoted: what a plugin prints is often a secret.
			return fmt.Errorf("plugin %s printed a line that is not NAME=value (line %d of its output)\nrun `%s apply` to see what it prints", e.name, i+1, terminal.Quote(e.path))
		}
		out.Set(k, v, from)
		for _, setting := range settings {
			if given := strings.TrimSpace(setting.Value); given != "" && LooksSecret(k) && strings.Contains(v, given) {
				secret[[2]string{setting.Key, setting.Value}] = true
			}
		}
	}
	if e.secret == nil {
		e.secret = map[[2]string]bool{}
	}
	for _, setting := range settings {
		at := [2]string{setting.Key, setting.Value}
		e.secret[at] = e.secret[at] || secret[at]
	}
	return nil
}

// Choices is what the plugin says a key can be. A plugin that does not answer has none to offer.
func (e *External) Choices(_ *Input, key string) ([]Choice, error) {
	b, err := exec.Command(e.path, "choices", key).Output()
	if err != nil {
		return nil, nil
	}
	return lines(b), nil
}

func envKey(k string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, k)
}

// FindUser lists the user's plugins: the tools written in YAML in dir, the executables there, then
// coswitch-<name> on PATH. A file that cannot be read is found too, as Broken.
func FindUser(dir string) (found []Plugin) {
	seen := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(globQuote(dir), "*.yaml"))
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".yaml")
		seen[name] = true
		b, err := os.ReadFile(path)
		if err == nil {
			var t *Tool
			if t, err = ParseTool(name, b); err == nil {
				t.path = path
				found = append(found, t)
				continue
			}
		}
		found = append(found, &Broken{name, path, err})
	}
	for _, p := range findExternal(dir) {
		if !seen[p.Name()] {
			found = append(found, p)
		}
	}
	return found
}

// globQuote is dir as a pattern that matches only it.
func globQuote(dir string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(dir)
}

// describing holds, for what coswitch runs to ask for its keys, the path that was run.
const describing = "_coswitch_describing"

// askedItself says whether this very program is what another coswitch is asking: a copy that could not be
// read to tell it apart. Looking for plugins itself, it would find itself and ask again, without end.
func askedItself() bool {
	asked, err := os.Stat(os.Getenv(describing))
	if err != nil {
		return false
	}
	path, err := os.Executable()
	if err != nil {
		return false
	}
	self, err := os.Stat(path)
	return err == nil && os.SameFile(asked, self)
}

// findExternal lists the executables in dir, then coswitch-<name> on PATH.
func findExternal(dir string) []Plugin {
	if askedItself() {
		return nil
	}
	found := map[string]string{}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if p := filepath.Join(dir, e.Name()); filepath.Ext(p) != ".yaml" && isExecutable(p) && !isCoswitch(p) {
				found[strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))] = p
			}
		}
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		matches, _ := filepath.Glob(filepath.Join(d, "coswitch-*"))
		for _, p := range matches {
			name := strings.TrimPrefix(filepath.Base(p), "coswitch-")
			if !plainName.MatchString(name) || strings.Contains(name, ".") {
				continue // another version of coswitch, say: only a file in dir is meant as a plugin
			}
			if _, ok := found[name]; !ok && isExecutable(p) && !isCoswitch(p) {
				found[name] = p
			}
		}
	}
	var names []string
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []Plugin
	for _, n := range names {
		out = append(out, &External{name: n, path: found[n]})
	}
	return out
}

// describe asks a plugin for its keys. A plugin whose describe command fails takes one key, value.
func describe(path string) []Key {
	cmd := exec.Command(path, "describe")
	cmd.Env = append(os.Environ(), describing+"="+path)
	b, err := cmd.Output()
	if err != nil {
		return []Key{{Name: "value", Help: "passed to the plugin as COSWITCH_VALUE"}}
	}
	var keys []Key
	for _, line := range strings.Split(string(b), "\n") {
		k, help, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if k != "" {
			keys = append(keys, Key{Name: k, Help: strings.TrimSpace(help), Changes: "what the plugin prints"})
		}
	}
	return keys
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	// A pipe or a device can be marked executable too, and reading one can wait for ever.
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// isCoswitch says whether an executable is coswitch itself, kept under another name: coswitch-old, say.
// Asked to describe itself as a plugin is, it would find itself and ask again, without end. The program
// is read, not run.
func isCoswitch(p string) bool {
	const module = "github.com/loosilo/contextswitch"
	info, err := buildinfo.ReadFile(p)
	if err != nil {
		return false
	}
	// Built from main.go itself, it has no package path, and lists this module among what it is made of.
	return info.Path == module+"/cmd/coswitch" || info.Path == "command-line-arguments" &&
		slices.ContainsFunc(info.Deps, func(d *debug.Module) bool { return d.Path == module })
}
