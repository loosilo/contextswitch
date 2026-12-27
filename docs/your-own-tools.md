# Add a tool that isn't listed

contextswitch keeps what each piece of work needs under a name, and gives it to one terminal when you type that
name: addresses, passwords, a git email, the versions and accounts of your tools. It knows some tools already.
Any other one joins with a single command, if it reads an environment variable: one everybody has, or a script
only you know about.

The command you type is `coswitch`. If you don't have it yet, [make a first switch](start.md) before this.

## One command

Say you have a script called `backup`. It copies the folder you're in to a disk, and it reads which disk from
the variable `BACKUP_TO`. Tell coswitch the script's name and the variable's:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/bin && printf '#!/bin/sh\necho "Copying to $BACKUP_TO"\n' > ~/bin/backup && chmod +x ~/bin/backup && PATH=~/bin:$PATH
-->
```console
$ coswitch plugin new backup --sets BACKUP_TO
Wrote ~/.config/coswitch/plugins/backup.yaml
A context can now have it:

  my-context:
    backup: VALUE

Or try it in this terminal: coswitch lane backup VALUE
```

A **context** is a name with the settings under it, and `coswitch edit` opens the file with yours. Give two of
them the new line, each with a place of its own. (The last line of the output is for [changing this one
tool](#make-it-nicer-to-use) and nothing else.)

```yaml
contexts:
  bakery:
    backup: /mnt/bakery
  museum:
    backup: /mnt/museum
```

Then switch, and let the script say where it would go:

<!-- continue -->
<!-- setup
awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/your-own-tools.md" > ~/.config/coswitch/config.yaml
-->
```console
$ coswitch use bakery
Switched to bakery
  backup     /mnt/bakery
$ backup
Copying to /mnt/bakery
$ coswitch use museum
Switched to museum
  backup     /mnt/museum  was /mnt/bakery
$ backup
Copying to /mnt/museum
```

That's all. The line stands next to a context's passwords and git email, and it's shown, switched and put back
like them. Another terminal, on the bakery, still backs up to the bakery's disk.

## Do I need this for one variable?

No. `BACKUP_TO: /mnt/bakery` in the context sets the variable as well, with no command before it. Making it a
tool is worth it when you want more: values to pick from, a check that what you named exists, an old token
put aside, a path that may start with `~`, or to switch it alone. [Those are below](#make-it-nicer-to-use).

## Find the variable

Look in your tool's documentation for "environment variables". A few that people switch:

| Tool | Variable |
| --- | --- |
| npm, for the server packages come from | `NPM_CONFIG_REGISTRY` |
| restic, for where backups go | `RESTIC_REPOSITORY` |
| Heroku, for the app | `HEROKU_APP` |
| Fly.io, for the app | `FLY_APP` |
| Sentry, for the organisation | `SENTRY_ORG` |

If you wrote the tool yourself, have it read one. If a tool only reads a file in a fixed place, look for a
variable that moves the file: many have one, with `CONFIG` or `HOME` in its name.

<a id="what-it-wrote"></a>

## Make it nicer to use

The command wrote a small file, `~/.config/coswitch/plugins/backup.yaml`. coswitch calls such a file a plugin.
Two lines are enough:

```yaml
about: Where backups go
sets: BACKUP_TO
```

You can add more when you want it:

| Key | What it does |
| --- | --- |
| `about` | One line, shown by `coswitch plugin` |
| `sets` | The variable it sets |
| `help` | What to put there, shown while you fill in the form |
| `example` | A value, shown in the same place |
| `choices` | A command that prints the values to pick from, one on each line |
| `check` | A quick command that fails when `$VALUE` doesn't exist, so the switch can say so |
| `missing` | What to say then, such as `heroku has no app $VALUE` |
| `unsets` | Variables the tool would listen to first, such as a token. They're put aside while you're here |
| `path: true` | The value is a file or a folder, so `~` works |

To switch this tool alone and leave the rest of the context, type `coswitch lane backup /mnt/spare`. (A **lane**
is one such part of a context. [Change one thing for now](lanes.md) has more.)

<a id="more-than-one-setting"></a>

## A tool with two settings

```yaml
about: A project in Sentry
keys:
  org:
    sets: SENTRY_ORG
  project:
    sets: SENTRY_PROJECT
    choices: echo web; echo api
```

```yaml
contexts:
  bakery:
    sentry:
      org: bakery
      project: web
```

<a id="when-a-variable-isnt-enough"></a>

## When the value has to be looked up

`coswitch plugin new NAME --script` starts a script in place of the file. coswitch calls it with `describe` to
learn its settings, and with `apply` to get `NAME=value` lines. Each setting reaches it as `COSWITCH_` and its
name in capitals. This one asks the password manager `pass`:

```sh
#!/bin/sh
case $1 in
  describe) printf 'entry\tThe entry in pass\n' ;;
  apply) echo "DB_PASS=$(pass show "$COSWITCH_ENTRY")" ;;
esac
```

If you called it `vault`, a context can now say `vault: bakery/db`. It can be any executable, at
`~/.config/coswitch/plugins/NAME`, or on your `PATH` as `coswitch-NAME`. An older coswitch you kept, as
`coswitch-old` or under any other name, isn't taken for a plugin.

The script can call `coswitch` for what only reads: `coswitch list` anywhere, and `coswitch show` and
`coswitch list --json` in `apply` and `choices`. It can also run a command in another context with
`coswitch run`, as long as that context uses no script of yours. If it tries to switch the terminal, or to run a
script plugin again, itself included, coswitch stops the switch and names your plugin.

<a id="names-and-what-goes-wrong"></a>

## If it doesn't do what you expect

**`coswitch plugin` says a file isn't read.** It names the line, and so does `coswitch doctor`. Only the
contexts that use that tool stop working.

**The value shows as `••••••`.** The variable is named like a secret, such as `OPENAI_API_KEY`. The value is
still written in the file as you typed it, so [keep it in the keychain](secrets.md#add-or-change-one) instead.
What a script plugin is given is always hidden in `coswitch list --json` and in the form, since the script may
put it in such a variable.

**The name is taken.** `folder`, `venv` and the other settings of a context itself can't be a tool's name. A few
more, such as `node`, already mean something in a context, and there `node: 22` goes on meaning the version. If
your own tool is called `node`, coswitch says which of the two it used and where yours is, and you reach yours
by its setting: `node.workspace: shop` in a context, or `coswitch lane plugin:node shop`. Any other name you
chose stays yours when coswitch adds tools.

**You kept an older coswitch, and your script calls it.** The older one can call your script again, and so on
without end. Have the script call the coswitch you use now. coswitch stops such a circle. It also stops five
`coswitch run` inside one another, even if they would have ended by themselves. If your machine is still slow
after that, restart it, since a program that was just starting can be left running. In these cases it can't stop
them, and they go on until you end them:

- the script starts the older coswitch in the background and ends
- that older coswitch is compressed, or a file you may run and not read
- coswitch may not see which processes run, as in some macOS sandboxes, and on systems other than macOS and
  Linux

<a id="share-it"></a>

## Next

If others use your tool too, [send us the file](../CONTRIBUTING.md#adding-a-tool), and everyone has it in the
next release. Or have [one name for local, staging and live](environments.md).
