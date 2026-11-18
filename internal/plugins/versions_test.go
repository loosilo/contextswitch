package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMissingVersionNamesSearchPaths(t *testing.T) {
	t.Setenv("HOMEBREW_PREFIX", "")
	w := world(t)
	t.Setenv("MISE_DATA_DIR", filepath.Join(w.Home, "mise"))
	for _, lang := range []string{"python", "node", "go"} {
		err := (Versions{}).Apply(input(w, map[string]string{"versions." + lang: "999.0"}), &Effect{})
		if err == nil {
			t.Fatal("missing version succeeded")
		}
		for _, prefix := range []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew", w.Home} {
			if !strings.Contains(err.Error(), prefix) {
				t.Errorf("%s: missing search path %s in %v", lang, prefix, err)
			}
		}
	}
}

func TestInstalledHomebrewVersions(t *testing.T) {
	original := defaultHomebrewPrefixes
	t.Cleanup(func() { defaultHomebrewPrefixes = original })
	defaultHomebrewPrefixes = []string{t.TempDir(), t.TempDir(), t.TempDir()}
	home := t.TempDir()
	t.Setenv("MISE_DATA_DIR", filepath.Join(home, "mise"))
	for _, lang := range []struct {
		name, version string
		bins          []string
	}{
		{"python", "3.12", []string{"libexec/bin", "bin"}},
		{"node", "20.1", []string{"bin"}},
		{"go", "1.26", []string{"bin"}},
	} {
		t.Run(lang.name, func(t *testing.T) {
			keg := func(prefix string) []string {
				var dirs []string
				for _, b := range lang.bins {
					dir := filepath.Join(prefix, "opt", lang.name+"@"+lang.version, b)
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
					dirs = append(dirs, dir)
				}
				return dirs
			}
			var wants []Install
			for _, prefix := range defaultHomebrewPrefixes {
				wants = append(wants, Install{lang.version, keg(prefix), "Homebrew"})
			}
			t.Setenv("HOMEBREW_PREFIX", "")
			if got := Installed(lang.name, home); !reflect.DeepEqual(got, wants) {
				t.Errorf("Installed = %v; want %v", got, wants)
			}
			override := t.TempDir()
			dirs := keg(override)
			t.Setenv("HOMEBREW_PREFIX", override)
			if got := Installed(lang.name, home); len(got) != 1 || !reflect.DeepEqual(got[0].Bins, dirs) {
				t.Fatalf("explicit prefix: Installed = %v", got)
			}
		})
	}
}

// Homebrew's python@3.11 keeps python and pip in libexec/bin, but python3 and python3.11 in bin.
func TestHomebrewPythonRunsTheSelectedVersionAsPythonAndPython3(t *testing.T) {
	w := world(t)
	prefix := filepath.Join(w.Home, "brew")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	t.Setenv("MISE_DATA_DIR", filepath.Join(w.Home, "mise"))
	executable := func(dir, name string) string {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	keg := filepath.Join(prefix, "opt", "python@3.11")
	want := map[string]string{
		"python":  executable(filepath.Join(keg, "libexec", "bin"), "python"),
		"python3": executable(filepath.Join(keg, "bin"), "python3"),
	}
	newest := executable(filepath.Join(prefix, "bin"), "python3")

	var e Effect
	if err := (Versions{}).Apply(input(w, map[string]string{"versions.python": "3.11"}), &e); err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, d := range e.Path {
		dirs = append(dirs, d.Path)
	}
	t.Setenv("PATH", strings.Join(append(dirs, filepath.Dir(newest)), string(os.PathListSeparator)))
	for name, path := range want {
		got, err := exec.LookPath(name)
		if err != nil || got != path {
			t.Errorf("%s runs %s (%v); want %s", name, got, err, path)
		}
	}
}

func TestMissingVersionListsSearchPlacesOnSeparateLines(t *testing.T) {
	w := world(t)
	t.Setenv("HOMEBREW_PREFIX", filepath.Join(w.Home, "brew"))
	err := (Versions{}).Apply(input(w, map[string]string{"versions.python": "999"}), &Effect{})
	if err == nil {
		t.Fatal("missing version succeeded")
	}
	for _, p := range versionPlaces("python", w.Home) {
		line := "\n  " + filepath.Join(p.glob, p.bins[0]) + "\n"
		if !strings.Contains(err.Error()+"\n", line) {
			t.Errorf("missing separate search line %q in %v", line, err)
		}
	}
}
