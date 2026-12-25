package plugins

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// External is a plugin the user wrote: an executable in ~/.config/coswitch/plugins, or coswitch-<name>
// on PATH. It is asked two things:
//
//	<plugin> describe   prints one line per key: the key, a tab, what it does (optional)
//	<plugin> apply      gets its settings as COSWITCH_<KEY> variables and prints NAME=value lines
//
// It sets variables only, so `coswitch back` and `coswitch off` undo it like any other plugin.
type External struct {
	name, path string
	once       sync.Once
	keys       []Key
}

func (e *External) Name() string  { return e.name }
func (e *External) About() string { return "Your plugin, " + e.path }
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
	}
	return nil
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

// FindExternal lists the user's plugins: executables in dir, then coswitch-<name> on PATH.
func FindExternal(dir string) []Plugin {
	found := map[string]string{}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if p := filepath.Join(dir, e.Name()); isExecutable(p) {
				found[strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))] = p
			}
		}
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		matches, _ := filepath.Glob(filepath.Join(d, "coswitch-*"))
		for _, p := range matches {
			name := strings.TrimPrefix(filepath.Base(p), "coswitch-")
			if _, ok := found[name]; !ok && isExecutable(p) {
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
	b, err := exec.Command(path, "describe").Output()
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
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}
