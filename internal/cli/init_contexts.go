// Where the contexts file is kept: ~/.config/coswitch, or a folder the person names with --contexts,
// linked to from there. A symlink remembers the folder without shell variables or a second config
// format.
package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
)

const emptyContexts = "contexts: {}\n"

// ensureContextsFile makes an empty contexts file where there is none, so that doctor and edit have
// one to speak of. A file, or a link to one, is left as it is.
func (a *app) ensureContextsFile() error {
	if os.Getenv("COSWITCH_CONFIG") != "" {
		return nil
	}
	path := filepath.Join(config.Dir(a.home), "config.yaml")
	if _, err := os.Lstat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	_, err := createContexts(path)
	return err
}

// createContexts writes an empty contexts file, and never over one that is there.
func createContexts(path string) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return false, fmt.Errorf("create contexts folder %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("create contexts file %s: %w", path, err)
	}
	_, writeErr := f.WriteString(emptyContexts)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return false, fmt.Errorf("write contexts file %s: %w", path, err)
	}
	return true, nil
}

func (a *app) chooseContexts(answer string) error {
	if env := os.Getenv("COSWITCH_CONFIG"); env != "" {
		return fmt.Errorf("COSWITCH_CONFIG names the contexts file (%s); unset it to choose a folder with --contexts", a.short(env))
	}
	dir := strings.TrimSpace(answer)
	if dir == "" { // --contexts= is the folder it starts with
		dir = config.Dir(a.home)
	}
	for _, prefix := range []string{"~", "$HOME", "${HOME}"} {
		if dir == prefix {
			dir = a.home
			break
		}
		if strings.HasPrefix(dir, prefix+"/") {
			dir = filepath.Join(a.home, dir[len(prefix)+1:])
			break
		}
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("contexts folder %q must be an absolute path; use ~/%s or an absolute path and run coswitch init again", dir, dir)
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read contexts folder %s: %w", dir, err)
	}
	ext := strings.ToLower(filepath.Ext(dir))
	if ext == ".yaml" || ext == ".yml" || (err == nil && !info.IsDir()) {
		dir = filepath.Dir(dir)
	}
	path := filepath.Join(dir, "config.yaml")
	link := filepath.Join(config.Dir(a.home), "config.yaml")

	// What is used now is replaced only when nothing is lost: there is nothing, it is the same file,
	// the person has moved it away, or nothing was ever written in it.
	_, linkErr := os.Lstat(link)
	if linkErr != nil && !os.IsNotExist(linkErr) {
		return fmt.Errorf("read %s: %w", link, linkErr)
	}
	old, oldErr := os.ReadFile(link)
	if linkErr == nil && oldErr != nil && !os.IsNotExist(oldErr) {
		return fmt.Errorf("read contexts file %s: %w", link, oldErr)
	}
	same := path == link || sameFile(link, path)
	if linkErr == nil && oldErr == nil && !same && string(old) != emptyContexts {
		held, err := filepath.EvalSymlinks(link)
		if err != nil {
			return fmt.Errorf("read contexts file %s: %w", link, err)
		}
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("your contexts are in %s, and %s is there too; keep one of them at %s, move the other away and run this again", a.short(held), a.short(path), a.short(path))
		}
		return fmt.Errorf("your contexts are in %s; move them, then run this again:\n  mkdir -p %s && mv %s %s", a.short(held), shellWord(dir), shellWord(held), shellWord(path))
	}

	created, err := createContexts(path)
	if err != nil {
		return err
	}
	if _, err := config.Load(path); err != nil {
		return fmt.Errorf("read contexts file %s: %w", path, err)
	}
	linked := false
	if path != link && !(linkErr == nil && sameFile(link, path)) {
		if err := replaceLink(link, path); err != nil {
			return fmt.Errorf("remember contexts file (file kept at %s): %w", path, err)
		}
		linked = true
	}
	if created {
		fmt.Fprintf(a.stderr, "%s: created contexts file\n", a.short(path))
	} else {
		fmt.Fprintf(a.stderr, "%s: using existing contexts file\n", a.short(path))
	}
	if linked {
		fmt.Fprintf(a.stderr, "%s: linked to %s\n", a.short(link), a.short(path))
	}
	return nil
}

// replaceLink points link at target, leaving what was there until the new link is in its place.
func replaceLink(link, target string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		return err
	}
	staged := fmt.Sprintf("%s.%d", link, os.Getpid())
	if err := os.Symlink(target, staged); err != nil {
		return err
	}
	if err := os.Rename(staged, link); err != nil {
		return errors.Join(err, os.Remove(staged))
	}
	return nil
}
