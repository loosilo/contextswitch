package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Versions puts an installed language version first on PATH. It finds what version managers
// already installed; it never installs anything.
type Versions struct{}

func (Versions) Name() string { return "versions" }
func (Versions) About() string {
	return "Language versions, from what pyenv, uv, mise, nvm, fnm or Homebrew installed"
}
func (Versions) Keys() []Key {
	return []Key{
		{Name: "python", Help: "newest installed Python matching this version", Changes: "PATH", Example: `"3.11"`},
		{Name: "node", Help: "newest installed Node.js matching this version", Changes: "PATH", Example: `"20"`},
		{Name: "go", Help: "newest installed Go matching this version", Changes: "PATH", Example: `"1.26"`},
	}
}

func (v Versions) Apply(in *Input, out *Effect) error {
	for _, lang := range []string{"python", "node", "go"} {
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
			return fmt.Errorf("versions.%s: %s is not installed (%s)", lang, want, msg)
		}
		out.PathFirst(got.Bin, "versions."+lang)
		out.Note("versions."+lang, got.Version+" ("+got.By+")")
	}
	return nil
}

// Venv activates a Python virtual environment, as its bin/activate would.
type Venv struct{}

func (Venv) Name() string  { return "venv" }
func (Venv) About() string { return "A Python virtual environment" }
func (Venv) Keys() []Key {
	return []Key{{Name: "path", Help: "virtual environment to activate", Changes: "VIRTUAL_ENV, PATH", Example: "~/.venvs/api"}}
}

func (Venv) Apply(in *Input, out *Effect) error {
	venv := in.Get("venv", "path")
	if venv == "" {
		return nil
	}
	dir := expandHome(venv, in.World.Home)
	if _, err := os.Stat(filepath.Join(dir, "bin", "activate")); err != nil {
		return fmt.Errorf("venv.path: %s is not a virtual environment (no bin/activate)", venv)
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
	Bin     string
	By      string // the tool that installed it
}

// Installed lists a language's installed versions, newest first.
func Installed(lang, home string) []Install {
	brew := os.Getenv("HOMEBREW_PREFIX")
	if brew == "" {
		brew = "/opt/homebrew"
	}
	mise := os.Getenv("MISE_DATA_DIR")
	if mise == "" {
		mise = filepath.Join(home, ".local/share/mise")
	}
	type place struct{ glob, by, bin string }
	var places []place
	switch lang {
	case "python":
		places = []place{
			{filepath.Join(home, ".pyenv/versions/*"), "pyenv", "bin"},
			{filepath.Join(home, ".local/share/uv/python/cpython-*"), "uv", "bin"},
			{filepath.Join(mise, "installs/python/*"), "mise", "bin"},
			{filepath.Join(brew, "opt/python@*"), "Homebrew", "libexec/bin"},
		}
	case "node":
		places = []place{
			{filepath.Join(home, ".nvm/versions/node/v*"), "nvm", "bin"},
			{filepath.Join(home, ".local/share/fnm/node-versions/v*"), "fnm", "installation/bin"},
			{filepath.Join(mise, "installs/node/*"), "mise", "bin"},
			{filepath.Join(brew, "opt/node@*"), "Homebrew", "bin"},
		}
	case "go":
		places = []place{
			{filepath.Join(home, "sdk/go*"), "go install", "bin"},
			{filepath.Join(mise, "installs/go/*"), "mise", "bin"},
			{filepath.Join(brew, "opt/go@*"), "Homebrew", "bin"},
		}
	}
	var out []Install
	for _, p := range places {
		dirs, _ := filepath.Glob(p.glob)
		for _, d := range dirs {
			bin := filepath.Join(d, p.bin)
			if fi, err := os.Stat(bin); err != nil || !fi.IsDir() {
				continue
			}
			v := versionOf(filepath.Base(d))
			if v == "" {
				continue
			}
			out = append(out, Install{v, bin, p.by})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return newer(out[i].Version, out[j].Version) })
	return out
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

func expandHome(p, home string) string {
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
