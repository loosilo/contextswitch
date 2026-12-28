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

# Whether the index $1 is that of the contexts file $2, which exists or not as $3 says.
_coswitch_hold_index() {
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
  { IFS=$' \t\r' read -r _coswitch_hold_mode <"$file"; } 2>/dev/null || :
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

# Whether coswitch is still installed: on the PATH, or where it was when this was read, since a PATH can
# change under a terminal. One that was removed says nothing more in the terminals left open.
if [[ -n ${ZSH_VERSION-} ]]; then _coswitch_hold_bin=$(whence -p coswitch) || :
else _coswitch_hold_bin=$(type -P coswitch) || :; fi

_coswitch_hold_there() {
  [[ ! -x ${_coswitch_hold_bin-} ]] || return 0
  if [[ -n ${ZSH_VERSION-} ]]; then (rehash; whence -p coswitch) >/dev/null 2>&1
  else (hash -r; type -P coswitch) >/dev/null 2>&1; fi
}

# With the folders not read, whether anything could be held. Nothing is where there is no contexts file,
# where it has no word of a folder, or once coswitch is gone. $1 is the contexts file.
_coswitch_hold_unread() {
  [[ -e $1 ]] || return 1
  [[ ! -r $1 || $(<"$1") == *folder* ]] || return 1
  _coswitch_hold_there
}

# Where this terminal stands among the folders, in _coswitch_hold_where: outside, right or wrong. Returns 1
# where nothing is held, and 2 where the folders could not be read and something might be. $1 is where arrays
# start, $2 the line, empty at a prompt. After a look has failed, only a line hold would be asked about pays
# for another one.
_coswitch_hold_locate() {
  _coswitch_hold_enabled || return 1
  local index=${XDG_STATE_HOME:-$HOME/.local/state}/coswitch/places
  local source=${COSWITCH_CONFIG:-${XDG_CONFIG_HOME:-$HOME/.config}/coswitch/config.yaml}
  local exists=false
  [[ $source == /* ]] || source=$PWD/$source
  [[ -e $source ]] && exists=true
  if [[ ! -f $index || $source -nt $index ]] || ! _coswitch_hold_index "$index" "$source" "$exists"; then
    # What was just written is used, also when the contexts file has a time later than now.
    if [[ -n ${_coswitch_hold_blind-} ]] && ! { [[ -n ${2-} ]] && _coswitch_hold_looks "$2"; } ||
       ! { _coswitch_hold_query places && [[ $_coswitch_hold_packet == coswitch-hold-1 ]] &&
           _coswitch_hold_index "$index" "$source" "$exists"; }; then
      _coswitch_hold_blind=1
      _coswitch_hold_unread "$source" && return 2
      return 1
    fi
  fi
  _coswitch_hold_blind=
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

# The line with what is quoted made one word of, in _coswitch_hold_bare: nothing in quotes parts commands.
# A substitution runs inside double quotes too, so a piece with one stays as it is.
_coswitch_hold_quoted() {
  local b='\' q="'" d='"' rest=$1 done= chunk piece c
  while [[ -n $rest ]]; do
    chunk=${rest%%"$q"*}
    chunk=${chunk%%"$d"*}
    chunk=${chunk%%"$b"*}
    done+=$chunk rest=${rest#"$chunk"}
    [[ -n $rest ]] || break
    c=${rest:0:1}
    if [[ $c == "$b" ]]; then
      piece=${rest:1:1} rest=${rest:2}
      case $piece in [[:space:]] | ';' | '&' | '|' | '(' | ')' | '<' | '>') piece=_ ;; esac
    else
      piece=${rest:1}
      case $piece in *"$c"*) ;; *) done+=$rest; break ;; esac
      piece=${piece%%"$c"*}
      rest=${rest:${#piece}+2}
      case $c$piece in
        "$d"*'`'* | "$d"*'$('*) ;;
        *) piece=${piece//[[:space:]\;\&\|\(\)\<\>]/_} ;;
      esac
    fi
    done+=$piece
  done
  _coswitch_hold_bare=$done
}

# With everything held: whether one command does more than look, edit and move about. The words are those
# of the list in coswitch itself, and a test holds the two together.
_coswitch_hold_acts() {
  local part=$1 word arg
  while :; do
    part=${part#"${part%%[! ]*}"}
    word=${part%%[\ \<\>]*}
    case $word in
      command) case $part in 'command -'[vV]*) return 1 ;; esac ;;
      [A-Za-z_]*=* | sudo | env | nice | xargs | time | exec | builtin | noglob | nocorrect | nohup) ;;
      if | then | elif | else | while | until | do | '!' | '{' | coproc) ;;
      *) break ;;
    esac
    part=${part#"$word"}
    while :; do
      part=${part#"${part%%[! ]*}"}
      case $part in -?*) part=${part#"${part%%[ ]*}"} ;; *) break ;; esac
    done
  done
  part=${part%"${part##*[! ]}"}
  case $word in /bin/* | /usr/bin/*) word=${word##*/} ;; esac
  case $word in
    '' | '#'* | -* | done | fi | esac | for | select | case | function | '}') return 1 ;;
  esac
  # A folder typed alone, and the end of a test that was cut at its "and".
  [[ $part != "$word" || ($word != */ && $word == *[!.]*) ]] || return 1
  case $part in *' ]]') return 1 ;; esac
  case $word in
    find | fd)
      case " $part " in
        *' -exec '*) _coswitch_hold_acts "${part#*-exec }" ;;
        *' -execdir '*) _coswitch_hold_acts "${part#*-execdir }" ;;
        *' -ok '*) _coswitch_hold_acts "${part#*-ok }" ;;
        *' -x '* | *' -X '*) [[ $word == fd ]] ;;
        *) return 1 ;;
      esac ;;
    . | source) # a startup file or a venv, not a script that does the work
      arg=${part#"$word"}
      arg=${arg#"${arg%%[! ]*}"}
      arg=${arg%%[ ]*}
      arg=${arg##*/}
      case $arg in .* | activate*) return 1 ;; esac ;;
    git)
      case " $part " in
        *' --abort '* | *' --quit '* | *' --dry-run '* | *' --help '* | *' -h '*) return 1 ;;
        *' git tag '*) # only a tag with a message carries an address
          case " ${part#*git tag} " in
            *' -'[asmuF]* | *' -'[a-z][am]' '* | *' -'[a-z][a-z][am]' '*) return 0 ;;
            *' --annotate'* | *' --sign'* | *' --message'* | *' --file'* | *' --local-user'*) return 0 ;;
          esac
          return 1 ;;
      esac
      _coswitch_hold_may_commit "$part" ;;
    *)
      case ' cd pushd popd dirs pwd z zi j autojump ls ll la l eza exa lsd tree stat file du df
        cat bat less more head tail tac nl grep egrep fgrep rg ag wc sort uniq cut tr paste join column comm rev
        fold fmt split diff cmp sdiff delta sed awk gawk jq yq xxd od hexdump strings md5 md5sum shasum sha256sum
        cksum base64 echo printf print seq yes true false : test [ [[ expr bc cal date sleep basename dirname
        realpath readlink mktemp mkdir rmdir touch cp mv rm ln chmod chown tee tar zip unzip gzip gunzip pbcopy
        pbpaste env printenv export unset set setopt unsetopt typeset declare local read alias unalias hash rehash
        bindkey ulimit umask type which whence where whatis man tldr help info history fc clear reset tput stty
        exit logout return trap shopt bind ps top htop pgrep kill pkill killall jobs fg bg wait disown lsof uptime
        uname hostname whoami who w id groups sw_vers open xdg-open code cursor subl vi vim nvim nano emacs micro
        hx tmux screen brew direnv coswitch ' in
        *[[:space:]]"$word"[[:space:]]*) return 1 ;;
      esac
      case ${part#"$word"} in ' --version' | ' --help' | ' -V' | ' -h' | ' -v' | ' version' | ' help') return 1 ;; esac ;;
  esac
}

# Whether hold would ask coswitch about a line, as far as a shell can tell without it. $1 is the line, the
# alias it starts with opened up.
_coswitch_hold_looks() {
  [[ -n $1 ]] || return 1
  (( ${#1} <= 1000 )) || return 0
  if [[ $_coswitch_hold_mode == commits ]]; then
    _coswitch_hold_may_commit "${1//git tag/git status}" # a tag makes no commit
    return
  fi
  local _coswitch_hold_bare rest part nl=$'\n' tab=$'\t'
  _coswitch_hold_quoted "$1"
  # &> and >& send output somewhere and part no commands, and (( )) is arithmetic.
  rest=${_coswitch_hold_bare//'&>'/>}
  rest=${rest//'>&'/>}
  rest=${rest//'<&'/<}
  rest=${rest//'(('/ : }
  rest=${rest//"$tab"/ }
  rest=${rest//[\;\&\|\(\)\`]/$nl}$nl
  while [[ -n $rest ]]; do
    part=${rest%%"$nl"*}
    rest=${rest#*"$nl"}
    ! _coswitch_hold_acts "$part" || return 0
  done
  return 1
}

# Whether to say that a line goes out unchecked, and if so what, in _coswitch_hold_notice. coswitch says so
# itself when git or the contexts file let it down. When it was not heard from ($2 is 1), it is said of a
# line it would have been asked about. $1 is the command.
_coswitch_hold_unchecked() {
  local what=command
  if [[ -z ${2-} ]]; then
    case $_coswitch_hold_packet in
      'coswitch-hold-1 unchecked') what=commit ;;
      'coswitch-hold-1 unchecked command') ;;
      *) return 1 ;;
    esac
  else
    _coswitch_hold_looks "$1" && _coswitch_hold_there || return 1
    local _coswitch_hold_bare
    _coswitch_hold_plain "$1"
    case " ${_coswitch_hold_bare//[\;\&\|\(\)]/ } " in
      *[\ /]'git commit '* | *[\ /]'git merge '* | *[\ /]'git rebase '* | *[\ /]'git pull '*) what=commit ;;
      *[\ /]'git cherry-pick '* | *[\ /]'git revert '* | *[\ /]'git am '*) what=commit ;;
      *[\ /]'git -'[cC]' '*' commit '*) what=commit ;;
    esac
  fi
  _coswitch_hold_enabled || return 1
  _coswitch_hold_notice='hold: this command was not checked in time. It runs as this terminal is set.'
  [[ $what != commit ]] ||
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
