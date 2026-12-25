#!/bin/sh
# COSWITCH_INSTALL_DIR changes the destination; COSWITCH_RELEASE_URL selects a release mirror;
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
asset="coswitch_${os}_${arch}"
work=$(mktemp -d)
staged=
trap 'rm -rf "$work"; if [ -n "$staged" ]; then rm -f "$staged"; fi' 0
trap 'exit 1' HUP INT TERM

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
# `gh auth token` only looks for a token. `gh auth status` also checks it online, so it fails when GitHub cannot
# be reached, which would turn verification off for anyone who can block the API but not the download.
# The release is on github.com whichever host gh defaults to. Under `curl | sh` stdin is this script, so gh gets none.
export GH_HOST=github.com
attested=
gh_note=
if ! command -v gh >/dev/null 2>&1; then
    gh_note="gh is not installed (https://cli.github.com)"
elif old=$(gh --version 2>/dev/null </dev/null |
    awk '/^gh version [0-9]/ {split($3, v, "."); if (v[1] < 2 || v[1] == 2 && v[2] < 62) print $3; exit}') &&
    [ -n "$old" ]; then # it refuses a genuine release: 2.49 and 2.55 do
    gh_note="gh $old is too old to check the build (it needs 2.62 or newer)"
elif ! gh attestation verify --help >/dev/null 2>&1 </dev/null; then
    gh_note="gh cannot run \`gh attestation verify\` (it needs gh 2.62 or newer)"
elif ! gh auth token --hostname github.com >/dev/null 2>&1 </dev/null; then
    gh_note="gh is not signed in to github.com (run gh auth login)"
elif gh attestation verify "$work/$asset" --repo "$repo" >"$work/gh-output" 2>&1 </dev/null; then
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

mkdir -p "$destination" || fail "could not create $destination"
[ ! -d "$destination/coswitch" ] || fail "$destination/coswitch is a directory"
staged=$(mktemp "$destination/.coswitch.XXXXXX") || fail "could not write to $destination"
if cp "$work/$asset" "$staged" && chmod 755 "$staged" && mv -f "$staged" "$destination/coswitch"; then
    staged=
else
    fail "could not install $destination/coswitch"
fi
printf 'Installed coswitch to %s/coswitch\n' "$destination" >&2
if [ -n "$attested" ]; then
    printf 'Verified with gh: a GitHub attestation shows it was built by %s.\n' "$repo" >&2
else
    printf 'Checked only that it matches the release'"'"'s checksums.txt, not who built it.\n' >&2
    printf '%s.\nThe build was not checked. To check it, run:\n' "$gh_note" >&2
    printf '  gh attestation verify %s --repo %s\n' "$(shell_quote "$destination/coswitch")" "$(shell_quote "$repo")" >&2
fi
path_line=
case ":${PATH-}:" in
    *:"$destination":*) ;;
    *)
        path_line=1
        printf 'Add this line to ~/.zshrc (or ~/.bashrc), above the coswitch line:\n' >&2
        if [ "$destination" = "$HOME/.local/bin" ]; then
            printf '%s\n' "export PATH=\"\$HOME/.local/bin:\$PATH\"" >&2
        else
            printf "export PATH=%s:\$PATH\n" "$(shell_quote "$destination")" >&2
        fi
        ;;
esac

# A Mac's terminal starts bash as a login shell, which reads the first of these files and not ~/.bashrc,
# so neither the PATH line nor coswitch's own would load.
case "$os/${SHELL-}" in
    Darwin/*/bash)
        login=.bash_profile
        for name in .bash_profile .bash_login .profile; do
            if [ -f "$HOME/$name" ]; then login=$name; break; fi
        done
        printf "A Mac's terminal starts bash with ~/%s, not ~/.bashrc.\n" "$login" >&2
        printf 'Unless that file already loads ~/.bashrc, add this line to it:\n' >&2
        printf '%s\n' '[ -r ~/.bashrc ] && . ~/.bashrc' >&2
        ;;
esac

# init refuses to run until coswitch is on PATH.
if [ -n "$path_line" ]; then
    printf 'Then open a new terminal, so that the PATH line takes effect.\n' >&2
fi

quoted=$(printf '%s' "$destination/coswitch" | sed "s/'/'\\\\''/g")
printf "Run '%s' init to set up your shell, then open a new terminal and run coswitch doctor\n" "$quoted" >&2
