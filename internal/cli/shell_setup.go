package cli

import (
	"os"

	"github.com/loosilo/contextswitch/internal/terminal"
)

func (a *app) bashSourcesRC() bool {
	raw, err := os.ReadFile(a.bashLoginPath())
	if err != nil {
		return false
	}
	return terminal.BashSourcesRC(string(raw), a.home)
}
