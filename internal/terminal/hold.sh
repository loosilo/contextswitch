# The index has only folders and context names. A version at the front avoids
# rereading the whole index for every line, including in an already open shell.
_coswitch_hold_read_index() {
  local generation dir name
  IFS= read -r generation || return 1
  case $generation in 'coswitch-hold-1 '*) ;; *) return 1 ;; esac
  [[ $generation == "${_coswitch_hold_generation-}" ]] && return 0
  IFS= read -r _coswitch_hold_source && IFS= read -r _coswitch_hold_exists &&
    IFS= read -r _coswitch_hold_known || return 1
  _coswitch_hold_folders=() _coswitch_hold_contexts=()
  while IFS= read -r dir && IFS= read -r name; do
    _coswitch_hold_folders+=("$dir")
    _coswitch_hold_contexts+=("$name")
  done
  _coswitch_hold_generation=$generation
}

_coswitch_hold_index() {
  [[ -f $1 && ! $2 -nt $1 ]] || return 1
  _coswitch_hold_read_index 2>/dev/null <"$1" || return 1
  [[ $_coswitch_hold_source == "$2" && $_coswitch_hold_exists == "$3" ]]
}

# The file holds one word: off, commits or all. Without it nobody has chosen, and nothing is held. It is
# read for every line, so that `coswitch hold off` reaches the terminals already open.
_coswitch_hold_enabled() {
  [[ -z ${in_coswitch_plugin-}${in_coswitch_run-} ]] || return 1
  local file=${XDG_STATE_HOME:-$HOME/.local/state}/coswitch/hold-enabled
  [[ -f $file && -r $file ]] || return 1
  _coswitch_hold_mode=
  { IFS= read -r _coswitch_hold_mode <"$file"; } 2>/dev/null || :
  [[ $_coswitch_hold_mode != off ]]
}

# A line without its quoting, so that g'i't is seen for the git it is. It is only looked at, never run.
_coswitch_hold_plain() {
  local b='\' q="'" d='"' s='$' nl=$'\n'
  _coswitch_hold_bare=${1//"$b$nl"/}
  _coswitch_hold_bare=${_coswitch_hold_bare//"$s$q"/}
  _coswitch_hold_bare=${_coswitch_hold_bare//"$s$d"/}
  _coswitch_hold_bare=${_coswitch_hold_bare//"$q"/}
  _coswitch_hold_bare=${_coswitch_hold_bare//"$d"/}
  _coswitch_hold_bare=${_coswitch_hold_bare//"$b"/}
}

# Whether the line somebody typed is the coswitch command that is running. A hook of the prompt or a file
# that calls coswitch while their line runs is somebody else, and asks them nothing. $1 is the line, $2 what
# its first word is an alias for, then the words coswitch was given.
_coswitch_hold_asked() {
  local line=$1 alias_is=$2 _coswitch_hold_bare
  shift 2
  [[ -n $line && $line != *[\;\&\|$'\n']* ]] || return 1
  line=${line#"${line%%[![:space:]]*}"}
  [[ -z $alias_is ]] || line="$alias_is ${line#"${line%%[[:space:]]*}"}"
  _coswitch_hold_plain "$line"
  line=$_coswitch_hold_bare
  [[ ${line%%[[:space:]]*} == coswitch ]] || return 1
  line=${line#coswitch}
  line=${line#"${line%%[![:space:]]*}"}
  if (( $# == 0 )); then [[ -z $line ]]; else [[ ${line%%[[:space:]]*} == "$1" ]]; fi
}

# Takes one word off the front of $rest into $word, without its quoting. Fails where it cannot tell where
# the word ends: a name that may split, a pattern, a substitution, a quote left open.
_coswitch_hold_word() {
  local c piece
  word=
  while [[ -n $rest ]]; do
    c=${rest:0:1}
    case $c in
      ' ' | ';' | '&' | '|' | '<' | '>' | '(' | ')' | "$nl") break ;;
      "$q" | "$d")
        piece=${rest:1}
        case $piece in *"$c"*) ;; *) return 1 ;; esac
        piece=${piece%%"$c"*}
        if [[ $c == "$d" ]]; then
          case $piece in *"$b"* | *'`'* | *'$('*) return 1 ;; esac
          case $piece in *'$'*) case $piece in *@*) return 1 ;; esac ;; esac
        fi
        word+=$piece rest=${rest:${#piece}+2}
        ;;
      "$b")
        (( ${#rest} > 1 )) || return 1
        word+=${rest:1:1} rest=${rest:2}
        ;;
      '$' | '`' | '*' | '?' | '[' | '{' | '}') return 1 ;;
      *) word+=$c rest=${rest:1} ;;
    esac
  done
}

# The line without what may stand between git and its command: -C and -c with their word, -P and
# --no-pager. Quoted text is passed over whole, so that a part of it is never taken for a command. A line
# that cannot be read for certain stays as it is, and is then asked about.
_coswitch_hold_options() {
  local tab=$'\t' nl=$'\n' b='\' q="'" d='"' rest done= chunk word piece c skipped
  _coswitch_hold_short=$1
  case $1 in *git*-*) ;; *) return ;; esac
  case $1 in *'$'"$q"*) return ;; esac # $'...' has quoting of its own
  rest=${1//"$tab"/ }
  while [[ -n $rest ]]; do
    chunk=${rest%%"$q"*}
    chunk=${chunk%%"$d"*}
    chunk=${chunk%%"$b"*}
    case $chunk in
      *'git '*)
        chunk=${chunk%%'git '*}'git '
        done+=$chunk rest=${rest#"$chunk"} skipped=
        while :; do
          rest=${rest#"${rest%%[! ]*}"}
          case $rest in
            '-P '* | '--no-pager '*) rest=${rest#* } ;;
            '-C '* | '-c '*)
              c=${rest:1:1} rest=${rest:2}
              rest=${rest#"${rest%%[! ]*}"}
              _coswitch_hold_word || return
              # A setting can name a program to run, a pager say.
              [[ $c == C || $word != *'git '* ]] || return
              skipped=1
              ;;
            *) break ;;
          esac
        done
        # The command itself has to be there to read: a substitution could give any.
        [[ -z $skipped || $rest == [a-z]* ]] || return
        continue
        ;;
    esac
    done+=$chunk rest=${rest#"$chunk"}
    [[ -n $rest ]] || break
    c=${rest:0:1}
    if [[ $c == "$b" ]]; then
      done+=${rest:0:2} rest=${rest:2}
    else
      piece=${rest:1}
      case $piece in *"$c"*) ;; *) return ;; esac
      piece=${piece%%"$c"*}
      # Inside double quotes a substitution has quotes of its own, and \" does not end them.
      if [[ $c == "$d" ]]; then
        case $piece in *'`'* | *'$('* | *"$b") return ;; esac
      fi
      done+=$c$piece$c rest=${rest:${#piece}+2}
    fi
  done
  _coswitch_hold_short=$done
}

# With only commits held, most lines need no asking: those that name no git, and those where every git is a
# command of its own with a word of git's that commits nothing. $1 is the line, its aliases opened up. A line
# this cannot be sure of is asked about.
_coswitch_hold_may_commit() {
  local _coswitch_hold_bare _coswitch_hold_short rest part word nl=$'\n' tab=$'\t'
  # Bash takes seconds to part a line of some thousand characters: the judge reads those.
  (( ${#1} <= 1000 )) || return 0
  _coswitch_hold_plain "$1"
  case $_coswitch_hold_bare in *git*) ;; *) return 1 ;; esac
  _coswitch_hold_options "$1"
  _coswitch_hold_plain "$_coswitch_hold_short"
  # &> and >& send output somewhere and part no commands.
  rest=${_coswitch_hold_bare//'&>'/>}
  rest=${rest//'>&'/>}
  rest=${rest//"$tab"/ }
  rest=${rest//[\;\&\|\(\)\{\}\`]/$nl}$nl
  while [[ -n $rest ]]; do
    part=${rest%%"$nl"*}
    rest=${rest#*"$nl"}
    case " $part " in *[\ /]git[\ \<\>]*) ;; *) continue ;; esac
    part=${part#"${part%%[! ]*}"}
    word=${part%%[\ \<\>]*}
    case $word in git | */git) ;; *) return 0 ;; esac
    part=${part#"$word"}
    part=${part#"${part%%[! ]*}"}
    case $part in '--no-pager '* | '-P '*) part=${part#* }; part=${part#"${part%%[! ]*}"} ;; esac
    [[ -n $part ]] || continue
    # A second git is one this command runs or names: coswitch can tell which.
    case " $part " in *[\ /]git[\ \<\>]*) return 0 ;; esac
    word=${part%%[\ \<\>]*}
    case ' add apply archive bisect blame branch bundle checkout clean clone config describe diff fetch
      format-patch gc grep init log ls-files ls-remote ls-tree merge-base mv notes push range-diff reflog
      remote reset restore rev-list rev-parse rm shortlog show show-ref sparse-checkout stash status
      submodule switch worktree cherry fsck maintenance name-rev prune var help version lfs ' in
      *[[:space:]]"$word"[[:space:]]*) [[ -n $word ]] || return 0 ;;
      *) return 0 ;;
    esac
  done
  return 1
}

_coswitch_hold_locate() {
  _coswitch_hold_enabled || return 1
  local index=${XDG_STATE_HOME:-$HOME/.local/state}/coswitch/places
  local source=${COSWITCH_CONFIG:-${XDG_CONFIG_HOME:-$HOME/.config}/coswitch/config.yaml}
  local exists=false
  [[ $source == /* ]] || source=$PWD/$source
  [[ -e $source ]] && exists=true
  if ! _coswitch_hold_index "$index" "$source" "$exists"; then
    _coswitch_hold_query places && [[ $_coswitch_hold_packet == coswitch-hold-1 ]] || return 1
    _coswitch_hold_index "$index" "$source" "$exists" || return 1
  fi
  if [[ ${_coswitch_hold_pwd-} != "$PWD" ]]; then
    if [[ -n ${ZSH_VERSION-} ]]; then
      _coswitch_hold_real=${PWD:A}
    else
      _coswitch_hold_real=$(_coswitch_hold_pwd_real) || return 1
    fi
    _coswitch_hold_pwd=$PWD
  fi
  local on=${COSWITCH_CONTEXT-}
  if [[ ${_coswitch_hold_checked-} == "$_coswitch_hold_generation" &&
        ${_coswitch_hold_last_dir-} == "$_coswitch_hold_real" &&
        ${_coswitch_hold_last_on-} == "$on" ]]; then
    return 0
  fi
  _coswitch_hold_checked=$_coswitch_hold_generation
  _coswitch_hold_last_dir=$_coswitch_hold_real
  _coswitch_hold_last_on=$on
  _coswitch_hold_where=outside
  local dir deepest='' matched= i=$1
  for dir in ${_coswitch_hold_folders[@]+"${_coswitch_hold_folders[@]}"}; do
    case $_coswitch_hold_real/ in
      "${dir%/}/"*)
        if (( ${#dir} > ${#deepest} )); then
          deepest=$dir matched=
        fi
        if [[ $dir == "$deepest" && ${_coswitch_hold_contexts[i]} == "$on" ]]; then
          matched=1
        fi
        ;;
    esac
    i=$((i + 1))
  done
  if [[ -n $deepest ]]; then
    _coswitch_hold_where=wrong
    [[ -n $matched ]] && _coswitch_hold_where=right
  fi
  return 0
}

_coswitch_hold_stop_probe() {
  # Only the probe has this group ID. Older binaries run without a group of their own.
  kill -KILL -- "-$1" 2>/dev/null || kill -KILL "$1" 2>/dev/null
}

# Whether to say that a commit goes out unchecked: coswitch could not hear from git in time, or could not be
# heard from itself about a commit in another context's folder. $1 is the command.
_coswitch_hold_unchecked() {
  case $_coswitch_hold_packet in
    'coswitch-hold-1 unchecked') ;;
    *)
      [[ -n ${_coswitch_hold_late-} && $_coswitch_hold_where == wrong ]] || return 1
      local _coswitch_hold_bare
      _coswitch_hold_plain "$1"
      case " ${_coswitch_hold_bare//[\;\&\|\(\)]/ } " in
        *[\ /]'git commit '* | *[\ /]'git -'[cC]' '*' commit '*) ;;
        *) return 1 ;;
      esac
      ;;
  esac
  _coswitch_hold_enabled || return 1
  _coswitch_hold_notice='hold: this commit was not checked in time. See git log before you push.'
}

_coswitch_hold_decode() {
  local nl=$'\n' data=$_coswitch_hold_packet count i name
  [[ $data == coswitch-hold-1"$nl"* ]] || return 1
  data=${data#*"$nl"}
  _coswitch_hold_key=${data%%"$nl"*}
  [[ -n $_coswitch_hold_key && $data == *"$nl"* ]] || return 1
  data=${data#*"$nl"}
  _coswitch_hold_revision=${data%%"$nl"*}
  data=${data#*"$nl"}
  count=${data%%"$nl"*}
  case $count in [0-9]) ;; *) return 1 ;; esac # none: no context of the folder can be switched to
  data=${data#*"$nl"}
  _coswitch_hold_choices=()
  for ((i=1; i<=count; i++)); do
    [[ $data == *"$nl"* ]] || return 1
    name=${data%%"$nl"*}
    [[ -n $name ]] || return 1
    _coswitch_hold_choices[i]=$name
    data=${data#*"$nl"}
  done
  [[ -n $data ]] || return 1
  _coswitch_hold_text=$data
}

_coswitch_hold_byte() {
  # The trailing dot keeps the shell from removing a newline read from the tty.
  /bin/dd bs=1 count=1 </dev/tty 2>/dev/null && printf .
}

# Takes what is waiting to be read, and what follows until nothing has come for so many tenths of a
# second: the rest of a paste, of a key that sends more than one byte, or of somebody typing on.
_coswitch_hold_rest() {
  local chunk i cr=$'\r' nl=$'\n'
  _coswitch_hold_more= _coswitch_hold_ended= _coswitch_hold_cancelled=
  /bin/stty min 0 time "$1" </dev/tty || return 1
  for ((i=0; i<4096; i++)); do
    { chunk=$(/bin/dd bs=8192 count=1 </dev/tty 2>/dev/null && printf .); } 2>/dev/null
    [[ $chunk == ?*. ]] || break
    _coswitch_hold_more=1
    case $chunk in *$'\003'*) _coswitch_hold_cancelled=1 ;; esac
    case $chunk in *[$cr$nl]*) _coswitch_hold_ended=1 ;; esac
  done
  /bin/stty min 1 time 0 </dev/tty
}

# Change the tty only after a complete answer arrived from the same wire version.
# The terminal's input queue is drained before the question is drawn.
#
# The answer goes to stdout, so that the caller reads it from a shell of its own: on a terminal that reports
# no size, zsh puts its own settings back after each program it runs while Enter is being handled, and what
# stty set here would be gone before dd reads.
_coswitch_hold_keys() {
  local saved byte='' lost='' ahead='' nl=$'\n' _coswitch_hold_answer=''
  local _coswitch_hold_more='' _coswitch_hold_ended='' _coswitch_hold_cancelled=''
  saved=$(/bin/stty -g </dev/tty) || return 2
  if ! /bin/stty -icanon -echo -isig -ixon -ixoff -iexten </dev/tty || ! _coswitch_hold_rest 1; then
    /bin/stty "$saved" </dev/tty
    return 2
  fi
  ahead=$_coswitch_hold_more
  [[ -z $_coswitch_hold_ended ]] || lost='  What you typed after it was thrown away.'$nl
  if printf '%s%s' "$_coswitch_hold_text" "$lost" >/dev/tty; then
    # Whoever was typing ahead may not have stopped yet.
    [[ -z $ahead ]] || _coswitch_hold_rest 5
    while [[ -z $_coswitch_hold_cancelled ]] && byte=$(_coswitch_hold_byte); do
      byte=${byte%.}
      # A key answers only when it comes alone: with bytes right behind it, it is a paste or somebody
      # typing on. ctrl-c, wherever it stands, or a read that gave nothing, leaves the line unrun.
      _coswitch_hold_rest 2 || break
      case $byte in ''|$'\003') break ;; esac
      [[ -z $_coswitch_hold_cancelled ]] || break
      if [[ -z $_coswitch_hold_more ]]; then
        case $byte in
          [1-9]) [[ -z ${_coswitch_hold_choices[byte]-} ]] || _coswitch_hold_answer=$byte ;;
          r|$'\e') _coswitch_hold_answer=$byte ;;
        esac
        [[ -z $_coswitch_hold_answer ]] || break
      fi
      # No answer, and what comes on after it is none either, until the keys rest for half a second.
      _coswitch_hold_rest 5 || break
    done
  fi
  /bin/stty "$saved" </dev/tty || return 1
  printf %s "$_coswitch_hold_answer"
}

_coswitch_hold_answer_line() {
  local _coswitch_hold_answer=
  if _coswitch_hold_answer=$(_coswitch_hold_keys); then
    case $_coswitch_hold_answer in
      r)
        _coswitch_hold_quiet+=("$_coswitch_hold_key")
        return 0
        ;;
      [1-9])
        local name=${_coswitch_hold_choices[_coswitch_hold_answer]-}
        [[ -n $name ]] || return 1
        coswitch hold switch -- "$name" "$_coswitch_hold_revision" </dev/tty >/dev/tty 2>&1 || return 1
        [[ ${COSWITCH_CONTEXT-} == "$name" ]]
        return
        ;;
    esac
    return 1
  else
    [[ $? == 2 ]]
  fi
}
