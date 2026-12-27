#!/bin/bash
# Run inside dbus-run-session on Linux, with an isolated, unlocked GNOME keyring.
set -euo pipefail
export XDG_DATA_HOME XDG_RUNTIME_DIR
XDG_DATA_HOME=$(mktemp -d)
XDG_RUNTIME_DIR=$(mktemp -d)
output=$(mktemp)
trap 'rm -rf "$XDG_DATA_HOME" "$XDG_RUNTIME_DIR" "$output"' EXIT
# The daemon also looks for old keyrings under HOME, so it gets an empty one. go below keeps yours.
printf 'test-keyring-password' | HOME=$XDG_DATA_HOME gnome-keyring-daemon --unlock --components=secrets
HOME=$XDG_DATA_HOME gnome-keyring-daemon --start --components=secrets
gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets \
  --method org.freedesktop.DBus.Peer.Ping
# Ask the bus who actually owns Secret Service, rather than trusting an installed binary.
owner=$(gdbus call --session --dest org.freedesktop.DBus --object-path /org/freedesktop/DBus \
  --method org.freedesktop.DBus.GetConnectionUnixProcessID org.freedesktop.secrets)
pid=$(printf '%s' "$owner" | sed -n 's/(uint32 \([0-9]*\),)/\1/p')
process=$(ps -p "$pid" -o args=)
printf 'Real Secret Service owner: %s\n' "$process"
[[ "$process" == *gnome-keyring-daemon* ]]
COSWITCH_REQUIRE_SECRET_SERVICE=1 go test -v -count=1 -timeout 2m ./e2e -run '^TestScripts$/^(secrets|secret-fix|first-hints|secret-prune|secret-removal|import-env|keychain-template|latest-word|import-reference|form-address|new-keychain|new-cancel)$' | tee "$output"
for scenario in secrets secret-fix first-hints secret-prune secret-removal import-env keychain-template latest-word import-reference form-address new-keychain new-cancel; do
  grep -Fq -- "--- PASS: TestScripts/$scenario " "$output"
done
