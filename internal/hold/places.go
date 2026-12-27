package hold

import (
	"os"
	"path/filepath"
	"strings"
)

// Place is a context and the real folder it belongs to.
type Place struct {
	Folder, Name string
}

// At finds the innermost named folder, and all contexts that belong to it.
func At(places []Place, dir string) (string, []string) {
	var folder string
	var names []string
	for _, p := range places {
		if dir != p.Folder && !strings.HasPrefix(dir, strings.TrimSuffix(p.Folder, "/")+"/") {
			continue
		}
		if len(p.Folder) > len(folder) {
			folder, names = p.Folder, nil
		}
		if folder == p.Folder {
			names = append(names, p.Name)
		}
	}
	return folder, names
}

// Directory resolves a folder the shell or git will enter, starting in a real directory.
func Directory(base, name, home string) string {
	switch {
	case name == "~":
		name = home
	case strings.HasPrefix(name, "~/"):
		name = home + name[1:]
	case !filepath.IsAbs(name):
		// Cleaning before resolving links can take a '..' to a different directory.
		name = base + "/" + name
	}
	dir, err := filepath.EvalSymlinks(name)
	if err != nil {
		return ""
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}
