package terminal

// Tab completion comes with the line `coswitch init` puts in a startup file, so nothing more has to be
// added. The shell only asks `coswitch __complete`, which reads files and starts nothing. A completion the
// person set up for coswitch is left in place, and COSWITCH_TAB=off asks for none.

// zsh is set up at the first prompt, when all of ~/.zshrc has been read: whether compinit ran, and whether
// the person has a completion of their own, is known only then. Without compinit, compctl gives coswitch
// alone a completion and touches nothing else of the shell's.
const zshTab = `_coswitch_ask() {
  reply=("${(@f)$(command coswitch __complete "$@" 2>/dev/null)}")
}
_coswitch_tab() {
  local -a reply list space
  local line value directive=0
  _coswitch_ask "${(@Q)words[2,CURRENT-1]}" "${(Q)PREFIX}"
  [[ ${reply[-1]} == :<-> ]] && directive=${reply[-1]#:} && reply[-1]=()
  for line in $reply; do
    value=${line%%$'\t'*}
    list+=("${value//:/\\:}${${line#$value}/$'\t'/:}")
  done
  (( directive & 2 )) && space=(-S '')
  _describe -V coswitch list "${space[@]}" && return
  (( directive & 4 )) && return 1
  compset -P '*='
  _files
}
_coswitch_tab_plain() {
  emulate -L zsh
  local -a words
  local n
  read -cA words
  read -cn n
  _coswitch_ask "${(@Q)words[2,n-1]}" "$1"
  [[ ${reply[-1]} == :<-> ]] && reply[-1]=()
  reply=(${reply%%$'\t'*})
}
_coswitch_tab_setup() {
  emulate -L zsh
  [[ ${COSWITCH_TAB-} == off ]] && return
  if (( $+functions[compdef] && $+_comps )); then
    add-zsh-hook -d precmd _coswitch_tab_setup
    (( $+_comps[coswitch] )) || compdef _coswitch_tab coswitch
  elif ! compctl -L coswitch >/dev/null 2>&1; then
    compctl -K _coswitch_tab_plain -x 'w[1,set],w[1,use] p[3,-1],w[1,run] p[3,-1],w[1,show] p[3,-1]' -S '' -K _coswitch_tab_plain -- + -f coswitch
  fi
}
add-zsh-hook precmd _coswitch_tab_setup
`

// bash 3.2, a Mac's, has no compopt and splits words at = and :, so the line is split here, a space is
// added by hand where one belongs, and what readline keeps of the word is cut off each answer.
const bashTab = `_coswitch_tab() {
  local line=${COMP_LINE:0:COMP_POINT} cur quote= keep= space=' ' directive=0 value i
  local -a words
  COMPREPLY=()
  read -a words <<< "$line"
  [[ $line == *[[:space:]] && $line != *\\[[:space:]] ]] && words[${#words[@]}]=
  cur=${words[${#words[@]}-1]}
  case $cur in [\"\']*) quote=${cur:0:1} cur=${cur:1} ;; esac
  words[${#words[@]}-1]=$cur
  while IFS= read -r value; do
    case $value in
    :[0-9]*) directive=${value#:} ;;
    ?*) value=${value%%$'\t'*}
      [[ $value == "$cur"* ]] && COMPREPLY[${#COMPREPLY[@]}]=$value ;;
    esac
  done <<< "$(command coswitch __complete "${words[@]:1}" 2>/dev/null)"
  (( directive & 2 )) && space=
  [[ $cur == *[=:]* ]] && keep=${cur%"${cur##*[=:]}"}
  for i in ${!COMPREPLY[@]}; do
    value=${COMPREPLY[i]}
    [[ $quote ]] || printf -v value %q "$value"
    [[ $quote ]] || value=$value$space # readline closes a quote by itself
    COMPREPLY[i]=${value#"$keep"}
  done
}
[ "${COSWITCH_TAB-}" = off ] || complete -p coswitch >/dev/null 2>&1 ||
  [ -e "${BASH_COMPLETION_USER_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion}/completions/coswitch" ] ||
  complete -o default -o nospace -F _coswitch_tab coswitch
`
