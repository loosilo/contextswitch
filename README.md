# contextswitch

`coswitch` sets what one terminal points at (AWS profile, Kubernetes context and namespace, language
versions, git identity, variables and secrets) from named contexts, and prints every change it makes.

```text
$ coswitch use acme-dev
Switched this terminal to acme-dev: day to day.
  + AWS_PROFILE=acme-dev/AdministratorAccess   aws.profile, signed in, 1h00m left
  + AWS_REGION=eu-west-1                       aws.region
  + AWS_DEFAULT_REGION=eu-west-1               aws.region
  + KUBECONFIG=~/.local/state/coswitch/kube/39541.yaml:~/.kube/config:~/.config/coswitch/eks.kubeconfig   kubernetes.context, signs in as acme-dev/AdministratorAccess
  + APP_NAMESPACE=orders                       env.APP_NAMESPACE = ${kubernetes.namespace}
  ~ PATH +~/.pyenv/versions/3.11.9/bin +~/.nvm/versions/node/v20.11.1/bin   versions.python 3.11.9 (pyenv), versions.node 20.11.1 (nvm)
  + ~/.local/state/coswitch/kube/39541.yaml: kubectl uses context acme-dev/api, namespace orders   this terminal's kubeconfig
$ coswitch set namespace=payments
kubectl in this terminal uses namespace orders. Move it to namespace payments as well? [Y/n]
Set kubernetes.namespace to payments in this terminal only (was orders).
kubectl moves too. To stop this question, set kubernetes.kubectl_namespace in the config: ${kubernetes.namespace} to always follow, or a namespace.
  ~ APP_NAMESPACE=payments (was orders)   env.APP_NAMESPACE = ${kubernetes.namespace}
  ~ ~/.local/state/coswitch/kube/39541.yaml: kubectl uses context acme-dev/api, namespace payments (was orders)   this terminal's kubeconfig
Context acme-dev is unchanged in ~/.config/coswitch/config.yaml. Undo: coswitch back. Keep: coswitch save
$ kubectl get pods
No resources found in payments namespace.
```

Each line is one variable or file: `+` set, `~` changed, `-` unset, with the setting behind it on the
right. In a script nothing is asked: kubectl follows the namespace, as by default. Other terminals keep
what they had: the Kubernetes context lives in a kubeconfig file of this terminal's own, and
`~/.kube/config` is never written. Nothing happens when you `cd`.

## Install

macOS or Linux, zsh or bash. Building needs Go 1.26.

```sh
go install github.com/loosilo/contextswitch/cmd/coswitch@latest
```

Then add one line to `~/.zshrc` (or `~/.bashrc` with `bash`) and open a new terminal:

```sh
eval "$(coswitch init zsh)"
```

A program cannot change the variables of the shell that started it, so this defines a `coswitch`
function that applies what the binary prints on file descriptor 3. Before each prompt it checks one
variable, to switch back a context that has expired. That is all it does.

To use AWS you need the [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html),
and `kubectl` to use clusters.

## Use

```sh
coswitch discover                  # find your AWS SSO accounts, roles and EKS clusters
coswitch use acme-dev              # switch this terminal
coswitch set namespace=payments    # change one setting, in this terminal only
coswitch set namespace             # pick from the namespaces the cluster has
coswitch show acme-prod            # what switching would change, without switching
coswitch save                      # keep this terminal's changes in the context
coswitch back                      # undo the last switch or change
coswitch off                       # every variable back as it was before coswitch
coswitch run acme-prod -- kubectl get pods   # one command in a context
coswitch                           # the panel: browse, edit and switch contexts
```

`coswitch set` with no arguments lists every key, its value in this terminal and what it changes.
`coswitch show` says what this terminal has, and what was changed behind coswitch's back.

`discover` reads each `[sso-session]` in `~/.aws/config` and signs in only when the token has expired.
It writes one profile per account and role into a block of `~/.aws/config` marked as its own (profiles
you wrote are reused, and everything outside the block is kept byte for byte), and the EKS clusters into
`~/.config/coswitch/eks.kubeconfig`. In a terminal it then offers contexts for what it found.

## Config

`~/.config/coswitch/config.yaml`. Each key of a context is a plugin, and each plugin has its own keys,
so `namespace` sits under `kubernetes`. `coswitch edit` opens the file; with no file yet it starts from
one that explains every key, and it never saves an edit that does not read.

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

`${...}` in a value is another setting, so any setting can feed any variable: above, `APP_NAMESPACE`
follows the namespace, in `use` and in `set`.

`kubernetes.namespace` is the namespace of the context, and kubectl uses it too. To keep kubectl apart,
set `kubectl_namespace` (the namespace kubectl uses; `${kubernetes.namespace}` to always follow) or
`kubectl: false` (coswitch leaves kubectl alone). While neither is set, `coswitch set namespace=...`
asks in a terminal whether kubectl should move as well; answering no sets `kubectl_namespace` to where
kubectl already is.
`${namespace}` works when the short name belongs to one plugin only, `${context}` is the context's
name, and `${HOME}` is a variable.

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

```sh
coswitch secret set DB_PASSWORD     # asks without echo (or reads stdin), adds it to the context
coswitch secret import .env         # every line of a .env file; then delete the file
coswitch secret ls
```

The config names the keychain item, never the value. Values go to `security` (macOS) or `secret-tool`
(Linux) on stdin, so they do not show in the process list, and the terminal's own state keeps only a
hash of each one.

## Your own plugins

A plugin is any executable named `~/.config/coswitch/plugins/<name>` or `coswitch-<name>` on your
`PATH`. Asked `describe`, it prints its keys; asked `apply`, it gets its settings as `COSWITCH_<KEY>`
variables and prints `NAME=value` lines. It shows up in `set`, `show` and the panel like the others.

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
terminal and `!` when the context has `confirm: true`:

```sh
PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT    # zsh, with setopt PROMPT_SUBST
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1          # bash
```

## Limits

- AWS is the only cloud. There is no fish, Windows or team sync yet.
- On Linux, secrets need `secret-tool` and a running Secret Service (GNOME Keyring, KWallet). Without
  one, coswitch says so rather than keeping values in plain text.
- The tests run against [Floci](https://github.com/floci-io/floci), a local AWS emulator, not a real
  AWS organization. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
