package plugins

import (
	"os"
	"path/filepath"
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
	for _, lang := range []struct{ name, version, bin string }{
		{"python", "3.12", "libexec/bin"},
		{"node", "20.1", "bin"},
		{"go", "1.26", "bin"},
	} {
		t.Run(lang.name, func(t *testing.T) {
			for _, prefix := range defaultHomebrewPrefixes {
				dir := filepath.Join(prefix, "opt", lang.name+"@"+lang.version, lang.bin)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("HOMEBREW_PREFIX", "")
			got := Installed(lang.name, home)
			if len(got) != len(defaultHomebrewPrefixes) {
				t.Fatalf("Installed = %v", got)
			}
			for i, prefix := range defaultHomebrewPrefixes {
				want := Install{lang.version, filepath.Join(prefix, "opt", lang.name+"@"+lang.version, lang.bin), "Homebrew"}
				if got[i] != want {
					t.Errorf("Installed[%d] = %v; want %v", i, got[i], want)
				}
			}
			override := t.TempDir()
			dir := filepath.Join(override, "opt", lang.name+"@"+lang.version, lang.bin)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOMEBREW_PREFIX", override)
			got = Installed(lang.name, home)
			if len(got) != 1 || got[0].Bin != dir {
				t.Fatalf("explicit prefix: Installed = %v", got)
			}
		})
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
		line := "\n  " + filepath.Join(p.glob, p.bin) + "\n"
		if !strings.Contains(err.Error()+"\n", line) {
			t.Errorf("missing separate search line %q in %v", line, err)
		}
	}
}
