# How to stop committing with the wrong email

If you keep work repos under `~/work/` and personal ones under `~/own/`, Git can pick the
address for each new commit. You don't need to install anything.

Add these lines at the end of `~/.gitconfig`. Keep the trailing slashes so the rules cover
[repos below each folder](https://git-scm.com/docs/git-config#_conditional_includes).

```ini
[includeIf "gitdir:~/work/"]
    path = ~/.git-work
[includeIf "gitdir:~/own/"]
    path = ~/.git-own
```

Set the two addresses, using yours in place of Ada's.

```sh
git config -f ~/.git-work \
  user.email ada@job.example
git config -f ~/.git-own \
  user.email ada@home.example
```

Run this inside a repo in each folder to see the author address Git will use.

```sh
git var GIT_AUTHOR_IDENT
```

Look for `<ada@job.example>` under `~/work/` and `<ada@home.example>` under `~/own/`.
If you see another address, check for a local `user.email` in `.git/config` or a
`GIT_AUTHOR_EMAIL` in your shell. Either can override the folder rule.

This only affects new commits, and you still push with the same account as before. If your last commit has
the wrong address and you haven't pushed it yet, run this in its repo once the rule is in place. It also takes in
whatever you have staged:

```sh
git commit --amend \
  --reset-author --no-edit
```

If your work repos aren't in one folder, Git 2.36 and newer can
[go by the remote](https://git-scm.com/docs/git-config#_conditional_includes) instead. Put your company's
name in place of `acme`, and start the pattern the way `git config --get remote.origin.url` prints it in such a repo:

```ini
[includeIf "hasconfig:remote.*.url:git@github.com:acme/**"]
    path = ~/.git-work
```

That may be all you need. If more than the email has to change, the rest of this page helps you
pick a tool. One of them is ours: **contextswitch** is an open-source command-line tool that
switches the variables, secrets and tool settings in one terminal, all by one name.
[Get started](start.md) installs it and walks you through a first switch.

## What else do you switch?

| If you… | Try |
| --- | --- |
| want variables to load when you enter a folder and unload when you leave | [direnv](https://direnv.net/) |
| want that, and the project's Node or Python version from the same file | [mise](https://mise.jdx.dev/) |
| log in and out of Claude Code or Codex all day | [Guise](https://github.com/darvid/guise). A profile keeps its own logins and can follow the folder. It also covers Git, `gh`, AWS, gcloud and kubectl, but calls itself a preview: Claude Code and Codex are the two it has confirmed |
| need a VPN or an SSH tunnel to come up with a cloud account | [ctx](https://github.com/vlebo/ctx). It also switches clusters and your Git identity, and gets secrets from 1Password, Bitwarden or Vault |
| only move between Kubernetes clusters | [kubectx](https://github.com/ahmetb/kubectx#kubectx) to change cluster fast, or [kubie](https://github.com/kubie-org/kubie#usage) to have a different one in each shell |

## When to pick contextswitch

Pick it when the folder can't tell which setup you want, and the setup is a mix of things.
You put what belongs together under a name. That's a **context**, and here are two:

```yaml
contexts:
  shop:
    API_URL: http://localhost:4000
    git: ada@home.example

  client-a:
    API_URL: https://staging.client-a.test
    git: ada@client-a.example
```

The command is `coswitch`. If the terminal is on `shop`, this moves it to `client-a` and shows what changed:

```console
$ coswitch use client-a
Switched to client-a
  API_URL    https://staging.client-a.test  was http://localhost:4000
  git        ada@client-a.example  was ada@home.example
```

Your other terminals stay where they were.

A context can also say which account `gh` and Claude Code use. The line `github: ~/.config/gh-work` gives
`gh` a settings folder with its own account. Switch, sign in as usual, and it's that account next time too. This
needs `gh` 2.75 or newer: an older one can go on acting as the account you had before, and contextswitch tells
you when yours is older.
[Claude Code](tools.md#the-ones-it-knows) works the same way.

Guise and ctx switch one shell by name too, with a Git identity and variables of your own. If your day is
mostly logins, Guise does more of that work for you. contextswitch differs in this:

- **You can go back one step.** `coswitch back` returns to the context you were on before. You can switch
  a profile off in [Guise](https://github.com/darvid/guise#use) and a context off in
  [ctx](https://vlebo.github.io/ctx/commands/), but neither has a command for the previous one.
- **Secrets can stay in your system's keychain.** That's the macOS Keychain, or the Secret Service on Linux,
  and [the context only names them](secrets.md). If yours are already in 1Password, Bitwarden or Vault,
  ctx reads them from there and contextswitch doesn't.
- **You can change one line of a context and leave the others.** `coswitch lane git ada@home.example`
  changes only the Git address, and `coswitch set API_URL=http://localhost:4000` only that variable. Both
  stay in this terminal.
- **Your own tool can join in.** If your deploy script reads `DEPLOY_HOST`, you can write that variable
  straight into a context. Make it a [plugin](your-own-tools.md) and `coswitch` can also list the hosts to
  pick from, and tell you when one doesn't exist.

### If you also use Git's folder rules

The context wins until you switch it off. This is one terminal, in a repo under `~/work/`:

| After | Git uses |
| --- | --- |
| opening the terminal | `ada@job.example` |
| `coswitch use shop` | `ada@home.example` |
| `coswitch use client-a` | `ada@client-a.example` |
| `coswitch back` | `ada@home.example` |
| `coswitch off` | `ada@job.example` |

After `back`, a commit there still carries the home address, because `back` goes to `shop`.
`off` gives you the folder rule again. If the folder always knows the right email, leave `git` out of
your contexts.

## What contextswitch doesn't do

Changing folders never switches anything. If you want that, use direnv, mise or Guise.

[Hold](everyday.md#hold) asks before a commit goes out with another context's email, in that context's
folder. A new install has it; `coswitch hold on` adds deploys and scripts.
A command's own flags still apply, so `aws --profile live` selects that profile.

It doesn't check that your settings belong together. You can change just one, so you can also end up with
one client's Git address and another client's server.

It doesn't start VPNs or tunnels.

There's no team sync. You share the settings file yourself.

It runs in bash and zsh, on macOS and Linux. No fish or Windows.
