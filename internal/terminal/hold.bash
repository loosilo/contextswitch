_coswitch_hold_pwd_real() { pwd -P; }

# The probe writes its process number, then its answer up to a NUL. Two seconds for each; after one that
# did not answer, nothing more is asked about the same line.
_coswitch_hold_bash_receive() {
  local pid=''
  if ! IFS= read -r -t 2 pid || ! IFS= read -r -d '' -t 2 _coswitch_hold_packet; then
    [[ $pid =~ ^[1-9][0-9]*$ ]] && _coswitch_hold_stop_probe "$pid"
    _coswitch_hold_bash_dead=1
    return 1
  fi
}

# Bash before 4.4 does not tell the number of a process started this way, so the probe says its own.
_coswitch_hold_query() {
  _coswitch_hold_bash_receive < <(
    COSWITCH_HOLD_SHELL=1 COSWITCH_HOLD_PROBE=1 COSWITCH_PID=$$ \
      exec /bin/sh -c 'printf "%s\n" "$$"; exec coswitch "$@"' coswitch hold "$@" \
      < <(printf '%s' "$_coswitch_hold_line") 2>/dev/null
  )
}

# A hook added to PROMPT_COMMAND after coswitch runs while the trap is armed. Nobody typed it.
_coswitch_hold_bash_hook() {
  local nl=$'\n' all sep IFS=$'\n' # the elements of an array are joined as lines
  all=$nl${PROMPT_COMMAND[*]-}$nl
  for sep in ';' '&&' '||'; do all=${all//"$sep"/$nl}; done
  while [[ $all == *"$nl "* ]]; do all=${all//"$nl "/$nl}; done
  for sep in 'then ' 'do ' 'else ' '{ ' '! '; do all=${all//"$nl$sep"/$nl}; done
  while [[ $all == *" $nl"* ]]; do all=${all//" $nl"/$nl}; done
  [[ $all == *"$nl$1$nl"* ]]
}

# Typed at the prompt, alone on its line: not by a script, a function, a startup file or a longer line.
# The words are those coswitch was given.
_coswitch_hold_typed() {
  (( ${#FUNCNAME[@]} == 2 )) && [[ -o history ]] || return 1
  local line number word alias_is
  line=$(HISTTIMEFORMAT= builtin history 1)
  line=${line#"${line%%[!\ ]*}"} # its number, a star on a line that was edited, and the line
  number=${line%%[!0-9]*}
  # HISTCMD tells a typed command from what PROMPT_COMMAND runs. From Bash 5.1 a typed one has the number
  # of the last line in the history and a hook the one after; before that a hook has 1, a typed one more.
  if (( BASH_VERSINFO[0] * 100 + BASH_VERSINFO[1] >= 501 )); then
    [[ $HISTCMD == "$number" ]] || return 1
  else
    (( HISTCMD > 1 )) || return 1
  fi
  line=${line#"$number"}
  line=${line#\*}
  line=${line#"${line%%[![:space:]]*}"}
  word=${line%%[[:space:]]*}
  alias_is=$(alias -- "$word" 2>/dev/null)
  _coswitch_hold_asked "$line" "${alias_is#*=}" "$@"
}

# Returns 0 when the command may run.
_coswitch_hold_bash_ask() {
  local _coswitch_hold_line=$1 _coswitch_hold_packet=''
  local _coswitch_hold_key _coswitch_hold_revision _coswitch_hold_text mode=plain
  local -a _coswitch_hold_choices
  [[ ${PROMPT_COMMAND[*]-} == *_coswitch_hold_bash_start* ]] || return 0
  [[ -z ${_coswitch_hold_bash_no-} ]] || return 1
  shopt -q extdebug && _coswitch_hold_enabled || return 0
  [[ -z ${_coswitch_hold_bash_switched-} ]] || return 0
  [[ $_coswitch_hold_mode != commits ]] || _coswitch_hold_may_commit "$1" || return 0
  ! _coswitch_hold_bash_hook "$1" || return 0
  # A line that has been told a commit was not checked does not wait for git again, over another commit in
  # the same folder.
  if [[ ${_coswitch_hold_bash_unchecked-} == "$PWD" ]]; then
    case " $1 " in *[\ /]'git commit '*) return 0 ;; esac
  fi
  if [[ -n ${_coswitch_hold_blind-} ]]; then
    # The folders could not be read at the prompt. A line that matters has them looked at again.
    _coswitch_hold_looks "$1" || return 0
    local located=2
    if [[ -z ${_coswitch_hold_bash_told-} ]]; then
      located=0
      _coswitch_hold_locate 0 "$1" || located=$?
    fi
    if (( located == 2 )); then
      ! _coswitch_hold_unchecked "$1" 1 || _coswitch_hold_bash_say
      return 0
    fi
    (( located == 0 )) && [[ $_coswitch_hold_where == wrong ]] || return 0
  fi
  [[ -z ${NO_COLOR-} && ${TERM-} != dumb ]] && mode=color
  # After a probe that did not answer, a commit later on the same line is still said.
  if [[ -z ${_coswitch_hold_bash_dead-} ]] &&
     _coswitch_hold_query ask bash "${COLUMNS:-80}" "$mode" ${_coswitch_hold_quiet[@]+"${_coswitch_hold_quiet[@]}"}; then
    if _coswitch_hold_decode && _coswitch_hold_enabled; then
      local before=${COSWITCH_CONTEXT-}
      if _coswitch_hold_answer_line; then
        if [[ ${COSWITCH_CONTEXT-} != "$before" ]]; then
          _coswitch_hold_bash_switched=1
        fi
      else
        _coswitch_hold_bash_no=1
        return 1
      fi
    elif _coswitch_hold_unchecked "$1"; then
      _coswitch_hold_bash_say
    fi
  elif _coswitch_hold_unchecked "$1" 1; then
    _coswitch_hold_bash_say
  fi
  return 0
}

# Says each kind of thing once for a line, however many commands it has.
_coswitch_hold_bash_say() {
  case $_coswitch_hold_notice in *'this commit'*) _coswitch_hold_bash_unchecked=$PWD ;; esac
  case ${_coswitch_hold_bash_told-} in *"$_coswitch_hold_notice"*) return ;; esac
  printf '%s\n' "$_coswitch_hold_notice" >/dev/tty
  _coswitch_hold_bash_told+=$_coswitch_hold_notice
}

_coswitch_hold_bash_before() {
  # The first command of PROMPT_COMMAND restores the user's trap before the prompt runs.
  [[ $1 != 'eval "$_coswitch_hold_bash_start"' && $1 != '_coswitch_hold_bash_prompt=1 _coswitch_hold_bash_status=$?' &&
     -z ${_coswitch_hold_bash_prompt-} && ${#FUNCNAME[@]} == 1 &&
     ${BASH_SUBSHELL:-0} == 0 && -z ${COMP_LINE-}${READLINE_LINE+x} && -z ${BASH_SOURCE[1]-} ]] || return 0
  # In a shell that stops at the first failure, a command that is not run would close the terminal.
  local strict=
  case $- in *e*) strict=1; set +e ;; esac
  if _coswitch_hold_bash_ask "$1"; then
    [[ -z $strict ]] || set -e
    return 0
  fi
  [[ -z $strict ]] || _coswitch_hold_bash_lenient=1 # until the prompt is back
  return 1
}

_coswitch_hold_bash_reset() {
  if [[ -n ${_coswitch_hold_bash_armed-} ]]; then
    [[ -n $_coswitch_hold_bash_extdebug ]] || shopt -u extdebug
    _coswitch_hold_bash_armed=
  fi
  _coswitch_hold_bash_no= _coswitch_hold_bash_switched= _coswitch_hold_bash_dead= _coswitch_hold_bash_unchecked= _coswitch_hold_bash_told=
  if [[ -n ${_coswitch_hold_bash_lenient-} ]]; then
    _coswitch_hold_bash_lenient=
    set -e
  fi
  # Hand the exit status to the prompt code that was there before us, unless that would end the shell.
  case $- in *e*) return 0 ;; esac
  return "$1"
}

# Called before the person's own trap action, which may read $? and $_ as the command before left them.
_coswitch_hold_bash_keep() {
  local status=$?
  _coswitch_hold_bash_last=$1
  case $- in *e*) return 0 ;; esac
  return "$status"
}

# Never inside a function, where the person's DEBUG trap cannot be read and one set may not last. Nor
# once the hook that takes the trap away again is gone.
_coswitch_hold_bash_prepare() {
  (( ${#FUNCNAME[@]} == 1 )) && [[ ${PROMPT_COMMAND[*]-} == *_coswitch_hold_bash_start* ]] || return 1
  local located=0
  _coswitch_hold_locate 0 || located=$?
  # A look that failed here says nothing about the line to come.
  _coswitch_hold_bash_dead=
  (( located == 2 )) || { (( located == 0 )) && [[ $_coswitch_hold_where == wrong ]]; }
}

# VS Code runs what it found in PROMPT_COMMAND inside a function of its own. Both hooks move out, in front
# of that function, from the next prompt on.
_coswitch_hold_bash_unwrap() {
  [[ ${PROMPT_COMMAND-} == __vsc_prompt_cmd_original &&
     ${__vsc_original_prompt_command-} == *_coswitch_hold_bash_start* ]] || return 0
  local start='eval "$_coswitch_hold_bash_start"' end='eval "$_coswitch_hold_bash_end"' i
  __vsc_original_prompt_command=${__vsc_original_prompt_command//"$start"/:}
  __vsc_original_prompt_command=${__vsc_original_prompt_command//"$end"/:}
  for i in "${!PROMPT_COMMAND[@]}"; do
    [[ ${PROMPT_COMMAND[i]} != "$end" ]] || unset "PROMPT_COMMAND[$i]"
  done
  PROMPT_COMMAND=$start$'\n'$end$'\n'__vsc_prompt_cmd_original
}

# The last thing at each prompt. bash-preexec and, before Bash 4.4, starship take the first command after
# their own prompt hook for the typed one, and coswitch's commands have just been that: say again that the
# next one is. The exit status goes on to whatever hook still follows.
_coswitch_hold_bash_done() {
  _coswitch_hold_bash_prompt=
  ! declare -F __bp_interactive_mode >/dev/null 2>&1 || __bp_preexec_interactive_mode=on
  case ${PROMPT_COMMAND[*]-} in
    *starship_precmd[!_]*_coswitch_hold_bash_end* | *starship_precmd_post*_coswitch_hold_bash_end*)
      STARSHIP_PREEXEC_READY=true
      ;;
  esac
  case $- in *e*) return 0 ;; esac
  return "${_coswitch_hold_bash_status:-0}"
}

_coswitch_hold_bash_capture() { _coswitch_hold_bash_action=${2-}; }

# Whether the DEBUG trap is still the one coswitch set. One set since then is the person's, or their
# tool's, and stays.
_coswitch_hold_bash_mine() {
  local _coswitch_hold_bash_action=
  eval "_coswitch_hold_bash_capture ${1#trap }"
  [[ $_coswitch_hold_bash_action == "$_coswitch_hold_bash_composed" ]]
}

_coswitch_hold_bash_install() {
  # The last argument of the trap's last command is what $_ is afterwards: it is given back.
  local guard='_coswitch_hold_bash_before "$BASH_COMMAND" "$_"'
  _coswitch_hold_bash_debug=$1 _coswitch_hold_bash_action=
  _coswitch_hold_bash_extdebug= _coswitch_hold_bash_functrace= _coswitch_hold_bash_errtrace=
  shopt -q extdebug && _coswitch_hold_bash_extdebug=1
  case $- in *T*) _coswitch_hold_bash_functrace=1 ;; esac
  case $- in *E*) _coswitch_hold_bash_errtrace=1 ;; esac
  if [[ -n $1 ]]; then
    # trap -p produces a shell-quoted action, including any quotes in the person's code.
    eval "_coswitch_hold_bash_capture ${1#trap }"
    guard='_coswitch_hold_bash_before "$BASH_COMMAND" "$_coswitch_hold_bash_last"'
    if [[ -n $_coswitch_hold_bash_extdebug ]]; then
      guard='_coswitch_hold_bash_old_status=$?; (( _coswitch_hold_bash_old_status == 0 )) && '"$guard"
    fi
    guard='_coswitch_hold_bash_keep "$_"'$'\n'$_coswitch_hold_bash_action$'\n'$guard
  fi
  shopt -s extdebug
  _coswitch_hold_bash_armed=1
  [[ -n $_coswitch_hold_bash_functrace ]] || set +T
  [[ -n $_coswitch_hold_bash_errtrace ]] || set +E
  _coswitch_hold_bash_composed=$guard
}

case $- in
  *i*)
    if [[ -t 0 && -z ${in_coswitch_plugin-}${in_coswitch_run-} ]]; then
      # A DEBUG trap set in a function can be restored on return from that function.
      # Install and remove the composed action at the prompt's top level.
      _coswitch_hold_bash_start='_coswitch_hold_bash_prompt=1 _coswitch_hold_bash_status=$?
_coswitch_hold_bash_unwrap
if [[ -n ${_coswitch_hold_bash_armed-} ]] && _coswitch_hold_bash_mine "$(trap -p DEBUG)"; then
  trap - DEBUG
  if [[ -n $_coswitch_hold_bash_debug ]]; then eval "$_coswitch_hold_bash_debug"; fi
fi
_coswitch_hold_bash_reset "$_coswitch_hold_bash_status"'
      _coswitch_hold_bash_end='if _coswitch_hold_bash_prepare; then
  _coswitch_hold_bash_install "$(trap -p DEBUG)"
  trap -- "$_coswitch_hold_bash_composed" DEBUG
fi
_coswitch_hold_bash_done'
      # PROMPT_COMMAND gets two short words and not the code: tools that read it, such as bash-preexec,
      # take many seconds over a long one. It is asked what it holds, since a startup file read again may
      # have set it anew.
      if [[ ${PROMPT_COMMAND[*]-} != *_coswitch_hold_bash_start* ]]; then
        # In an array the last hook can outlive the first, and must not be there twice.
        if [[ ${PROMPT_COMMAND[*]-} == *_coswitch_hold_bash_end* ]]; then
          for _coswitch_hold_i in "${!PROMPT_COMMAND[@]}"; do
            [[ ${PROMPT_COMMAND[_coswitch_hold_i]} != 'eval "$_coswitch_hold_bash_end"' ]] ||
              unset "PROMPT_COMMAND[$_coswitch_hold_i]"
          done
          unset _coswitch_hold_i
        fi
        # Only from 5.1 does Bash run every element of an array; before that, all has to be in the first.
        case $((BASH_VERSINFO[0] * 100 + BASH_VERSINFO[1] >= 501)):$(declare -p PROMPT_COMMAND 2>/dev/null) in
          '1:declare -a '*)
            PROMPT_COMMAND=('eval "$_coswitch_hold_bash_start"' ${PROMPT_COMMAND[@]+"${PROMPT_COMMAND[@]}"} 'eval "$_coswitch_hold_bash_end"')
            ;;
          *)
            PROMPT_COMMAND='eval "$_coswitch_hold_bash_start"'$'\n'${PROMPT_COMMAND:-}$'\n''eval "$_coswitch_hold_bash_end"'
            ;;
        esac
      fi
      _coswitch_hold_loaded=1
    fi
    ;;
esac
