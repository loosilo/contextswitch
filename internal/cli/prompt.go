// Whose prompt it is. coswitch puts a context's name in a prompt nobody has made their own; a prompt
// somebody has is left alone, and doctor says what would add the name to it.
package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/loosilo/contextswitch/internal/terminal"
)

type promptOwner int

const (
	noPrompt  promptOwner = iota // the shell's own
	ownPrompt                    // one the person's files set
	starship                     // these three write the prompt again each time
	p10k                         //
	ohMyPosh                     //
)

var (
	starshipUse = regexp.MustCompile(`\bstarship\b`)
	p10kUse     = regexp.MustCompile(`powerlevel(9|10)k|\bp10k\b`)
	ohMyPoshUse = regexp.MustCompile(`oh-my-posh`)
	themeUse    = regexp.MustCompile(`oh-my-zsh|oh-my-bash|bash[-_]it|prezto|zimfw|spaceship|liquidprompt|powerline|^\s*prompt\s+[a-z]`)
	promptSet   = regexp.MustCompile(`(^|[;&|{]|\bthen\b|\belse\b)\s*(export\s+|typeset\s+(-\S+\s+)*)?(PROMPT|PS1)\+?=`)
)

// startupLines is what the shell's startup files say, without comments and coswitch's own lines.
func (a *app) startupLines(shell string) []string {
	files := []string{a.rcPath(shell)}
	if shell == "zsh" {
		files = append(files, filepath.Join(filepath.Dir(a.rcPath(shell)), ".zprofile"))
	} else {
		files = append(files, a.bashLoginPath())
	}
	var lines []string
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "#") && !strings.HasSuffix(bare(line), mark) {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

func (a *app) promptOwner(shell string) promptOwner {
	lines := a.startupLines(shell)
	has := func(what *regexp.Regexp) bool {
		for _, line := range lines {
			if what.MatchString(line) {
				return true
			}
		}
		return false
	}
	switch {
	case has(starshipUse):
		return starship
	case has(p10kUse):
		return p10k
	case has(ohMyPoshUse):
		return ohMyPosh
	case has(themeUse):
		return ownPrompt
	}
	for _, line := range lines {
		// Debian and Ubuntu give every ~/.bashrc their prompt, which is nobody's own choice.
		if promptSet.MatchString(line) && !strings.Contains(line, "debian_chroot") {
			return ownPrompt
		}
	}
	return noPrompt
}

// showsName says that some file of the prompt already reads the context's name.
func (a *app) showsName(shell string) bool {
	rc, _ := os.ReadFile(a.rcPath(shell))
	for _, line := range strings.Split(string(rc), "\n") {
		// Written by coswitch or by hand, the coswitch line says it with --prompt.
		code, _, _ := strings.Cut(line, "#")
		if (isInitLine(line, shell) || terminal.IsShellInitLine(line, shell, a.home)) && strings.Contains(code, "--prompt") {
			return true
		}
	}
	lines := a.startupLines(shell)
	toml := os.Getenv("STARSHIP_CONFIG")
	if toml == "" {
		toml = filepath.Join(a.home, ".config", "starship.toml")
	}
	for _, path := range []string{toml, filepath.Join(filepath.Dir(a.rcPath(shell)), ".p10k.zsh")} {
		if raw, err := os.ReadFile(path); err == nil {
			lines = append(lines, strings.Split(string(raw), "\n")...)
		}
	}
	for _, line := range lines {
		if strings.Contains(line, "COSWITCH_PROMPT") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			return true
		}
	}
	return false
}

// promptTip is doctor's line for somebody with a prompt of their own that does not show the name.
// It is "" for everybody else.
func (a *app) promptTip(shell string) string {
	owner := a.promptOwner(shell)
	if owner == noPrompt || a.showsName(shell) {
		return ""
	}
	rc := a.short(a.rcPath(shell))
	switch owner {
	case starship:
		return `next: to show a context's name in your Starship prompt, add this to
      ~/.config/starship.toml (with a format of your own, put
      ${env_var.COSWITCH_PROMPT} in it):
    [env_var.COSWITCH_PROMPT]
    format = '\[$env_value\] '`
	case p10k:
		return `next: to show a context's name in Powerlevel10k, add this to ~/.p10k.zsh and
      put my_coswitch in POWERLEVEL9K_LEFT_PROMPT_ELEMENTS:
    function prompt_my_coswitch() {
      [[ -n $COSWITCH_PROMPT ]] && p10k segment -t "[$COSWITCH_PROMPT]"
    }`
	case ohMyPosh:
		return `next: to show a context's name in Oh My Posh, add this segment to your theme:
    { "type": "text", "style": "plain",
      "template": "{{ if .Env.COSWITCH_PROMPT }}[{{ .Env.COSWITCH_PROMPT }}] {{ end }}" }`
	}
	line := `    setopt PROMPT_SUBST
    PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT`
	if shell == "bash" {
		line = `    PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1`
	}
	return "next: your prompt is your own. To show a context's name in it, add this to\n" +
		"      " + rc + ", after what sets it:\n" + line
}
