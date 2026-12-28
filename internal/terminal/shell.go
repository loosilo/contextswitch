package terminal

import (
	_ "embed"
	"fmt"
	"strings"
)

// Code is the shell code that makes the changes, for zsh and bash.
func Code(changes []Change) string {
	var b strings.Builder
	for _, c := range changes {
		if c.New == nil {
			fmt.Fprintf(&b, "unset %s\n", c.Name)
		} else {
			fmt.Fprintf(&b, "export %s=%s\n", c.Name, Quote(*c.New))
		}
	}
	return b.String()
}

// Quote makes any value one single-quoted shell word.
func Quote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// Init is the shell integration. A process cannot change its parent shell's variables, so one
// function wraps the binary: what the binary writes to file descriptor 3 is shell code for this
// terminal, and everything else passes through. Nothing touches the disk, and nothing runs on cd.
// Before each prompt, a context that has expired switches back. Tab completes names (tab.go).
func Init(shell string) (string, error) {
	switch shell {
	case "zsh":
		return fmt.Sprintf(wrapper, "zsh") + zshHook + holdCommon + holdZsh + zshTab, nil
	case "bash":
		return fmt.Sprintf(wrapper, "bash") + bashHook + holdCommon + holdBash + bashTab, nil
	}
	return "", fmt.Errorf("coswitch works with zsh and bash, not %q", shell)
}

// PromptCode puts the context's name before the prompt: "[client-a] " while a terminal has one, and
// nothing otherwise. Only an interactive shell is touched (scripts test PS1 to tell which they are), and
// a prompt that names COSWITCH_PROMPT already is left alone, so reading the startup file twice adds nothing.
func PromptCode(shell string) string {
	if shell == "zsh" {
		return zshPrompt
	}
	return bashPrompt
}

const zshPrompt = `if [[ -o interactive && $PROMPT != *COSWITCH_PROMPT* ]]; then
  setopt prompt_subst
  PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT
fi
`

const bashPrompt = `case $- in *i*)
  case ${PS1-} in *COSWITCH_PROMPT*) ;; *) PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'${PS1-} ;; esac ;;
esac
`

// The shell code carries secrets. Tracing must stay off through both its capture and its evaluation.
const wrapper = `coswitch() {
  local __cs_code __cs_rc __cs_trace=
  case $- in *x*) __cs_trace=1; set +x ;; esac
  { __cs_code="$(COSWITCH_SHELL=%s COSWITCH_PID=$$ COSWITCH_HOLD_SHELL=${_coswitch_hold_loaded-} command coswitch "$@" 3>&1 1>&4 4>&-)"; __cs_rc=$?; } 4>&1
  if [ -n "$__cs_code" ]; then
    case "${1-} ${2-}" in
      'hold switch') eval "$__cs_code" || __cs_rc=1 ;;
      *) eval "$__cs_code" ;;
    esac
  fi
  # An update brings hold switched off. Somebody typing to coswitch is asked once whether to turn it on.
  if [ $__cs_rc = 0 ] && [ -n "${_coswitch_hold_loaded-}" ] && [ -t 0 ] && [ -t 1 ] && [ -t 2 ] &&
    [ ! -e "${XDG_STATE_HOME:-$HOME/.local/state}/coswitch/hold-enabled" ] && _coswitch_hold_typed "$@"; then
    COSWITCH_HOLD_SHELL=1 command coswitch hold offer "$@"
  fi
  [ -n "$__cs_trace" ] && set -x
  return $__cs_rc
}
`

const zshHook = `zmodload zsh/datetime 2>/dev/null
_coswitch_expire() {
  [[ -n ${COSWITCH_EXPIRES-} ]] && (( EPOCHSECONDS >= COSWITCH_EXPIRES )) && coswitch back --expired
}
autoload -Uz add-zsh-hook && add-zsh-hook precmd _coswitch_expire
`

// The hook succeeds when there is nothing to do: in a shell with set -e, a failure at the prompt ends it.
const bashHook = `_coswitch_expire() {
  if [ -n "${COSWITCH_EXPIRES-}" ] && [ "$(date +%s)" -ge "$COSWITCH_EXPIRES" ]; then
    coswitch back --expired || :
  fi
}
case "${PROMPT_COMMAND[*]-}" in
  *_coswitch_expire*) ;;
  *) PROMPT_COMMAND="_coswitch_expire${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
esac
`

//go:embed hold.sh
var holdCommon string

//go:embed hold.zsh
var holdZsh string

//go:embed hold.bash
var holdBash string
