#!/bin/sh
# COSWITCH_INSTALL_DIR changes the destination; COSWITCH_RELEASE_URL selects a release mirror.
set -eu

fail() {
    printf 'coswitch: %s\n' "$*" >&2
    exit 1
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
url=${COSWITCH_RELEASE_URL:-https://github.com/loosilo/contextswitch/releases/latest/download}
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

mkdir -p "$destination" || fail "could not create $destination"
[ ! -d "$destination/coswitch" ] || fail "$destination/coswitch is a directory"
staged=$(mktemp "$destination/.coswitch.XXXXXX") || fail "could not write to $destination"
if cp "$work/$asset" "$staged" && chmod 755 "$staged" && mv -f "$staged" "$destination/coswitch"; then
    staged=
else
    fail "could not install $destination/coswitch"
fi
printf 'Installed coswitch to %s/coswitch (checksum verified)\n' "$destination" >&2
case ":${PATH-}:" in
    *:"$destination":*) ;;
    *)
        printf 'Add this line to ~/.zshrc (or ~/.bashrc), above the coswitch line:\n' >&2
        if [ "$destination" = "$HOME/.local/bin" ]; then
            printf '%s\n' "export PATH=\"\$HOME/.local/bin:\$PATH\"" >&2
        else
            # Quote the literal directory so the hint also works with spaces and apostrophes.
            quoted=$(printf '%s' "$destination" | sed "s/'/'\\\\''/g")
            printf "export PATH='%s':\$PATH\n" "$quoted" >&2
        fi
        ;;
esac
