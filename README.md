# contextswitch

[![CI](https://github.com/loosilo/contextswitch/actions/workflows/ci.yml/badge.svg?branch=next&event=push)](https://github.com/loosilo/contextswitch/actions/workflows/ci.yml?query=branch%3Anext)

**Switch this terminal's AWS profile and Kubernetes context together. Your other terminals stay where they are.**

It's for people with a lot of AWS accounts and clusters. Usually you set the account with `AWS_PROFILE` and the cluster with `kubectl config use-context` or kubectx. Changing one doesn't change the other, and `use-context` writes `~/.kube/config`, so every terminal that reads it moves.

With contextswitch you save the two under one name, called a context, and its command, `coswitch`, switches one terminal to that name. Type `coswitch` by itself and it opens a screen called Here. It shows what this terminal points at, and `/` finds another name from a few letters.

<img src="assets/demo.gif" width="640" alt="Recording of coswitch with 30 made-up AWS accounts. A switch to ledger-dev moves AWS and kubectl together. Then only the AWS profile is taken from data-lake-dev.">

macOS and Linux, Intel and ARM, zsh and bash. MIT license.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh
```

Stuck, or want to update or remove it? See [troubleshooting](docs/troubleshooting.md).

If the installer prints a `PATH` line, add it to `~/.zshrc` or `~/.bashrc` and open a new terminal.

A new terminal on a Mac starts bash as a login shell, which doesn't read `~/.bashrc` by itself. If you use bash, put this line in the first of `~/.bash_profile`, `~/.bash_login` and `~/.profile` that you have, or in a new `~/.bash_profile` if you have none. Skip it if that file already loads `~/.bashrc`:

```sh
[ -r ~/.bashrc ] && . ~/.bashrc
```

Then set up your shell:

```sh
coswitch init
```

It asks before adding one line to `~/.zshrc` or `~/.bashrc`, then asks where to keep your contexts (press Enter for the default). Open a new terminal afterwards, and `coswitch doctor` will tell you if anything's missing and how to fix it.

The [installer](install.sh) puts the binary in `~/.local/bin` without sudo, or in `COSWITCH_INSTALL_DIR`. It checks the download against the release's `checksums.txt`, which catches a damaged file but not a replaced release. If you have the [GitHub CLI](https://cli.github.com) 2.49 or newer and you're signed in, it also checks that the file was built by this repository. If you don't, it says so.

## Try it without an AWS account

This makes two pretend AWS profiles and two pretend kube contexts in a folder of their own, so your real config isn't touched. You don't need a cluster or the AWS CLI.

```sh
mkdir ~/coswitch-demo && cd ~/coswitch-demo

printf '[profile demo-shop]\n[profile demo-data]\n' > aws

cat > kube <<'EOF'
apiVersion: v1
kind: Config
clusters: [{name: demo, cluster: {server: "https://127.0.0.1:6443"}}]
users: [{name: demo, user: {}}]
contexts:
- {name: demo-shop, context: {cluster: demo, user: demo}}
- {name: demo-data, context: {cluster: demo, user: demo}}
EOF

cat > contexts.yaml <<'EOF'
contexts:
  shop:
    aws: {profile: demo-shop}
    kubernetes: {context: demo-shop, namespace: orders}
  data:
    aws: {profile: demo-data}
    kubernetes: {context: demo-data, namespace: reports}
EOF

export AWS_CONFIG_FILE=$PWD/aws KUBECONFIG=$PWD/kube COSWITCH_CONFIG=$PWD/contexts.yaml
coswitch use shop
```

```text
Switched to shop
  AWS        demo-shop  was not set
  kubectl    demo-shop  was none
  namespace  orders
```

In this terminal, `kubectl` now reads a small kubeconfig that `coswitch` writes for it, so yours is never edited. Open a second terminal and nothing there has changed.

AWS and kubectl don't have to come from the same name. Each is a "lane", and you can take either one from another context. Keep the cluster and take the AWS profile from `data`:

```sh
coswitch take aws data
```

```text
Took aws from data, in this terminal only.
  demo-shop → demo-data
  ~ AWS_PROFILE=demo-data (was demo-shop)   aws.profile
shop's other lanes and ~/coswitch-demo/contexts.yaml are unchanged. Undo:
coswitch back
```

Now run `coswitch` to see the mix on the Here screen, and press `q` to leave. `coswitch off` puts your variables back:

```sh
coswitch off
```

When you're done, close this terminal and delete `~/coswitch-demo`.

## Use your own accounts

With AWS SSO, `discover` makes your contexts for you. It needs the [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html), an `[sso-session]` in `~/.aws/config` (`aws configure sso-session` makes one) and `kubectl` if you use clusters. In a new terminal:

```sh
coswitch discover --dry-run
```

`discover` makes a context for every role in every account, with the account's EKS clusters. It looks for clusters in your SSO session's region, unless you say where with `--region`, or with `regions` under `discover:` in your contexts file. Start with `--dry-run`: it prints the plan without changing your contexts, AWS config or kubeconfigs, though it may sign you in to AWS first. Without it you see the plan and are asked once before anything is written. With `--yes` or `--json`, or without a terminal (in CI, say, or with input piped in), it writes without asking.

```sh
coswitch discover
coswitch list
```

It writes your contexts, `~/.config/coswitch/eks.kubeconfig` and a block of `~/.aws/config` marked as its own, and leaves your own profiles as they are. `coswitch discover --undo` puts back the files from before the last run. It changes nothing if you've edited one of them since, or while this terminal or a context of yours still uses a profile it would remove, and it says why.

No AWS SSO, or only `kubectl`? Run `coswitch` and press `+`: name the context, pick from your AWS profiles and your kube contexts, and `save` switches to it. To write contexts by hand instead, use `coswitch edit`; from the empty file `init` writes, it opens with an example made from your own profiles and kube contexts.

An account with `prod` or `production` in its name, as a word of its own, gets `confirm: true`. Switching to it asks why and keeps your answer in `coswitch history`, but the question only comes at the switch, so whatever you type afterwards just runs.

## Everyday

On the Here screen, `1`–`5` go to a recent context, `/` finds any, `a` and `k` switch AWS or kubectl alone, `r` puts a changed lane back, `s` saves a mix as a new context, and `?` lists the keys.

The same things are commands. `coswitch --help` lists them:

```text
Change this terminal:
  use         Switch this terminal to a context
  lane        Switch one lane of this terminal alone
  take        Take one lane from another context, leaving the others as they are
  set         Change settings in this terminal only, not the saved context
  reset       Put lanes and settings back as this terminal's context has them
  save        Save this terminal's changes to its context, or as a new one
  back        Undo the last switch or change in this terminal
  off         Put back every variable coswitch changed in this terminal
  run         Run one command in a context, without switching this terminal

See:
  show        Show this terminal, or what switching to a context would change
  list        List the contexts
  history     Show past switches and runs, with the reasons given
  doctor      Check shell setup, AWS CLI v2, SSO sign-ins and kubectl
  help        Show help for a command

Set up:
  edit        Open the config file in your editor; a broken edit is never saved
  discover    Make a context for every AWS SSO role, with its EKS clusters
  secret      Keep secret values in the system keychain, not in files
  init        Set up this shell, or print its shell function
  completion  Print shell completions
```

`coswitch show NAME` previews the variables and files a switch would change. Changing directory never switches anything.

## Compared with other tools

| Tool | What it does | Pick it instead when |
| --- | --- | --- |
| [kubectx `-s`](https://github.com/ahmetb/kubectx#kubectx) ([since March 2026](https://github.com/ahmetb/kubectx/releases/tag/v0.10.0)) | Starts a shell that has one Kubernetes context only. `-r` starts one where writes are blocked. | You only switch clusters, or you want writes blocked. |
| [kubie](https://github.com/kubie-org/kubie#usage) | Switches context and namespace per shell, and runs a command across every context that matches a pattern. | You only need Kubernetes, or one command on many clusters. Its author [wrote that they had no time for it](https://github.com/kubie-org/kubie/issues/385) and has since added other maintainers. |
| [ctx](https://github.com/vlebo/ctx) | Puts an AWS profile and a Kubernetes cluster in one context, [per shell](https://github.com/vlebo/ctx/blob/main/docs/guides/tips.md#per-shell-isolation), and asks before production. Also GCP, Azure, VPNs, SSH tunnels and secret managers. | You need other clouds, or a VPN or tunnel to come up with the switch. |

`ctx` already pairs AWS with Kubernetes, so that alone isn't new. If you try `coswitch`, try it for Here, for taking one lane from another context, and for building the list from AWS SSO.

Using [aws-vault](https://github.com/ByteNess/aws-vault) or [Granted](https://github.com/fwdcloudsec/granted) for credentials? Keep them, and leave the `aws` section out of those contexts: setting a profile [unsets their keys](#what-a-profile-unsets) in that terminal.

## Config

Contexts live in `~/.config/coswitch/config.yaml`. `coswitch edit` opens it and won't save an edit that doesn't parse. `coswitch set` with nothing after it lists every key and what it changes.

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
    env:
      APP_NAMESPACE: ${kubernetes.namespace}   # for your own scripts
    secrets:
      DB_PASSWORD: acme-dev/DB_PASSWORD        # a keychain item, not the value

  acme-prod:
    extends: acme-dev
    confirm: true          # asks why before switching
    expires: 1h            # then back to the context before, at the next prompt
    aws:
      profile: acme-prod/ReadOnly
    kubernetes:
      context: acme-prod/api
```

`${...}` refers to another setting, `${context}` to the context's name, and anything in capitals to a variable such as `${HOME}`.

| Section | Keys | What it changes |
| --- | --- | --- |
| aws | profile, region | `AWS_PROFILE`, `AWS_REGION`, `AWS_DEFAULT_REGION`. Signs in to AWS SSO first if the token has expired |
| kubernetes | context, namespace, kubectl_namespace, kubectl | `KUBECONFIG`, with this terminal's own file first |
| versions | python, node, go | `PATH`, from what pyenv, uv, mise, nvm, fnm or Homebrew installed |
| venv | path | `VIRTUAL_ENV` and `PATH` |
| git | name, email, signing_key | `GIT_AUTHOR_*`, `GIT_COMMITTER_*`, `GIT_CONFIG_*` |
| docker | context | `DOCKER_CONTEXT` |
| env | any NAME | that variable |
| secrets | any NAME | that variable, from the macOS Keychain or Secret Service |

A context can also have a `folder`, which `use` takes you to.

### What a profile unsets

Some variables make an AWS tool act as someone else even with `AWS_PROFILE` set. A context with `aws.profile` unsets these when your terminal has them, and `off` or `back` to before the switch gives them back:

- `AWS_DEFAULT_PROFILE`: boto3 (Python) reads it before `AWS_PROFILE`.
- `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`: keys, which the AWS CLI, boto3 and Go use instead of the profile.
- `AWS_ACCESS_KEY`, `AWS_SECRET_KEY`: the same keys under names Go also reads.
- `AWS_ROLE_ARN`, `AWS_WEB_IDENTITY_TOKEN_FILE`: a web identity role, which the AWS CLI, boto3 and Go take over the profile.
- `AWS_BEARER_TOKEN_BEDROCK`: an Amazon Bedrock API key, used for Bedrock calls instead of the profile.

`AWS_REGION` and `AWS_DEFAULT_REGION` are not unset, because you may have set them on purpose. If the context has no `aws.region` and one of them differs from the profile's region, the switch says so.

### kubectl

- A context with no kube context or namespace leaves this terminal with no cluster, so `kubectl` can't fall back to the one in `~/.kube/config`.
- `kubectl: false` leaves kubectl alone. A `KUBECONFIG` you write under `env:` picks its own file.
- When you change the namespace with `coswitch set namespace=...`, it asks whether kubectl should move too, and in a script it moves kubectl without asking. Set `kubectl_namespace` to pin the namespace kubectl uses, and it won't ask.
- For an EKS cluster, kubectl signs in with this terminal's AWS profile when that profile is in the cluster's account.

### Secrets

```sh
coswitch secret set DB_PASSWORD -c acme-dev
coswitch secret import .env -c acme-dev
coswitch secret ls
```

`set` asks without echo and adds the secret to the context. Without `-c` that's the one this terminal is on. `import` stores every line of a `.env` file; delete the file once `coswitch secret ls` shows them. The config only names the keychain item.

coswitch masks what comes from the keychain, variables named like a secret (`API_TOKEN`) and settings that refer to either. A password under any other name, say in `DATABASE_URL`, is shown as written unless you store it this way too.

### Your own plugins

A plugin is an executable at `~/.config/coswitch/plugins/<name>`, or named `coswitch-<name>` on your `PATH`. `describe` prints its keys; `apply` gets its settings as `COSWITCH_<KEY>` and prints `NAME=value` lines.

```sh
#!/bin/sh
# ~/.config/coswitch/plugins/terraform, used as  terraform: {workspace: staging}
case $1 in
  describe) printf 'workspace\tTerraform workspace\n' ;;
  apply)    echo "TF_WORKSPACE=$COSWITCH_WORKSPACE" ;;
esac
```

### Prompt

`COSWITCH_PROMPT` holds the context's name, with `*` when something changed in this terminal and `!` for a `confirm: true` context. In zsh:

```sh
setopt PROMPT_SUBST
PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT
```

In bash:

```sh
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1
```

## Limits

- It doesn't stop a command against the wrong cluster or account: `confirm` guards the switch, and after that `kubectl --context` or `aws --profile` still go wherever you point them.
- AWS and kubectl aren't forced to match, because mixing them on purpose is allowed.
- AWS is the only cloud, and there's no fish, Windows or team sync.
- This version hasn't been run on real AWS, and AWS sign-in and `discover` haven't been run on Apple silicon or ARM Linux. On Intel they're tested against [Floci](https://github.com/floci-io/floci), a local AWS emulator.
- On Linux, secrets need `secret-tool` and a running Secret Service such as GNOME Keyring or KWallet.

## Reporting a problem

Look in [troubleshooting](docs/troubleshooting.md) first. If it isn't there, [open a bug report](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml), or report a vulnerability privately as [SECURITY.md](SECURITY.md) describes. Changes are in [CHANGELOG.md](CHANGELOG.md), and [CONTRIBUTING.md](CONTRIBUTING.md) says how to build and test.

## License

[MIT](LICENSE)
