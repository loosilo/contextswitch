package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// Versions puts an installed language version first on PATH. It finds what version managers
// already installed; it never installs anything.
type Versions struct{}

func (Versions) Name() string { return "versions" }
func (Versions) About() string {
	return "Language versions, from what pyenv, uv, mise, nvm, fnm or Homebrew installed"
}
func (Versions) Part() Part { return Part{Name: "versions", Label: "versions", Each: true} }
func (Versions) Keys() []Key {
	return []Key{
		{Name: "python", Label: "python", Help: "newest installed Python matching this version", Changes: "PATH", Example: `"3.11"`},
		{Name: "node", Label: "node", Help: "newest installed Node.js matching this version", Changes: "PATH", Example: `"20"`},
		{Name: "go", Label: "go", Help: "newest installed Go matching this version", Changes: "PATH", Example: `"1.26"`},
	}
}

func (v Versions) Apply(in *Input, out *Effect) error {
	for _, k := range v.Keys() {
		lang := k.Name
		want := in.Get("versions", lang)
		if want == "" {
			continue
		}
		all := Installed(lang, in.World.Home)
		got := Match(all, want)
		if got == nil {
			var have []string
			for _, i := range all {
				have = append(have, i.Version)
			}
			msg := "none is installed"
			if len(have) > 0 {
				msg = "installed: " + strings.Join(have, ", ")
			}
			var searched []string
			for _, p := range versionPlaces(lang, in.World.Home) {
				searched = append(searched, filepath.Join(p.glob, p.bins[0]))
			}
			other := "pick an installed one with `coswitch set " + lang + "`"
			if context := in.savedIn("versions." + lang); context != "" {
				other = "change the saved value with `coswitch edit " + context + "`"
			}
			return fmt.Errorf("versions.%s: %s is not installed (%s)\nlooked in:\n  %s\ninstall it, or %s", lang, in.Shown("versions."+lang), msg, strings.Join(searched, "\n  "), other)
		}
		for _, bin := range got.Bins {
			out.PathFirst(bin, "versions."+lang)
		}
		if in.secret("versions." + lang) {
			continue // the version found starts with the value
		}
		out.Note("versions."+lang, got.Version+" ("+got.By+")")
	}
	return nil
}

// Venv activates a Python virtual environment, as its bin/activate would.
type Venv struct{}

func (Venv) Name() string  { return "venv" }
func (Venv) About() string { return "A Python virtual environment" }
func (Venv) Keys() []Key {
	return []Key{{Name: "path", Help: "virtual environment to activate", Changes: "VIRTUAL_ENV, PATH", Vars: []string{"VIRTUAL_ENV"}, Example: "~/.venvs/api"}}
}

func (Venv) Apply(in *Input, out *Effect) error {
	venv := in.Get("venv", "path")
	if venv == "" {
		return nil
	}
	dir := ExpandHome(venv, in.World.Home)
	if _, err := os.Stat(filepath.Join(dir, "bin", "activate")); err != nil {
		if in.secret("venv.path") {
			return fmt.Errorf("venv.path: %s is not a virtual environment (no bin/activate)\n%s", Mask, in.repair("venv.path", "`coswitch set venv.path=PATH` takes the folder of one"))
		}
		quoted := terminal.Quote(venv)
		if rest, ok := strings.CutPrefix(venv, "~/"); ok {
			quoted = "~/" + terminal.Quote(rest)
		}
		return fmt.Errorf("venv.path: %s is not a virtual environment (no bin/activate)\ncreate it with `python3 -m venv %s`", venv, quoted)
	}
	out.Set("VIRTUAL_ENV", dir, "venv.path")
	out.PathFirst(filepath.Join(dir, "bin"), "venv.path")
	return nil
}

func (Versions) Choices(in *Input, key string) ([]Choice, error) {
	var out []Choice
	for _, i := range Installed(key, in.World.Home) {
		out = append(out, Choice{i.Version, i.By})
	}
	return out, nil
}

// Install is one installed version of a language.
type Install struct {
	Version string
	Bins    []string // where its commands are, put first on PATH in this order
	By      string   // the tool that installed it
}

// Installed lists a language's installed versions, newest first.
func Installed(lang, home string) []Install {
	places := versionPlaces(lang, home)
	var out []Install
	for _, p := range places {
		dirs, _ := filepath.Glob(p.glob)
	dirs:
		for _, d := range dirs {
			var bins []string
			for _, b := range p.bins {
				bin := filepath.Join(d, b)
				if fi, err := os.Stat(bin); err != nil || !fi.IsDir() {
					continue dirs
				}
				bins = append(bins, bin)
			}
			v := versionOf(filepath.Base(d))
			if v == "" {
				continue
			}
			out = append(out, Install{v, bins, p.by})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return newer(out[i].Version, out[j].Version) })
	return out
}

var defaultHomebrewPrefixes = []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"}

type versionPlace struct {
	glob, by string
	bins     []string
}

func versionPlaces(lang, home string) []versionPlace {
	mise := os.Getenv("MISE_DATA_DIR")
	if mise == "" {
		mise = filepath.Join(home, ".local/share/mise")
	}
	var places []versionPlace
	switch lang {
	case "python":
		places = []versionPlace{
			{filepath.Join(home, ".pyenv/versions/*"), "pyenv", []string{"bin"}},
			{filepath.Join(home, ".local/share/uv/python/cpython-*"), "uv", []string{"bin"}},
			{filepath.Join(mise, "installs/python/*"), "mise", []string{"bin"}},
		}
	case "node":
		places = []versionPlace{
			{filepath.Join(home, ".nvm/versions/node/v*"), "nvm", []string{"bin"}},
			{filepath.Join(home, ".local/share/fnm/node-versions/v*"), "fnm", []string{"installation/bin"}},
			{filepath.Join(mise, "installs/node/*"), "mise", []string{"bin"}},
		}
	case "go":
		places = []versionPlace{
			{filepath.Join(home, "sdk/go*"), "go install", []string{"bin"}},
			{filepath.Join(mise, "installs/go/*"), "mise", []string{"bin"}},
		}
	}
	prefixes := defaultHomebrewPrefixes
	if prefix := os.Getenv("HOMEBREW_PREFIX"); prefix != "" {
		prefixes = []string{prefix}
	}
	bins := []string{"bin"}
	if lang == "python" {
		// Homebrew keeps the unversioned python and pip in libexec/bin, but python3 in bin.
		bins = []string{"libexec/bin", "bin"}
	}
	if lang == "python" || lang == "node" || lang == "go" {
		for _, prefix := range prefixes {
			places = append(places, versionPlace{filepath.Join(prefix, "opt", lang+"@*"), "Homebrew", bins})
		}
	}
	return places
}

// versionOf reads the version in a directory name: "v20.11.1", "python@3.12",
// "cpython-3.12.4-macos-aarch64-none", "go1.26.2".
func versionOf(name string) string {
	if _, after, ok := strings.Cut(name, "@"); ok {
		name = after
	}
	name = strings.TrimPrefix(name, "cpython-")
	name = strings.TrimPrefix(name, "go")
	name = strings.TrimPrefix(name, "v")
	name, _, _ = strings.Cut(name, "-")
	if name == "" || name[0] < '0' || name[0] > '9' {
		return ""
	}
	return name
}

// Match returns the newest install whose version is want or starts with want and a dot.
func Match(all []Install, want string) *Install {
	want = strings.TrimPrefix(want, "v")
	for i := range all {
		if all[i].Version == want || strings.HasPrefix(all[i].Version, want+".") {
			return &all[i]
		}
	}
	return nil
}

func newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, errx := strconv.Atoi(pa[i])
		y, erry := strconv.Atoi(pb[i])
		if errx != nil || erry != nil {
			if pa[i] != pb[i] {
				return pa[i] > pb[i]
			}
			continue
		}
		if x != y {
			return x > y
		}
	}
	return len(pa) > len(pb)
}

// ExpandHome is a path with ~ filled in.
func ExpandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}

func lines(b []byte) []Choice {
	var out []Choice
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, Choice{Value: l})
		}
	}
	return out
}
