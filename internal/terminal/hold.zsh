_coswitch_hold_input() {
  if [[ $1 == ask ]]; then
    printf '%s\0' "$_coswitch_hold_line"
    (( ${#aliases} )) && printf '%s\0%s\0' "${(@kv)aliases}"
  fi
}

# The probe writes its process number, then its answer up to a NUL. It has two seconds for all of it,
# however much it writes on the way.
_coswitch_hold_zsh_receive() {
  local chunk data='' nl=$'\n' code=0 pid
  float end='EPOCHREALTIME + 2' left
  while [[ $data != *$'\0' ]]; do
    (( (left = end - EPOCHREALTIME) > 0 )) || { code=4; break }
    chunk=''
    sysread -t $left chunk 2>/dev/null || { code=$?; break }
    data+=$chunk
  done
  if [[ $data != *$nl*$'\0' ]]; then
    pid=${data%%$nl*}
    # 5 is the end of what it had to say: it has gone already.
    (( code == 5 )) || [[ $pid != <1-> ]] || _coswitch_hold_stop_probe $pid
    return 1
  fi
  _coswitch_hold_packet=${${data#*$nl}%$'\0'}
}

_coswitch_hold_query() {
  _coswitch_hold_zsh_receive < <(
    print -r -- "$sysparams[pid]"
    COSWITCH_HOLD_SHELL=1 COSWITCH_HOLD_PROBE=1 COSWITCH_PID=$$ exec coswitch hold "$@" \
      < <(_coswitch_hold_input "$1") 2>/dev/null
  )
}

# The line with its aliases opened up, in REPLY: the first word as far as it goes, and what any other
# word stands for after it. Bash hands its commands over that way already.
_coswitch_hold_zsh_open() {
  local word more
  local -a seen words
  REPLY=$1
  while word=${REPLY%%[[:space:];\|\&]*}
        [[ -n $word && -n ${aliases[$word]-} ]] && (( ! ${seen[(Ie)$word]} )); do
    seen+=($word)
    REPLY=${aliases[$word]}${REPLY#$word}
  done
  words=(${(z)REPLY})
  local i
  for ((i=2; i<=${#words} && i<100; i++)); do
    word=$words[i]
    more=${aliases[$word]-}${galiases[$word]-}
    [[ -n $more ]] && (( ! ${seen[(Ie)$word]} )) || continue
    seen+=($word)
    REPLY+="; $more"
    words+=(${(z)more})
  done
}

# Typed at the prompt, alone on its line: not by a script, a function, a startup file or a longer line.
# The words are those coswitch was given.
_coswitch_hold_typed() {
  [[ ${ZSH_EVAL_CONTEXT-} == toplevel:shfunc:shfunc ]] || return 1
  local line=${history[$HISTCMD]-} word
  word=${line#"${line%%[![:space:]]*}"}
  word=${word%%[[:space:]]*}
  _coswitch_hold_asked "$line" "${aliases[${word:-_}]-}" "$@"
}

# Whether the line in the editor is to be held, and the question if it is. It says no by setting
# _coswitch_hold_refused; whatever goes wrong in here, the line runs.
_coswitch_hold_zsh_check() {
  local autocd=''
  [[ -o autocd ]] && autocd=1
  emulate -L zsh
  unsetopt xtrace
  setopt extendedglob
  # A command typed over several lines is judged whole, as far as it has got.
  local _coswitch_hold_line=$BUFFER _coswitch_hold_packet=''
  # A line given up half typed leaves nothing to say about the next.
  [[ $CONTEXT != start ]] || _coswitch_hold_due=''
  [[ $CONTEXT != cont ]] || _coswitch_hold_line=$PREBUFFER$BUFFER
  local _coswitch_hold_key _coswitch_hold_revision _coswitch_hold_text mode=plain lead dir
  local -a _coswitch_hold_choices
  [[ -n $BUFFER && ($CONTEXT == start || $CONTEXT == cont) ]] || return 0
  local first=${_coswitch_hold_line##[[:space:]]#} moves= located=0 REPLY=
  # After a look that failed, the line says whether to look again.
  [[ -z ${_coswitch_hold_blind-} ]] || _coswitch_hold_zsh_open "$first"
  _coswitch_hold_locate 1 "$REPLY" || located=$?
  (( located != 1 )) || return 0
  # With autocd the name of a folder, alone on the line, only goes there.
  if [[ -n $autocd && $_coswitch_hold_line != *[[:space:]\;\|\&\<\>\(\)]* ]] &&
     (( ! $+commands[$_coswitch_hold_line] && ! $+functions[$_coswitch_hold_line] &&
        ! $+builtins[$_coswitch_hold_line] && ! $+aliases[$_coswitch_hold_line] )); then
    for dir in '' $cdpath; do
      [[ ! -d ${dir:+$dir/}${~_coswitch_hold_line} ]] || return 0
    done
  fi
  if (( located == 2 )); then
    _coswitch_hold_zsh_open "$first"
    ! _coswitch_hold_unchecked "$REPLY" 1 || _coswitch_hold_due=1
    return 0
  fi
  lead=${first%%[[:space:];\|\&]*}
  local opened=${aliases[${lead:-_}]-}
  if [[ $_coswitch_hold_where != wrong ]]; then
    # Route explicit directory changes to the judge even when we are in the right place.
    local _coswitch_hold_bare
    _coswitch_hold_plain "${opened:+$opened }$first"
    case $_coswitch_hold_bare in
      ((cd|pushd)[[:space:]]*('&&'|';')*|(git|/bin/git|/usr/bin/git)[[:space:]]*-C[[:space:]]*) moves=1 ;;
    esac
    _coswitch_hold_plain "$_coswitch_hold_line $opened"
    if [[ -z $moves ]] &&
       [[ $_coswitch_hold_mode == commits || $_coswitch_hold_where == right || $_coswitch_hold_known != true ||
          $_coswitch_hold_bare != (*git*|*commit*) ]]; then
      return 0
    fi
  fi
  if [[ $_coswitch_hold_mode == commits ]]; then
    _coswitch_hold_zsh_open "$first"
    _coswitch_hold_may_commit "$REPLY" || return 0
  fi
  [[ -z ${NO_COLOR-} && ${TERM-} != dumb ]] && mode=color
  if ! _coswitch_hold_query ask zsh "${COLUMNS:-80}" "$mode" "${_coswitch_hold_quiet[@]}"; then
    _coswitch_hold_zsh_open "$first"
    ! _coswitch_hold_unchecked "$REPLY" 1 || _coswitch_hold_due=1
  elif _coswitch_hold_decode && _coswitch_hold_enabled; then
    zle -I
    _coswitch_hold_answer_line || _coswitch_hold_refused=1
    # Draw the prompt below what was said before asking for it anew: reset-prompt alone goes up by the
    # prompt's height from here, and erases that many lines.
    zle -R
    zle reset-prompt
  elif _coswitch_hold_unchecked "$first"; then
    _coswitch_hold_due=1
  fi
}

# Said once the line is taken, so that it stands between the line and what the line prints.
_coswitch_hold_zsh_preexec() {
  [[ -z ${_coswitch_hold_due-} ]] || print -r -- $_coswitch_hold_notice >/dev/tty
  _coswitch_hold_due=''
}

_coswitch_hold_zsh_enter() {
  # A widget that wraps this one, set up again when the startup file is read again, can call back in
  # here. The line has been looked at already, so it is only taken.
  if (( ${+_coswitch_hold_inside} )); then
    zle .accept-line
    return
  fi
  local _coswitch_hold_inside=1 _coswitch_hold_refused=''
  { _coswitch_hold_zsh_check } always { TRY_BLOCK_ERROR=0 }
  [[ -n $_coswitch_hold_refused ]] || zle _coswitch_hold_accept
}

if [[ -o interactive && -t 0 && -z ${in_coswitch_plugin-}${in_coswitch_run-} ]] &&
   zmodload zsh/parameter zsh/system zsh/datetime; then
  # Enter is wrapped once, and again only when something beneath has taken it back: then it holds what
  # it held before coswitch wrapped it, as when the startup file is read again.
  if (( ! $+widgets[_coswitch_hold_accept] )) || [[ ${widgets[accept-line]} == "${_coswitch_hold_under-}" ]]; then
    typeset -ga _coswitch_hold_folders _coswitch_hold_contexts _coswitch_hold_quiet
    typeset -g _coswitch_hold_under=${widgets[accept-line]}
    zle -A accept-line _coswitch_hold_accept
    zle -N accept-line _coswitch_hold_zsh_enter
  fi
  typeset -ga preexec_functions
  (( ${preexec_functions[(Ie)_coswitch_hold_zsh_preexec]} )) || preexec_functions+=(_coswitch_hold_zsh_preexec)
  _coswitch_hold_loaded=1
fi
