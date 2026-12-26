package cli

import (
	"os"
	"path/filepath"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// bashSourcesRC says that a bash login shell ends up reading ~/.bashrc: its login file loads it, by
// itself or through ~/.profile, or is that very file.
func (a *app) bashSourcesRC() bool {
	rc, login := filepath.Join(a.home, ".bashrc"), a.bashLoginPath()
	if sameFile(rc, login) {
		return true
	}
	raw, err := os.ReadFile(login)
	if err != nil {
		return false
	}
	if terminal.Sources(string(raw), a.home, rc) {
		return true
	}
	profile := filepath.Join(a.home, ".profile")
	if login == profile || !terminal.Sources(string(raw), a.home, profile) {
		return false
	}
	raw, err = os.ReadFile(profile)
	return err == nil && terminal.Sources(string(raw), a.home, rc)
}
