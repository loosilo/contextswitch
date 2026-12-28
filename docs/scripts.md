# Use it in scripts, cron and on servers

contextswitch keeps what each piece of work needs under a name: addresses, passwords, a git email, versions. In
a terminal you type `coswitch use bakery`, and that terminal has it. A script or a cron job has nobody to type
that, and no terminal to change. There you give the settings to one command:

```sh
coswitch run bakery -- ./backup.sh
```

`backup.sh` gets everything the bakery has, and nothing else on the machine changes. This page is for that. If
you haven't used coswitch yet, [install it and name two projects](start.md) first. Such a name, with the
settings under it, is called a **context**.

## In a script

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && printf 'contexts:\n  bakery:\n    DB_HOST: bakery.test\n\n  shop-live:\n    DB_HOST: shop.test\n    confirm: true\n' > ~/.config/coswitch/config.yaml
printf '#!/bin/sh\necho "Saving $DB_HOST"\nexit 3\n' > backup.sh && chmod +x backup.sh
-->
```console
$ coswitch run bakery -- ./backup.sh
Saving bakery.test
$ echo $?
3
```

The 3 is the exit code from `backup.sh`. `run` starts the command in your current folder. If the context has
a folder and your current folder belongs to another context, `run` names the working folder on stderr.

`coswitch use` is for the terminal you type in. In a script it stops, with `this terminal has not loaded
coswitch's shell function`: use `run` there.

## From cron

cron looks for programs in few places, so write the whole path to `coswitch`:

```text
0 3 * * * $HOME/.local/bin/coswitch run bakery -- $HOME/bakery/backup.sh
```

You can mark a context as production, and then it [asks for a reason](production.md) before anyone goes there.
`shop-live` is one. At night nobody can answer, so it stops, unless you give the reason with the command:

<!-- continue -->
```console
$ coswitch run shop-live -- ./backup.sh < /dev/null
coswitch: shop-live asks why before switching (confirm: true); add --reason "..."
$ coswitch run shop-live --reason nightly -- ./backup.sh
Saving shop.test
```

**Passwords are the catch.** The macOS Keychain and a Linux desktop's keyring open when you sign in, and a job
that runs without you may not get in. Then coswitch stops and names the password it couldn't read, and your
command doesn't start. For a job that must run at night, give it its passwords as on a server.

<a id="without-a-keyring"></a>

## A server without a keyring

Most servers have no keyring. Everything else in a context works there: variables, versions, git, tools. Only
`coswitch secret` doesn't, since it has nowhere to put a password.

So leave the password out of the context, and put it in a file only you can read. Here that is
`~/.bakery-passwords`, after `chmod 600 ~/.bakery-passwords`:

```text
DB_PASS=plum-tart
```

A small script reads that file, and then runs your command with everything else the context has:

```sh
#!/bin/sh
set -a
. "$HOME/.bakery-passwords"
set +a
exec "$HOME/.local/bin/coswitch" run bakery -- ./backup.sh
```

That works because coswitch leaves alone what a context doesn't name. If your server already sets the password
another way, keep it, and skip the file and the script.

If an address in the context needs that password, write `${DB_PASS}` in it. It's filled in from there:

```yaml
contexts:
  bakery:
    DB_HOST: bakery.test
    DB_URL: postgres://app:${DB_PASS}@bakery.test
```

Do your passwords live in a password manager with a command, such as `pass`? Then [a script of a few
lines](your-own-tools.md#when-the-value-has-to-be-looked-up) can fetch them at each switch.

## Setting up a machine without questions

The [install line](start.md#install-it) asks nothing when nobody is there, and then changes no startup file. The
program is in `~/.local/bin`. Copy your contexts file to `~/.config/coswitch/config.yaml`: it has no passwords
in it unless you wrote them there.

## Exit codes

After `run`, the code is your command's own. By itself, coswitch ends with one of these:

| Code | It means |
| --- | --- |
| 0 | all went well |
| 1 | something failed |
| 2 | you cancelled |
| 4 | AWS wants you to sign in |

A script of yours can end with 1 as well. When it was coswitch, there is a line on the error output that begins
with `coswitch:`.

`coswitch show`, `coswitch list` and `coswitch history` take `--json`, for a script to read. Passwords are dots
there too.

## Next

[Every command](commands.md), or [add a tool that isn't listed](your-own-tools.md).
