<p align="center">
  <picture>
    <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="assets/banner-phone-dark.svg">
    <source media="(max-width: 600px)" srcset="assets/banner-phone-light.svg">
    <source media="(prefers-color-scheme: dark)" srcset="assets/banner-dark.svg">
    <img src="assets/banner-light.svg" width="100%" alt="contextswitch: change projects without carrying the last one's settings along. The folder, the API address, the database password, the data, the git identity and the Node and Python versions all move from bakery to river together.">
  </picture>
</p>

You go from one project to the next, or from staging to live, and your terminal still has the last one's API address,
database password and git email. So a script runs against the wrong database, or a commit goes out with the wrong
email.

Give each one a name. `coswitch use bakery` then gives that window everything the bakery needs, and nothing the last
one set. Your other windows stay as they are. For Mac and Linux.

<p align="center">
  <img src="assets/demo.gif" width="500" alt="In a terminal on a project called bakery, coswitch use river changes the API address, git email, folder and versions, says what each one was, and takes the bakery's database password away. coswitch back returns to bakery. One command gives the .env file of a choir's website a name and puts its password in the keychain. coswitch use bakery-live asks for a reason first.">
</p>

<p align="center">
  <a href="docs/start.md"><b>Get started</b></a> &nbsp;&nbsp;
  <a href="docs/README.md"><b>Docs</b></a> &nbsp;&nbsp;
  <a href="examples"><b>Examples</b></a> &nbsp;&nbsp;
  <a href="docs/your-own-tools.md"><b>Add your tool</b></a> &nbsp;&nbsp;
  <a href="CHANGELOG.md"><b>What's new</b></a>
</p>

<p align="center">
  <a href="https://github.com/loosilo/contextswitch/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/loosilo/contextswitch?style=flat-square&label=release&color=0086a8"></a>
  <a href="https://github.com/loosilo/contextswitch/actions/workflows/ci.yml?query=branch%3Amain"><img alt="Tests" src="https://img.shields.io/github/actions/workflow/status/loosilo/contextswitch/ci.yml?branch=main&style=flat-square&label=tests"></a>
  <img alt="macOS and Linux" src="https://img.shields.io/badge/macOS_%7C_Linux-59636e?style=flat-square">
  <img alt="zsh and bash" src="https://img.shields.io/badge/zsh_%7C_bash-59636e?style=flat-square">
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/license-MIT-59636e?style=flat-square"></a>
</p>

## What it saves you from

- **The wrong email on a commit.** Your git identity moves with the rest of the project.
- **A script on the wrong database.** A switch takes away what the last project set, and prints the old addresses
  and versions beside the new. `coswitch back` returns to them.
- **Being on live without noticing.** The project's name stands in front of your prompt. Mark live with
  `confirm: true`, and you type a reason before it switches.
- **A command in the wrong cluster or cloud account.** Each window can have its own, and switching one leaves the
  others alone.
- **Passwords lying in files.** Your `.env` passwords are copied into the macOS Keychain, or GNOME Keyring or KWallet
  on Linux. An app that takes its settings from the terminal then no longer needs the file. (A server with no keyring
  can use everything but passwords.)

It switches when you name a project, not when you `cd`, and the name stays in front of your prompt. Rather have it
follow the folder? [direnv](docs/compared.md) does that. Your own git, Docker and kubectl files are never edited.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh && exec "$SHELL"
```

[The script](install.sh) checks the download against the release's checksums, and asks before it adds a line to your
shell. Then go to a project that has a `.env` file, and give it a name:

```sh
coswitch secret import .env -c bakery
coswitch use bakery
```

That takes in the whole file, settings and passwords, and leaves the file as it is. One for staging and one for live?
Import each under a name of its own. Add the project's folder, as shown below, and the name takes you there too.

**Does your app read `.env` itself?** dotenv, as it comes in Node and Python, leaves alone what the terminal already
has, so your app follows the switch. With `override` on, the file wins, and so it does in a shell script that says
`source .env`: those go on using the file, whatever you switched to. Keep the file until you have seen your app start
without it.

No `.env`? Type `coswitch`, press `+` and fill in the form.

## Put anything in it

A project with a name is called a context. Add to it with `coswitch edit`: the folder its name takes you to, your git
address, a version.

```yaml
contexts:
  bakery:
    folder: ~/bakery
    API_URL: https://stage.bakery.example
    # Kept in your keychain:
    secrets: {DB_PASSWORD: bakery/DB_PASSWORD}
    git: hello@ada.example
    node: "22"

  bakery-live:
    extends: bakery
    API_URL: https://api.bakery.example
    secrets: {DB_PASSWORD: bakery-live/DB_PASSWORD}
    # Asks for a reason first:
    confirm: true

  river:
    folder: ~/river
    API_URL: https://river-gauges.example
    git: ada@university.example
    DATA: ~/river/counts
    python: "3.13"
```

| | A line can be |
| --- | --- |
| **Yours** | any variable, any password or key, the folder to go to |
| **Code** | git identity and SSH key, virtualenvs, the Node, Python and Go versions you have installed, Docker, Claude Code |
| **Cloud and data** | AWS, Kubernetes, gcloud, Azure, Terraform and OpenTofu, Pulumi, Postgres, GitHub CLI |
| **Everything else** | [your own tool](docs/your-own-tools.md), with one command |

**Dozens of cloud accounts?** With AWS SSO, `coswitch discover` makes a context for every [account and
role](docs/aws.md) you have, with its EKS [clusters](docs/kubernetes.md), and those with
`prod` or `production` as a word in the name ask first. For any other, add `confirm: true`.

**A tool that isn't in the list?** Say which variable it reads. For [restic](https://restic.net), that is where your
backups go:

```sh
coswitch plugin new backup \
  --sets RESTIC_REPOSITORY
```

Now a context can say `backup: sftp:nas:/bakery`, and it is switched, shown and put back like every other line.

## Go further

| Read | To |
| --- | --- |
| [Make your first switch](docs/start.md) | Go from nothing to your first switch |
| [Get passwords out of your files](docs/secrets.md) | Bring your `.env` files, and use a password inside an address |
| [Every setting](docs/contexts.md) | Know everything a context can say, and build one on another |
| [Change one thing for now](docs/lanes.md) | Switch just the git email, or just the variables, and leave the rest |
| [Add a tool that isn't listed](docs/your-own-tools.md) | Add a tool that no built-in covers |
| [AWS](docs/aws.md) and [Kubernetes](docs/kubernetes.md) | Get a context for every account from one command, and a cluster for each window |
| [Stop committing with the wrong email](docs/compared.md) | Fix it with Git alone, or see when direnv, Guise or ctx suits you better |

## Join in

The quickest way to help is to [add a tool](CONTRIBUTING.md#adding-a-tool): most are one small file. Found
something broken? [Open a bug report](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
Not sure how to do something? [Ask a question](https://github.com/loosilo/contextswitch/issues/new?template=question.yml).
Security has [its own door](SECURITY.md).

[MIT](LICENSE). A [Loosilo](https://github.com/loosilo) tool.
