#!/bin/sh
# Floci 2.5 requires an exact redirect URI, while PKCE clients choose a new loopback port.
if [ "$1 ${2:-}" = "sso login" ]; then
	exec "$(dirname "$0")/aws-real" "$@" --use-device-code
fi
exec "$(dirname "$0")/aws-real" "$@"
