package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/loosilo/contextswitch/internal/plugins"
)

// view is a screen as it is drawn: the last look at it, as coswitch takes at whatever it writes. What is
// cut or wrapped to fit is hidden before that, where it is drawn: half a password is not told from a path.
func view(content string) tea.View { return tea.NewView(plugins.HideInText(content)) }
