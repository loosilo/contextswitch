# Every setting

contextswitch keeps what each piece of work needs under a name. Type `coswitch use bakery`, and the terminal
you're in has all of the bakery's settings, while your others stay as they were. This page is for looking up
what you can write under such a name. If you haven't got that far, [make your first switch](start.md), and if
you'd rather learn by doing, [keep two clients apart](projects.md) builds one of these up.

A name with the lines under it is a **context**. They are in one file, `~/.config/coswitch/config.yaml`, and
`coswitch edit` opens it. If a change can't be read, it tells you the line and keeps the old file.
If you decline to save a changed copy, the next interactive edit offers to reopen it. Answer no at
that question to discard the copy and open the saved config. A reopened copy shows a preview before
saving and needs an explicit yes to replace the file. When you save, coswitch reports any folder
that does not exist yet.

```yaml
contexts:
  bakery:
    description: order site
    folder: ~/work/bakery
    API_HOST: bakery.test
    secrets:
      API_KEY: bakery/API_KEY
    git: ada@bakery.example
    node: 22

  bakery-live:
    extends: bakery
    API_HOST: api.bakery.test
    confirm: true
    expires: 1h
```

`bakery-live` asks why before you switch to it, and goes back by itself after an hour.

A context touches only what it names. If it says nothing about Docker, Docker stays as it was. And changing
folder never switches anything.

<a id="what-a-context-does-when-you-switch"></a>

## The context itself

| Setting | What it does |
| --- | --- |
| `description` | is shown beside the name |
| `folder` | `coswitch use` takes you there. When you leave the context you're returned, unless you've moved on since |
| `extends` | starts from another context. You write [only what differs](environments.md) |
| `confirm: true` | [asks why](production.md) before you switch to it, go back to it or [borrow from it](lanes.md), and keeps the answer in `coswitch history` |
| `expires: 1h` | goes back by itself, at [the first prompt](production.md#it-goes-back-by-itself) after that time: `10m`, `8h` |

## Variables and secrets

Any name in capitals is a variable: `API_HOST: bakery.test`. You can also group them under `variables:`.

`secrets:` has a variable's name, and what its value is called in your keychain.
`coswitch secret set API_KEY -c bakery` [asks for the value and writes that line](secrets.md) for you.

<a id="one-value-or-several"></a>

## Tools

Most tools need one value, on one line: `git: ada@bakery.example`. When you want more, open the line up:

```yaml
contexts:
  bakery:
    git:
      name: Ada Lovelace
      email: ada@bakery.example
      ssh_key: ~/.ssh/bakery
```

These have more than one setting. The first is what a single line means:

| Tool | Its settings |
| --- | --- |
| `git` | `email`, `name`, `ssh_key`, `signing_key` |
| `github` | `config` (a folder), `host` |
| `aws` | `profile`, `region` |
| `gcloud` | `config`, `project` |
| `pulumi` | `stack`, `backend` |
| `kubernetes` | `context`, `namespace`, and [two for rare cases](kubernetes.md#when-a-variable-of-yours-needs-the-namespace) |

And this is what each tool's line changes in your terminal:

| Tool | What changes |
| --- | --- |
| `git` | who commits, and [the keys](git.md) |
| `node`, `python`, `go` | `PATH`, to a version you have |
| `venv` | `VIRTUAL_ENV` and `PATH` |
| `docker` | `DOCKER_CONTEXT` |
| `terraform` | `TF_WORKSPACE`, for OpenTofu too |
| `pulumi` | `PULUMI_STACK` and `PULUMI_BACKEND_URL` |
| `postgres` | `PGSERVICE` |
| `github` | `GH_CONFIG_DIR` and `GH_HOST` |
| `claude` | `CLAUDE_CONFIG_DIR` |
| `gcloud` | the configuration, and the project |
| `azure` | `AZURE_CONFIG_DIR` |
| `aws` | `AWS_PROFILE`, and the region if you name one |
| `kubernetes` | `KUBECONFIG`, for [this terminal](kubernetes.md) |

[Switch Node, Docker, Terraform and more](tools.md) has a line to copy for each. A tool that isn't here takes
[one command](your-own-tools.md). `coswitch set` with nothing after it lists every setting there is, with its
value in this terminal.

<a id="building-on-another"></a>

## Leaving something out

A context that `extends` another has all of its settings. To be without one, write `null`. `git: null` leaves
out all the other says about git, and `git: {ssh_key: null}` only the key:

```yaml
contexts:
  bakery:
    API_HOST: bakery.test
    git: ada@bakery.example

  bakery-offline:
    extends: bakery
    API_HOST: null
```

`bakery-offline` has no `API_HOST`. It says nothing about git, so it has the bakery's email.
`coswitch diff bakery bakery-offline` shows what differs between the two.

<a id="values-from-other-values"></a>

## A value made from another

```yaml
contexts:
  bakery:
    folder: ~/work/bakery
    API_HOST: bakery.test
    API_URL: https://${env.API_HOST}/v1
    LOG: ${HOME}/logs/${context}.log
```

<!-- run -->
<!-- setup
eval "$(coswitch init bash)"
mkdir -p ~/work/bakery ~/.config/coswitch && awk '/^```yaml/{n++;f=n==4;next}/^```/{f=0}f' "$DOCS/contexts.md" > ~/.config/coswitch/config.yaml
-->
```console
$ coswitch use bakery
Switched to bakery
  API_HOST   bakery.test
  API_URL    https://bakery.test/v1
  LOG        ~/logs/bakery.log
  folder     ~/work/bakery  was ~
```

| You write | You get |
| --- | --- |
| `${env.API_HOST}` | another variable you wrote in this context |
| `${API_KEY}` | a [secret of this context](secrets.md#a-password-inside-an-address), or else the variable this terminal had before coswitch |
| `${context}` | the context's name |
| `${git.email}` | any other setting, by its tool and name |
| `$${` | the two characters `${` themselves |

If a name leads nowhere, the switch stops and tells you which setting asked for it.

<a id="paths-in-variables"></a>

## Your home folder

`DATA: ~/data/estuary` reaches your program as the full path, and `~` alone is your home folder. A value made
from that variable, such as `sqlite:///${env.DATA}/survey.db`, gets the full path too. `coswitch run` and
`coswitch take` do the same.

It's only for a `~` at the start. `~someone`, a `~` further on, and values from the keychain stay as you wrote
them.

## Next

[Every command](commands.md), or [add a tool that isn't listed](your-own-tools.md).
