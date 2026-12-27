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

# Returns 0 when the command may run.
_coswitch_hold_bash_ask() {
  local _coswitch_hold_line=$1 _coswitch_hold_packet=''
  local _coswitch_hold_key _coswitch_hold_revision _coswitch_hold_text mode=plain
  local -a _coswitch_hold_choices
  [[ ${PROMPT_COMMAND[*]-} == *'_coswitch_hold_bash_prompt=1 _coswitch_hold_bash_status=$?'* ]] || return 0
  [[ -z ${_coswitch_hold_bash_no-} ]] || return 1
  shopt -q extdebug && _coswitch_hold_enabled || return 0
  [[ -z ${_coswitch_hold_bash_switched-}${_coswitch_hold_bash_dead-} ]] || return 0
  ! _coswitch_hold_bash_hook "$1" || return 0
  [[ -z ${NO_COLOR-} && ${TERM-} != dumb ]] && mode=color
  if _coswitch_hold_query ask bash "${COLUMNS:-80}" "$mode" ${_coswitch_hold_quiet[@]+"${_coswitch_hold_quiet[@]}"} &&
     _coswitch_hold_decode && _coswitch_hold_enabled; then
    local before=${COSWITCH_CONTEXT-}
    if _coswitch_hold_answer_line; then
      if [[ ${COSWITCH_CONTEXT-} != "$before" ]]; then
        _coswitch_hold_bash_switched=1
      fi
    else
      _coswitch_hold_bash_no=1
      return 1
    fi
  fi
  return 0
}

_coswitch_hold_bash_before() {
  # The first command of PROMPT_COMMAND restores the user's trap before the prompt runs.
  [[ $1 != '_coswitch_hold_bash_prompt=1 _coswitch_hold_bash_status=$?' &&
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
  _coswitch_hold_bash_no= _coswitch_hold_bash_switched= _coswitch_hold_bash_dead=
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

_coswitch_hold_bash_prepare() {
  _coswitch_hold_locate 0 && [[ $_coswitch_hold_where == wrong ]]
}

_coswitch_hold_bash_capture() { _coswitch_hold_bash_action=$2; }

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
    if [[ -t 0 && -z ${in_coswitch_plugin-}${in_coswitch_run-} && -z ${_coswitch_hold_loaded-} ]]; then
      # A DEBUG trap set in a function can be restored on return from that function.
      # Install and remove the composed action at the prompt's top level.
      _coswitch_hold_bash_start='_coswitch_hold_bash_prompt=1 _coswitch_hold_bash_status=$?
if [[ -n ${_coswitch_hold_bash_armed-} ]]; then
  trap - DEBUG
  if [[ -n $_coswitch_hold_bash_debug ]]; then eval "$_coswitch_hold_bash_debug"; fi
fi
_coswitch_hold_bash_reset "$_coswitch_hold_bash_status"'
      _coswitch_hold_bash_end='if _coswitch_hold_bash_prepare; then
  _coswitch_hold_bash_install "$(trap -p DEBUG)"
  trap -- "$_coswitch_hold_bash_composed" DEBUG
fi
_coswitch_hold_bash_prompt='
      # Only from 5.1 does Bash run every element of an array; before that, all has to be in the first.
      case $((BASH_VERSINFO[0] * 100 + BASH_VERSINFO[1] >= 501)):$(declare -p PROMPT_COMMAND 2>/dev/null) in
        '1:declare -a '*)
          PROMPT_COMMAND=("$_coswitch_hold_bash_start" ${PROMPT_COMMAND[@]+"${PROMPT_COMMAND[@]}"} "$_coswitch_hold_bash_end")
          ;;
        *)
          PROMPT_COMMAND=$_coswitch_hold_bash_start$'\n'${PROMPT_COMMAND:-}$'\n'$_coswitch_hold_bash_end
          ;;
      esac
      _coswitch_hold_loaded=1
    fi
    ;;
esac
