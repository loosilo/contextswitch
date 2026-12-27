# Switch Node, Docker, Terraform and more

One project wants Node 22 and the next one 20. One Terraform workspace is staging, another is live.
contextswitch lets you write that down per project, under a name, next to the project's addresses and git email
(and [its passwords](secrets.md), which go to your keychain). Then `coswitch use shop-staging` sets all of it in
the terminal you type it in, and your other terminals keep what they have.

New to it? [Install it and make a first switch](start.md). Then come back and add a line for each tool.

## Add a tool to a name

`coswitch edit` opens the file with your names. Such a name, with the settings under it, is called a
**context**, and a tool is one line in it:

```yaml
contexts:
  shop-staging:
    API_HOST: staging.shop.test
    terraform: staging
```

Ask Terraform where it is, switch, and ask it again:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && printf 'contexts:\n  shop-staging:\n    API_HOST: staging.shop.test\n    terraform: staging\n' > ~/.config/coswitch/config.yaml
-->
```console
$ terraform workspace show
default
$ coswitch use shop-staging
Switched to shop-staging
  API_HOST   staging.shop.test
  terraform  staging
$ terraform workspace show
staging
```

`coswitch back` puts the tools back too. It's typing the name that switches: walking into a project's folder
changes nothing.

## The ones it knows

| A line in the context | What it switches |
| --- | --- |
| `node: 22` | the Node version |
| `python: 3.13` | the Python version |
| `go: 1.26` | the Go version |
| `venv: ~/shop/.venv` | the Python virtualenv that's active |
| `git: ada@shop.example` | [who commits, and with which key](git.md) |
| `github: ~/.gh-work` | the account `gh` uses |
| `claude: ~/.claude-work` | the account and settings Claude Code uses |
| `docker: colima` | the Docker context |
| `postgres: shop` | the database `psql` opens, by its service name |
| `terraform: staging` | the workspace, in Terraform and OpenTofu |
| `pulumi: acme/shop/dev` | the Pulumi stack |
| `aws: shop` | [the AWS profile](aws.md) |
| `gcloud: shop` | the gcloud configuration, and the project if you name one |
| `azure: ~/.azure-shop` | the sign-in `az` uses |
| `kubernetes: shop` | [the cluster](kubernetes.md) for kubectl, helm and k9s |

`coswitch plugin` prints this list for the version you have, with any tool you added. More than one setting for
a tool, and the variables behind each, are on [Every setting](contexts.md#tools).

**Versions** are picked from what pyenv, uv, mise, nvm, fnm or Homebrew have installed. coswitch installs none.
If yours isn't there, the switch stops and says where it looked. A virtualenv brings its own Python, so with
`venv` you don't need a `python` line.

**A Postgres service** is a name in `~/.pg_service.conf`, with a host, a database and a user under it.

**GitHub, Claude Code and Azure** keep their sign-in in a folder. Write a folder that doesn't exist yet, switch,
and sign in once with the tool itself. From then on that folder is that account. `gh` has to be 2.75 or newer for
this: an older one can go on acting as the account you had before, and coswitch
[tells you](git.md#the-github-account-that-gh-uses) when yours is older.

## When a name points at nothing

A Node version you don't have stops the switch. A Docker context you don't have doesn't: it switches all the
same, and tells you. Say you wrote `docker: colima`, and this machine has none of that name:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && printf 'contexts:\n  shop-staging:\n    docker: colima\n' > ~/.config/coswitch/config.yaml
-->
```console
$ coswitch use shop-staging
Switched to shop-staging
  docker     colima
  note: docker has no context colima
```

`docker context ls` shows the ones you really have.

## What gets out of the way

Some tools listen to a variable before anything else. `gh` obeys `GH_TOKEN`, and `docker` obeys `DOCKER_HOST`.
If one is set, coswitch takes it out for as long as the context lasts, says so, and gives it back when you
leave.

## Next

Your tool isn't in the table? If it reads a variable, one command adds it: [Add a tool that isn't
listed](your-own-tools.md).
