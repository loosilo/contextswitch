#!/bin/sh
# Builds a made-up world in a directory, to try coswitch or record it without touching your own
# accounts: a HOME of its own with an AWS SSO session and a local cluster, installed Python and
# Node versions, and a throwaway keychain. AWS is Floci, a local emulator (start it first with
# e2e/floci/start.sh); the real aws CLI and kubectl talk to it. Signing in to AWS SSO opens
# $BROWSER, which here approves the sign-in as you would in a browser.
#
#   e2e/floci/start.sh && e2e/sandbox.sh /tmp/cs-world && . /tmp/cs-world/env.sh && zsh -i
set -eu
[ $# -eq 1 ] || { echo "usage: e2e/sandbox.sh DIR" >&2; exit 2; }
mkdir -p "$1"
dir=$(cd "$1" && pwd)
repo=$(cd "$(dirname "$0")/.." && pwd)
home=$dir/home
rm -rf "$home" "$dir/bin"
mkdir -p "$dir/bin" "$home/.aws" "$home/.kube"

# $COSWITCH_BINARY tests a binary already built, such as a release, instead of this checkout.
if [ -n "${COSWITCH_BINARY:-}" ]; then
	cp "$COSWITCH_BINARY" "$dir/bin/coswitch"
else
	(cd "$repo" && e2e/gobuild.sh "$dir/bin/coswitch" ./cmd/coswitch)
fi
# From here on everything gets the sandbox's HOME (the build above had an empty one of its own)
# and none of the variables that name your own files, so nothing of yours is read or changed.
export HOME="$home"
unset XDG_CONFIG_HOME XDG_STATE_HOME XDG_DATA_HOME ZDOTDIR AWS_CONFIG_FILE AWS_SHARED_CREDENTIALS_FILE AWS_PROFILE
# $AWS and $KUBECTL name the binaries when they are not on PATH as aws and kubectl.
# Without them, only what needs no AWS or cluster works.
for tool in aws kubectl; do
	path=$(eval echo "\${$(echo $tool | tr a-z A-Z):-}")
	[ -n "$path" ] || path=$(command -v $tool || true)
	if [ -n "$path" ]; then ln -sf "$path" "$dir/bin/$tool"; else echo "sandbox: no $tool (set \$$(echo $tool | tr a-z A-Z))" >&2; fi
done
# Floci 2.5 rejects the dynamic loopback redirect used by the CLI's PKCE flow.
# Keep the real CLI, using its device flow when that option exists (AWS CLI 2.22+).
if [ -x "$dir/bin/aws" ]; then
	version=$("$dir/bin/aws" --version 2>&1)
	version=${version#aws-cli/}
	major=${version%%.*}
	minor=${version#*.}
	minor=${minor%%.*}
	if [ "$major" -gt 2 ] || { [ "$major" -eq 2 ] && [ "$minor" -ge 22 ]; }; then
		mv "$dir/bin/aws" "$dir/bin/aws-real"
		cp "$repo/e2e/aws-device-login.sh" "$dir/bin/aws"
		chmod +x "$dir/bin/aws"
	fi
fi
# The device page of Floci's sign-in: opening it approves the code.
cp "$repo/e2e/approve-sso.sh" "$dir/bin/approve-sso"
chmod +x "$dir/bin/approve-sso"

cat > "$home/.aws/config" <<'INI'
[default]
region = eu-west-1

[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-1
sso_registration_scopes = sso:account:access

# A profile that needs no sign-in, for trying what needs no AWS.
[profile local]
region = eu-west-1
INI

cat > "$home/.kube/config" <<'YAML'
apiVersion: v1
kind: Config
current-context: rancher-desktop
clusters:
- name: rancher-desktop
  cluster:
    server: https://127.0.0.1:6443
contexts:
- name: rancher-desktop
  context:
    cluster: rancher-desktop
    user: rancher-desktop
users:
- name: rancher-desktop
  user: {}
YAML

tool() { # dir, name, what it prints
	mkdir -p "$1"
	printf '#!/bin/sh\necho "%s"\n' "$3" > "$1/$2"
	chmod +x "$1/$2"
}
for v in 3.11.9 3.12.4; do tool "$home/.pyenv/versions/$v/bin" python "Python $v"; done
for v in 20.11.1 22.3.0; do tool "$home/.nvm/versions/node/v$v/bin" node "v$v"; done

keychain=
if [ "$(uname)" = Darwin ]; then
	keychain=$dir/coswitch.keychain-db
	rm -f "$keychain"
	# The keychain search list is kept under HOME, so this leaves yours alone.
	security create-keychain -p '' "$keychain"
	security set-keychain-settings "$keychain"
	security unlock-keychain -p '' "$keychain"
fi

cat > "$home/.zshrc" <<'ZSH'
eval "$(coswitch init zsh)"
setopt PROMPT_SUBST
unsetopt PROMPT_SP
unset zle_bracketed_paste
PROMPT='${DEMO_PROMPT:-%~}${COSWITCH_PROMPT:+ [$COSWITCH_PROMPT]} %# '
ZSH
cat > "$home/.bashrc" <<'BASH'
eval "$(coswitch init bash)"
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }\$ '
BASH

cat > "$dir/env.sh" <<ENV
export HOME='$home' ZDOTDIR='$home' PATH='$dir/bin:/usr/bin:/bin:/usr/sbin:/sbin'
export AWS_ENDPOINT_URL=http://localhost:4566 BROWSER='$dir/bin/approve-sso' COSWITCH_KEYCHAIN='$keychain'
export AWS_MAX_ATTEMPTS=1 AWS_PAGER=
# Ubuntu's /etc/zsh/zshrc runs compinit, which asks about insecure directories and waits for an answer. A
# variable reaches every zsh a script starts, whatever ZDOTDIR it sets; a .zshenv in the sandbox would not.
export skip_global_compinit=1
export HOMEBREW_PREFIX='$dir/brew' MISE_DATA_DIR='$dir/mise' SHELL=/bin/zsh TERM=xterm-256color EDITOR=vi
unset KUBECONFIG AWS_PROFILE AWS_CONFIG_FILE AWS_REGION AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY COSWITCH_STATE COSWITCH_CONTEXT COSWITCH_PROMPT
unset COSWITCH_CONFIG XDG_CONFIG_HOME XDG_STATE_HOME VIRTUAL_ENV
ENV
echo "$dir"
