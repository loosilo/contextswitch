# contextswitch

> Switch a terminal's whole working environment with one command, and see every change it makes.

[![Go 1.26](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS | Linux](https://img.shields.io/badge/platform-macOS%20%7C%20Linux-lightgrey)](#limits)
[![zsh | bash](https://img.shields.io/badge/shell-zsh%20%7C%20bash-4EAA25?logo=gnubash&logoColor=white)](#install)
[![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

<p align="center">
  <img src="assets/demo.svg" alt="A terminal runs coswitch use acme-dev, which sets AWS_PROFILE, KUBECONFIG and PATH, then coswitch set namespace=payments, which moves kubectl to the payments namespace in that terminal only" width="100%">
</p>

**coswitch** puts an AWS profile, a Kubernetes context and namespace, language versions, a git identity,
variables and keychain secrets under one name, and switches one terminal to all of them at once. It prints
one line per change, with the setting behind it. Other terminals keep what they had, `~/.kube/config` is
never written, and nothing happens when you `cd`.

For production, `confirm: true` asks why before switching. With `expires: 1h`, the terminal switches
back at the next prompt after an hour. See [Config](#config), or run one command in a context
without switching this terminal.

## Alongside your existing tools

| If you use | Where coswitch fits |
| --- | --- |
| [kubectx](https://github.com/ahmetb/kubectx) or [kubie](https://github.com/kubie-org/kubie) | A normal kubectx switch changes the context for every terminal reading the same kubeconfig; coswitch changes it for this terminal. kubie already isolates Kubernetes per shell. coswitch also groups the cluster and namespace with your AWS profile, git identity and variables. |
| [aws-vault](https://github.com/ByteNess/aws-vault) or [Granted](https://github.com/fwdcloudsec/granted) | Keep them for their credential workflows. coswitch selects an AWS profile alongside the rest of a context and signs in through the AWS CLI for SSO profiles. It does not replace their credential storage or role chaining. |
| [direnv](https://github.com/direnv/direnv) or [mise](https://github.com/jdx/mise) | Keep directory-based setup or version installs. coswitch switches only when you ask, prints each change, and can select versions mise already installed. Directory hooks can still change the same variables; choose which tool owns each setting. |

## Install

macOS or Linux (Intel or ARM), zsh or bash. No Go needed. Binary releases are not published yet;
the install command below will work after the first release is published.

Install the latest release to `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh
```

The [installer](install.sh) needs curl and uses macOS's `shasum` or Linux's `sha256sum`.
It replaces `coswitch` in that directory without sudo. If needed, it explains how to add
the install directory to PATH. For another directory, use
`COSWITCH_INSTALL_DIR=/your/bin sh` instead of `sh` above.

The installer checks the download against the release's `checksums.txt`, which catches a damaged download but not a replaced release. With a signed-in [GitHub CLI](https://cli.github.com) (2.49 or newer) it also verifies the build attestation and refuses a file this repository did not build; without one, it says only the checksum was checked and prints the command to verify the build.

For zsh, add these lines to `~/.zshrc`:

```sh
export PATH="$HOME/.local/bin:$PATH"
eval "$(coswitch init zsh)"
```

For bash, add these lines to `~/.bashrc`:

```sh
export PATH="$HOME/.local/bin:$PATH"
eval "$(coswitch init bash)"
```

With a custom install directory, use the installer's printed PATH line instead. Open a new terminal.

This defines a `coswitch` function that applies what the binary prints, since a program cannot change
its shell's variables. Before each prompt it checks one variable, to switch back an expired context.

AWS needs the [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html),
and clusters need `kubectl`.

`discover` asks which `[sso-session]` of `~/.aws/config` to read, then prints its plan and asks
before writing. It writes the contexts you keep and a profile for each role they use, into a block
of `~/.aws/config` marked as its own; everything outside the block is kept byte for byte. Their EKS
clusters go to `~/.config/coswitch/eks.kubeconfig`. `coswitch discover --dry-run` only prints the
plan, and `coswitch discover --undo` puts back the files from before.

## First switch without AWS

After installing and opening a new terminal, create a context with an environment variable and a git
identity. No AWS account, AWS CLI or Kubernetes cluster needed.

For a fresh setup, paste this into your shell. If you already have contexts, add `demo` under your
existing `contexts:` instead of replacing the file. With `XDG_CONFIG_HOME` set, use that directory
instead of `~/.config`.

```sh
mkdir -p ~/.config/coswitch
cat > ~/.config/coswitch/config.yaml <<'YAML'
contexts:
  demo:
    env:
      APP_ENV: development
    git:
      name: Example Developer
      email: developer@example.com
YAML
coswitch use demo
```

The switch prints each change (`12345` is this terminal’s process ID):

```text
Switched this terminal to demo.
  + KUBECONFIG=~/.local/state/coswitch/kube/12345.yaml   kubernetes.context
  + GIT_AUTHOR_NAME=Example Developer                    git.name
  + GIT_COMMITTER_NAME=Example Developer                 git.name
  + GIT_AUTHOR_EMAIL=developer@example.com               git.email
  + GIT_COMMITTER_EMAIL=developer@example.com            git.email
  + APP_ENV=development                                  env.APP_ENV
  + ~/.local/state/coswitch/kube/12345.yaml: kubectl has no context   this terminal's kubeconfig
```

Check what this shell now uses:

```sh
printf '%s\n' "$APP_ENV" "$GIT_AUTHOR_NAME" "$GIT_AUTHOR_EMAIL"
```

```text
development
Example Developer
developer@example.com
```

Git reads those identity variables for commits in this terminal. Your global git config stays as it was.
A context without kubectl gives this terminal no cluster until you switch to one that has it.
A hand-written `env.KUBECONFIG` picks its own file; `kubectl: false` leaves kubectl alone.
`back` and `off` restore the previous kubeconfig; `~/.kube/config` stays unchanged.
Inspect the context, then restore the variables from before the switch:

```sh
coswitch show
coswitch off
```

## Add AWS and Kubernetes

With an AWS SSO session configured in `~/.aws/config`, discover accounts, roles and EKS clusters:

```sh
coswitch discover
coswitch list
```

Use the list to find your context names. The examples below use `acme-dev` and `acme-prod`;
replace both with names from your list. Discovery needs an `[sso-session]`; skip it if
you only need the other plugins. You can also add an existing AWS profile or Kubernetes context by
hand, as in [Config](#config).

When using an aws-vault or Granted shell, omit the `aws` section to keep its credentials.
Setting `aws.profile` unsets `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`
in this terminal so the selected profile takes effect. `coswitch off` restores them.

These are separate examples:

- `use` switches this terminal. `set` changes a setting or opens a picker when you omit its value.
- `show` previews a named context. `show -v` prints this terminal's variables in full.
- `save` keeps your changes in the context. `back` undoes the last switch or change.
- `off` restores the variables from before coswitch. `run` uses a context for one command.
- Running `coswitch` alone opens the panel to browse, edit and switch contexts.

```sh
coswitch use acme-dev
coswitch set namespace=payments
coswitch set namespace
coswitch show acme-prod
coswitch show -v
coswitch save
coswitch back
coswitch off
coswitch run acme-prod -- kubectl get pods
coswitch
```

## Config

Contexts live in `~/.config/coswitch/config.yaml`, one plugin per key. `coswitch edit` opens it,
starting from a file that explains every key, and refuses to save an edit that does not parse.

```yaml
contexts:
  acme-dev:
    description: day to day
    aws:
      profile: acme-dev/AdministratorAccess
      region: eu-west-1
    kubernetes:
      context: acme-dev/api
      namespace: orders
    versions:
      python: "3.11"
      node: "20"
    env:
      APP_NAMESPACE: ${kubernetes.namespace}   # for your own scripts and tools
    secrets:
      DB_PASSWORD: acme-dev/DB_PASSWORD           # the value is in the keychain, under this name

  acme-prod:
    extends: acme-dev
    description: production, read-only
    confirm: true          # asks why before switching, and keeps the reason in history
    expires: 1h            # then this terminal switches back
    aws:
      profile: acme-prod/ReadOnly
    kubernetes:
      context: acme-prod/api
```

`${...}` refers to another setting (`${kubernetes.namespace}`, or `${namespace}` when only one plugin
has that key), `${context}` to the context's name, and anything else to a variable such as `${HOME}`.

kubectl follows `kubernetes.namespace` unless you set `kubectl_namespace` (its own namespace) or
`kubectl: false` (leave kubectl alone). While neither is set, `coswitch set namespace=...` asks in a
terminal and follows in a script.

| Plugin | Keys | What it changes |
| --- | --- | --- |
| aws | profile, region | `AWS_PROFILE`, `AWS_REGION`, `AWS_DEFAULT_REGION`; signs in to AWS SSO first when the token has expired |
| kubernetes | context, namespace, kubectl_namespace, kubectl | `KUBECONFIG`, with this terminal's own kubeconfig first; EKS clusters sign in with this terminal's AWS role when it is in the cluster's account |
| versions | python, node, go | `PATH`, from what pyenv, uv, mise, nvm, fnm or Homebrew installed |
| venv | path | `VIRTUAL_ENV` and `PATH`, as `bin/activate` would |
| git | name, email, signing_key | `GIT_AUTHOR_*`, `GIT_COMMITTER_*`, `GIT_CONFIG_*`; never `git config --global` |
| docker | context | `DOCKER_CONTEXT` |
| env | any NAME | that variable |
| secrets | any NAME | that variable, from the macOS Keychain or Secret Service |

## Secrets

`set` asks without echo (or reads stdin) and adds the secret to the context.
`import` stores every line of a `.env` file; delete the file afterwards.

```sh
coswitch secret set DB_PASSWORD
coswitch secret import .env
coswitch secret ls
```

The config names the keychain item, never the value. Values reach `security` (macOS) or
`secret-tool` (Linux) on stdin, so they never show in the process list.

## Your own plugins

A plugin is any executable at `~/.config/coswitch/plugins/<name>` or named `coswitch-<name>` on your
`PATH`. `describe` prints its keys; `apply` gets its settings as `COSWITCH_<KEY>` and prints
`NAME=value` lines.

```sh
#!/bin/sh
# ~/.config/coswitch/plugins/terraform, used as  terraform: {workspace: staging}
case $1 in
  describe) printf 'workspace\tTerraform workspace\n' ;;
  apply)    echo "TF_WORKSPACE=$COSWITCH_WORKSPACE" ;;
esac
```

## Prompt

`coswitch` sets `COSWITCH_PROMPT` to the context's name, with `*` when something was changed in this
terminal and `!` when the context has `confirm: true`.

In zsh, enable prompt substitution and add the context:

```sh
setopt PROMPT_SUBST
PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT
```

In bash:

```sh
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1
```

## Limits

- AWS is the only cloud. There is no fish, Windows or team sync yet.
- On Linux, secrets need `secret-tool` and a running Secret Service (GNOME Keyring, KWallet). Without
  one, coswitch says so rather than keeping values in plain text.
- The tests run against [Floci](https://github.com/floci-io/floci), a local AWS emulator, not a real
  AWS organization. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Reporting a problem

[Open a bug report](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml)
for a bug, and report a security vulnerability privately as [SECURITY.md](SECURITY.md) describes.
What changed in each release is in [CHANGELOG.md](CHANGELOG.md).

## License

[MIT](LICENSE)
