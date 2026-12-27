# Commit under the right address

"My commits go out under the wrong email." You notice after the push, on the web page: there's your private
address, on a client's repository.

contextswitch gives each client, or each job, a name, and the name can hold your git email for them, along with
their passwords, addresses and versions. Type `coswitch use bakery`, and what you commit from that terminal
carries the bakery's email. Other terminals keep your own, and `coswitch back` gives it back to this one. If you
don't have it yet, [start here](start.md).

## Give the client an email

`coswitch edit` opens the file where your names and their settings are written. Such a name, with the
settings under it, is called a **context**:

```yaml
contexts:
  bakery:
    git: ada@bakery.example
```

Switch, commit something, and read what git wrote:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example && git config --global init.defaultBranch main
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/git.md" > ~/.config/coswitch/config.yaml
git init -q . && echo 8-18 > hours && git add . && git commit -q -m "Add opening hours" && echo 3.20 > rye && git add .
-->
```console
$ coswitch use bakery
Switched to bakery
  git        ada@bakery.example
$ git commit -q -m "Fix rye price"
$ git log --format='%ae  %s'
ada@bakery.example  Fix rye price
ada@home.example  Add opening hours
```

The newest is on top. The older one was made before the switch.

To see who your next commit will be from, ask `git var GIT_AUTHOR_IDENT`. `git config user.email` goes on
showing your usual address, because coswitch doesn't touch git's files.

If you keep each client's repositories in a folder of their own, git can pick the email by folder, [without
another tool](compared.md).

## Mend the commit that already went wrong

If it was your last one, switch first and then let git write it again:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example && git config --global init.defaultBranch main
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/git.md" > ~/.config/coswitch/config.yaml
git init -q . && echo 8-18 > hours && git add . && git commit -q -m "Add opening hours"
coswitch use bakery
-->
```console
$ git commit -q --amend --reset-author --no-edit
$ git log -1 --format='%ae  %s'
ada@bakery.example  Add opening hours
```

This makes a new commit in place of the old. If you had pushed it already, you'd have to force the push, so ask
whoever shares the branch. For one further back, git has `git rebase -i`.

## A name and a key too

When a client also wants another name or another SSH key, open the line up:

```yaml
contexts:
  bakery:
    git:
      name: Ada Lovelace
      email: ada@bakery.example
      ssh_key: ~/.ssh/bakery
```

With an `ssh_key`, git signs in with that key and no other. Without one, ssh offers every key it finds, and the
server takes the first it knows, which may be the wrong you. `signing_key` is there too, for signed commits.

## The GitHub account that gh uses

`gh` keeps its sign-in in a folder. Give each client a folder, and each has an account:

```yaml
contexts:
  bakery:
    git: ada@bakery.example
    github: ~/.config/gh-bakery
```

Sign in once per folder: `coswitch use bakery`, then `gh auth login`. If you have a `GH_TOKEN` set, `gh` would
listen to that first, so coswitch puts it aside while you're on the bakery and gives it back when you leave.

This needs `gh` 2.75 or newer (`gh --version`). An older one reads one keychain sign-in for every folder, so it
can act as whoever signed in last, [whatever the folder says](https://github.com/cli/cli/issues/12885). Don't
trust `gh auth status` there: it can name the folder's account while your commands go out as the other one.

You are told when your `gh` is one of these. The one that Debian 13 and Ubuntu 24.04 and 26.04 ship is, so get
a newer one from [cli.github.com](https://cli.github.com). A folder whose token `gh` keeps in its own file, as
on a server without a keychain, is safe on any version.

If you signed in with a `gh` older than 2.40, sign in once more in each folder after updating. Until then the
new one can still read the old sign-in. `gh api user -q .login` asks GitHub who you are.

## Your ssh config

With an `ssh_key`, the rest of your `~/.ssh/config` still counts, and the file isn't changed. If you reach the
server through another machine (`ProxyJump`), that machine still gets the key you have for it. Some `Include`
lines only ssh can work out: one with `${...}` or `%` in its path, or `[^x]` in its pattern. coswitch leaves
those as they are, so keys named in the files they read are still offered, and the switch tells you which line
it was.

## Next

[Get passwords out of your files](secrets.md), or [keep two clients apart](projects.md) in more than the email.
