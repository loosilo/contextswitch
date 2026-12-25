<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/banner-dark.svg">
    <img src="assets/banner-light.svg" width="100%" alt="contextswitch: one name switches the whole terminal. A list of variables, a password, a git identity, versions and tools all move from shop to client-a together.">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/loosilo/contextswitch/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/loosilo/contextswitch?style=flat-square&label=release&color=0086a8"></a>
  <a href="https://github.com/loosilo/contextswitch/actions/workflows/ci.yml?query=branch%3Amain"><img alt="Tests" src="https://img.shields.io/github/actions/workflow/status/loosilo/contextswitch/ci.yml?branch=main&style=flat-square&label=tests"></a>
  <img alt="macOS and Linux" src="https://img.shields.io/badge/macOS_%7C_Linux-59636e?style=flat-square">
  <img alt="zsh and bash" src="https://img.shields.io/badge/zsh_%7C_bash-59636e?style=flat-square">
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/license-MIT-59636e?style=flat-square"></a>
</p>

<p align="center">
  <a href="docs/start.md"><b>Get started</b></a> &nbsp;&nbsp;
  <a href="docs/README.md"><b>Docs</b></a> &nbsp;&nbsp;
  <a href="examples"><b>Examples</b></a> &nbsp;&nbsp;
  <a href="docs/your-own-tools.md"><b>Add your tool</b></a> &nbsp;&nbsp;
  <a href="CHANGELOG.md"><b>What's new</b></a>
</p>

<br>

You move to another client, another project, another environment. The API URL is wrong, then the password,
then a commit goes out under the wrong email.

Give all of it one name. Switch by name.

```sh
coswitch use client-a
```

<p align="center">
  <img src="assets/demo.gif" width="720" alt="A terminal switches to client-a: its variables, password, git identity, Terraform workspace and gcloud configuration change together. A Heroku lane is added with one command, then the variables alone are taken from another context.">
</p>

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh
coswitch init
```

If the first line prints a `PATH` line, add that before the second. Then open a new terminal, type `coswitch`, press `+` and make your first context.

## A context is anything you want it to be

```yaml
contexts:
  client-a:
    API_URL: https://staging.client-a.test
    secrets: {DB_PASSWORD: client-a/DB_PASSWORD}   # kept in your keychain by: coswitch secret set DB_PASSWORD -c client-a
    git: ada@client-a.example
    node: "22"
    terraform: staging

  client-a-live:
    extends: client-a
    API_URL: https://api.client-a.test
    terraform: live
    confirm: true                                  # asks why before it switches
```

Each line is a **lane**. A lane switches with the rest, or alone, and a context touches only the lanes it
names.

| | Lanes |
| --- | --- |
| **Yours** | any variable, any secret, a folder to open in |
| **Code** | git identity and SSH key, Node, Python, Go, virtualenvs, Docker, Claude Code |
| **Platforms** | AWS, Kubernetes, gcloud, Azure, Terraform and OpenTofu, Pulumi, Postgres, GitHub CLI |
| **Everything else** | [one command](docs/your-own-tools.md) |

## Your tool isn't there? Now it is

```sh
coswitch plugin new heroku --sets HEROKU_APP
```

Now a context can say `heroku: client-a-staging`, and it is shown, checked, taken and put back like every
other lane. No code, no waiting for a release.

## Why it feels different

- **One terminal at a time.** Production in one window, a side project in the next. Neither knows about the other.
- **It tells you what moved.** Every switch prints what changed and what it was. `coswitch back` undoes it.
- **Mix, then keep.** Staging's variables on your own branch's setup: `coswitch take variables staging`. Like it? `coswitch save my-mix`.
- **Secrets stay secret.** They live in the macOS Keychain or Linux Secret Service, never in the file.
- **Production asks first.** Mark a context `confirm: true` and it wants a reason, and remembers it.
- **Nothing happens behind your back.** Changing folder never switches anything, and your own git, Docker and kubectl files are never edited.

## Go further

| Read | To |
| --- | --- |
| [Get started](docs/start.md) | Go from nothing to your first switch |
| [Contexts](docs/contexts.md) | Know everything a context can say, and build one on another |
| [Lanes](docs/lanes.md) | Move one thing and leave the rest |
| [Your own tools](docs/your-own-tools.md) | Add a tool with two lines of YAML, or a script |
| [Secrets](docs/secrets.md) | Move a `.env` file into the keychain |
| [AWS](docs/aws.md) and [Kubernetes](docs/kubernetes.md) | Get a context for every account from one command, and a cluster for each terminal |
| [Next to other tools](docs/compared.md) | See when direnv, kubectx or ctx suits you better |

## Join in

The quickest way to help is to [add a tool](CONTRIBUTING.md#adding-a-tool): most are one small file. Found
something broken? [Open a bug report](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
Not sure how to do something? [Ask a question](https://github.com/loosilo/contextswitch/issues/new?template=question.yml).
Security has [its own door](SECURITY.md).

[MIT](LICENSE). A [Loosilo](https://github.com/loosilo) tool.
