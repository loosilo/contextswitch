#!/bin/sh
# COSWITCH_INSTALL_DIR changes the destination; COSWITCH_RELEASE_URL selects a release mirror;
# COSWITCH_VERSION selects a release by number when no mirror URL is given;
# COSWITCH_REPO (owner/name) selects the repository whose release is downloaded and whose build is verified.
set -eu

fail() {
    printf 'coswitch: %s\n' "$*" >&2
    exit 1
}

# Quote for a shell, so a printed command also works with spaces and apostrophes.
shell_quote() {
    case "$1" in
        *[!A-Za-z0-9_./-]*) printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")" ;;
        *) printf '%s' "$1" ;;
    esac
}

os=$(uname -s)
arch=$(uname -m)
case "$os/$arch" in
    Darwin/x86_64|Darwin/arm64|Linux/x86_64|Linux/aarch64) ;;
    *) fail "no binary for $os/$arch" ;;
esac

for command in curl awk mktemp; do
    command -v "$command" >/dev/null 2>&1 || fail "$command is required"
done
case "$os" in
    Darwin) command -v shasum >/dev/null 2>&1 || fail "shasum is required" ;;
    Linux) command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required" ;;
esac

destination=${COSWITCH_INSTALL_DIR:-"$HOME/.local/bin"}
case "$destination" in
    /*) ;;
    *) fail "COSWITCH_INSTALL_DIR must be an absolute path" ;;
esac
repo=${COSWITCH_REPO:-loosilo/contextswitch}
url=${COSWITCH_RELEASE_URL:-https://github.com/$repo/releases/latest/download}
if [ -z "${COSWITCH_RELEASE_URL:-}" ] && [ -n "${COSWITCH_VERSION:-}" ]; then
    requested=${COSWITCH_VERSION#v}
    printf '%s\n' "$requested" | awk 'NR > 1 || !/^[0-9]+\.[0-9]+\.[0-9]+$/ {exit 1}' ||
        fail "COSWITCH_VERSION must be a release number such as 0.2.1"
    url="https://github.com/$repo/releases/download/v$requested"
fi
asset="coswitch_${os}_${arch}"
work=$(mktemp -d)
staged=
# Closing a terminal can send a second HUP while cleanup is running.
trap 'trap "" HUP INT TERM; rm -rf "$work"; if [ -n "$staged" ]; then rm -f "$staged"; fi' 0
trap 'trap "" HUP INT TERM; exit 1' HUP INT TERM

download() {
    curl -fsSL --connect-timeout 10 --max-time 120 "$url/$1" -o "$work/$1" ||
        fail "could not download $1 from $url"
}
download "$asset"
download checksums.txt
awk -v asset="$asset" '$2 == asset {print; found++} END {if (found != 1) exit 1}' \
    "$work/checksums.txt" > "$work/selected-checksum" ||
    fail "checksums.txt must contain one checksum for $asset"
(
    cd "$work"
    case "$os" in
        Darwin) shasum -a 256 -c selected-checksum ;;
        Linux) sha256sum -c selected-checksum ;;
    esac
) >/dev/null 2>&1 || fail "checksum verification failed for $asset; nothing installed"

# Only a signed-in gh can fetch the attestation, so that is the only case where we claim more than the checksum.
# gh older than 2.62 is not asked: it refuses a genuine release, as 2.49 and 2.55 do.
# `gh auth token` only looks for a token. `gh auth status` also checks it online, so it fails when GitHub cannot
# be reached, which would turn verification off for anyone who can block the API but not the download.
# The release is on github.com whichever host gh defaults to. Under `curl | sh` stdin is this script, so gh gets none.
export GH_HOST=github.com
attested=
if command -v gh >/dev/null 2>&1 &&
    [ -z "$(gh --version 2>/dev/null </dev/null |
        awk '/^gh version [0-9]/ {split($3, v, "."); if (v[1] < 2 || v[1] == 2 && v[2] < 62) print $3; exit}')" ] &&
    gh attestation verify --help >/dev/null 2>&1 </dev/null &&
    gh auth token --hostname github.com >/dev/null 2>&1 </dev/null; then
    if gh attestation verify "$work/$asset" --repo "$repo" >"$work/gh-output" 2>&1 </dev/null; then
        attested=1
    else
        printf 'coswitch: gh could not verify %s:\n' "$asset" >&2
        sed -e '/^$/d' -e 's/^/  /' "$work/gh-output" >&2
        printf 'coswitch: nothing installed.\n' >&2
        printf 'If gh said "HTTP 404" or "no attestations found", GitHub has no record that\n' >&2
        printf '%s built this file: do not use it.\n' "$repo" >&2
        printf 'For any other error, check your connection and run the installer again.\n' >&2
        exit 1
    fi
fi

mkdir -p "$destination" || fail "could not create $destination"
[ ! -d "$destination/coswitch" ] || fail "$destination/coswitch is a directory"
staged=$(mktemp "$destination/.coswitch.XXXXXX") || fail "could not write to $destination"
if cp "$work/$asset" "$staged" && chmod 755 "$staged" && mv -f "$staged" "$destination/coswitch"; then
    staged=
else
    fail "could not install $destination/coswitch"
fi
# Sentences break between words on the terminal they are read on.
columns=$( (stty size </dev/tty) 2>/dev/null | awk '{print $2}')
say() {
    if [ "${columns:-0}" -gt 20 ] && command -v fold >/dev/null 2>&1; then
        printf '%s\n' "$*" | fold -s -w "$columns" | sed 's/ *$//' >&2
    else
        printf '%s\n' "$*" >&2
    fi
}

# A path as a person writes it, with ~ for their home.
tilde() {
    case "$1" in
        "$HOME"/*) printf '~%s' "${1#"$HOME"}" ;;
        *) printf '%s' "$1" ;;
    esac
}

version=$("$destination/coswitch" --version 2>/dev/null </dev/null | awk 'NR == 1 {sub(/^v/, "", $2); print $2}') || version=
said="coswitch ${version:+$version }is in $(tilde "$destination"). Its checksum matches the release"
if [ -n "$attested" ]; then
    say "$said, and GitHub attests that $repo built it."
else
    say "$said. Who built it was not checked."
fi

# The folder is always quoted: `coswitch init --uninstall` knows the line in that form.
if [ "$destination" = "$HOME/.local/bin" ]; then
    export_line="export PATH=\"\$HOME/.local/bin:\$PATH\""
else
    export_line="export PATH='$(printf '%s' "$destination" | sed "s/'/'\\\\''/g")':\"\$PATH\""
fi
path_line= # what this window lacks
case ":${PATH-}:" in
    *:"$destination":*) ;;
    *) path_line=$export_line ;;
esac

ask() { # Enter is yes, and anything that is no answer is asked again.
    while :; do
        printf '%s [Y/n] ' "$1" >/dev/tty
        IFS= read -r answer </dev/tty || return 1
        case "$answer" in
            '' | y | Y | yes) return 0 ;;
            n | N | no) return 1 ;;
        esac
    done
}

append() { # file, line
    if [ -s "$1" ] && [ -n "$(tail -c 1 "$1")" ]; then echo >>"$1" || fail "could not write to $1"; fi
    printf '%s\n' "$2" >>"$1" || fail "could not write to $1"
}

# Says that two names are one file, whichever of them is a link to the other.
same_file() {
    [ -n "$(find -L "$1" -prune -samefile "$2" 2>/dev/null)" ]
}

# Says that a file given puts the folder on PATH, written in any of the usual ways.
sets_path() {
    rest=${destination#"$HOME"}
    spelled=$destination
    if [ "$rest" != "$destination" ]; then spelled=$(printf '%s\n' "$destination" "\$HOME$rest" "\${HOME}$rest" "~$rest"); fi
    grep -hsE '^[[:space:]]*(export[[:space:]]+|typeset[[:space:]].*)?(PATH|path)\+?=' "$@" |
        tr ":\"' =();" '\n' | grep -qxF -e "$spelled"
}

# A release from before `coswitch init` could do all of this: this script and the program can be published
# minutes apart. It adds the same lines, marked the same, after showing them. Delete it once the latest release
# has `init --contexts`.
set_up_for_an_older_release() {
    if [ "$shell" = zsh ]; then rc=${ZDOTDIR:-$HOME}/.zshrc; else rc=$HOME/.bashrc; fi
    line="eval \"\$(coswitch init $shell)\" # added by coswitch"
    present=
    if grep -qs "^[^#]*coswitch init $shell" "$rc"; then present=1 line=; fi
    # This window's PATH may have been typed into it. A coswitch line that is there already is
    # trusted to work; before the first one, only a startup file says that a new window has the folder.
    needed=1
    if [ -z "$path_line" ]; then
        case $destination in /usr/local/bin | /usr/bin | /bin) needed= ;; esac
        if [ -n "$present" ]; then needed=; fi
    fi
    if [ "$shell" = bash ]; then
        if sets_path "$rc"; then needed=; fi
    elif [ "$os" = Darwin ]; then # a login shell, which reads .zprofile too
        if sets_path "$HOME/.zshenv" "${ZDOTDIR:-$HOME}/.zshenv" "${ZDOTDIR:-$HOME}/.zprofile" "$rc"; then needed=; fi
    else
        if sets_path "$HOME/.zshenv" "${ZDOTDIR:-$HOME}/.zshenv" "$rc"; then needed=; fi
    fi
    path=
    if [ -n "$needed" ]; then path="$export_line # added by coswitch"; fi
    if [ -n "$present" ] && [ -n "$path" ]; then
        say "Add this line to $(tilde "$rc"), above the coswitch line:"
        printf '  %s\n' "$path" >&2
        path=
    fi
    login=
    if [ "$os/$shell" = Darwin/bash ]; then
        login=$HOME/.bash_profile
        for name in .bash_profile .bash_login .profile; do
            if [ -f "$HOME/$name" ]; then login=$HOME/$name; break; fi
        done
        # Not where the two are one file, or one of them loads the other already.
        if same_file "$login" "$rc" || grep -qs '^[^#]*\.bashrc' "$login" ||
            grep -qs "^[^#]*$(basename "$login")" "$rc"; then
            login=
        fi
    fi
    for file in "$rc" ${login:+"$login"}; do
        if [ -L "$file" ] && [ ! -e "$file" ]; then
            say "$(tilde "$file") is a link to a file that is not there. Repair it, then run the install line again."
            return
        fi
    done
    if [ -z "$path$line$login" ]; then return; fi
    say ""
    if [ -n "$path$line" ]; then
        say "So that every new terminal has it, this goes at the end of $(tilde "$rc"):"
        [ -z "$path" ] || printf '  %s\n' "$path" >&2
        [ -z "$line" ] || printf '  %s\n' "$line" >&2
    fi
    question="Add it?"
    login_line='[ -r ~/.bashrc ] && . ~/.bashrc # added by coswitch'
    if [ -n "$login" ]; then
        if [ -n "$path$line" ]; then
            say "and this in $(tilde "$login"), the file a Mac's terminal reads first:"
            question="Add both?"
        else
            say "So that every new terminal has it, this goes in $(tilde "$login"), the file a Mac's terminal reads first:"
        fi
        printf '  %s\n' "$login_line" >&2
    fi
    # Nothing is written unless all of it can be.
    for file in ${path:+"$rc"} ${line:+"$rc"} ${login:+"$login"}; do
        if [ -e "$file" ] && [ ! -w "$file" ]; then
            say "$(tilde "$file") is read-only; add the lines above to it with your dotfile manager."
            return
        fi
    done
    if ! ask "$question"; then
        say ""
        say "Nothing was added. To be asked again, run the install line again."
        return
    fi
    [ -z "$path" ] || append "$rc" "$path"
    [ -z "$line" ] || append "$rc" "$line"
    [ -z "$login" ] || append "$login" "$login_line"
    say ""
    # True with the restart that ends the line on the page, and without it.
    say "Added. If coswitch is not found here, type: exec \"\$SHELL\""
    say "coswitch never switches by itself."
    if [ ! -e "${XDG_CONFIG_HOME:-$HOME/.config}/coswitch/config.yaml" ]; then
        say ""
        say "Next, go to a folder you work in and type: coswitch"
        say "Press + to give that work a name and say what it needs."
    fi
    say ""
}

# The program's path as it is typed.
again=$(tilde "$destination/coswitch")
case "$again" in
    *[!A-Za-z0-9_./~-]*) again=$(shell_quote "$destination/coswitch") ;;
esac

# Where somebody can answer, the program asks its questions. A CI job or a build has no terminal: it is
# asked nothing, and no startup file is changed.
if [ -z "${CI-}" ] && (: </dev/tty >/dev/tty) 2>/dev/null; then
    # On macOS, sh can set its own unexported SHELL when the caller supplied none.
    shell=$(printenv SHELL) || shell=
    shell=${shell##*/}
    case $shell in
        zsh | bash)
            case $("$destination/coswitch" init --help 2>/dev/null </dev/null) in
                *--contexts*)
                    COSWITCH_FROM_INSTALLER=1 COSWITCH_INSTALL_DIR="$destination" \
                        "$destination/coswitch" init </dev/tty >/dev/tty 2>&1
                    ;;
                *) set_up_for_an_older_release ;;
            esac
            ;;
        '')
            say ""
            say "\$SHELL is not set, so no startup file was changed. For zsh, run:"
            printf '  SHELL=/bin/zsh %s init\n' "$again" >&2
            ;;
        *)
            say ""
            say "coswitch sets up zsh and bash, and your shell is $shell, so no startup file was changed. The program is $again."
            ;;
    esac
else
    say ""
    say "Nobody is here to answer, so no startup file was changed."
    if [ -n "$path_line" ]; then
        say "A script finds coswitch after this line:"
        printf '  %s\n' "$path_line" >&2
    fi
    say "To set up your shell, run this in a terminal: $again init"
fi
