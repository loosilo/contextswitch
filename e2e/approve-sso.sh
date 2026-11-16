#!/bin/sh
# Opening Floci's device page approves the sandbox's SSO sign-in.
# Always exit successfully so Python's webbrowser cannot fall back to a real browser on failure.
curl --connect-timeout 1 --max-time 5 -fsS "$1" >/dev/null ||
	echo "sandbox: SSO approval failed for $1" >&2
