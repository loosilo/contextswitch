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

(cd "$repo" && go build -o "$dir/bin/coswitch" ./cmd/coswitch)
# $AWS and $KUBECTL name the binaries when they are not on PATH as aws and kubectl.
# Without them, only what needs no AWS or cluster works.
for tool in aws kubectl; do
	path=$(eval echo "\${$(echo $tool | tr a-z A-Z):-}")
	[ -n "$path" ] || path=$(command -v $tool || true)
	if [ -n "$path" ]; then ln -sf "$path" "$dir/bin/$tool"; else echo "sandbox: no $tool (set \$$(echo $tool | tr a-z A-Z))" >&2; fi
done
# The device page of Floci's sign-in: opening it approves the code.
printf '#!/bin/sh\ncurl -sf "$1" >/dev/null\n' > "$dir/bin/approve-sso"
chmod +x "$dir/bin/approve-sso"

cat > "$home/.aws/config" <<'INI'
[default]
region = eu-west-1

[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-1
sso_registration_scopes = sso:account:access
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
	before=$(security list-keychains -d user | tr -d '"' | xargs)
	security create-keychain -p '' "$keychain"
	# create-keychain adds it to the search list; put the list back exactly as it was.
	# shellcheck disable=SC2086
	security list-keychains -d user -s $before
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
export AWS_ENDPOINT_URL=http://localhost:4566 BROWSER='$dir/bin/approve-sso %s' COSWITCH_KEYCHAIN='$keychain'
export HOMEBREW_PREFIX='$dir/brew' MISE_DATA_DIR='$dir/mise' SHELL=/bin/zsh TERM=xterm-256color EDITOR=vi
unset KUBECONFIG AWS_PROFILE AWS_CONFIG_FILE AWS_REGION AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY COSWITCH_STATE COSWITCH_CONTEXT COSWITCH_PROMPT
unset COSWITCH_CONFIG XDG_CONFIG_HOME XDG_STATE_HOME VIRTUAL_ENV
ENV
echo "$dir"
