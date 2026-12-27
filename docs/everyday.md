# Know which terminal is on what

Three terminals open, three clients. Which is which?

With contextswitch each piece of work has a name, and typing `coswitch use bakery` gives that one terminal the
bakery's settings: its addresses, passwords, git email, versions. The name can stand in your prompt, and
`coswitch` alone opens a screen that shows what the terminal really has. This page is about living with that all
day. If you don't have it yet, [make a first switch](start.md).

## In your prompt

```text
[bakery] ~ %
```

If you answered yes when the installer asked, you have this already. If not, this adds it to new terminals:

```sh
coswitch init --prompt
```

`[bakery*]` means you changed something in this terminal since you switched. `[bakery!]` means the name is one
that [asks before it switches](production.md).

If your prompt comes from Starship, Powerlevel10k, Oh My Posh or a line you wrote, coswitch leaves it alone. Run
`coswitch doctor`, and it prints what to add. For a line of your own in zsh, put this below it:

```sh
setopt PROMPT_SUBST
PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT
```

and in bash:

```sh
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1
```

<a id="production"></a>

## Asked before production

`coswitch edit` opens the file with your names. Give the one for your live system two more lines,
`confirm: true` and `expires: 1h`. It then asks why before you switch to it, and goes back by itself after an
hour. [Be asked before production](production.md) shows it.

<a id="here"></a>

## On one screen

Type `coswitch` and nothing else:

```text
 ━━━ ●                     2 contexts
     ━━━

  ┃  bakery
  ┃
  ┃
  ┃  API_HOST   bakery.test         ✓
  ┃  git        ada@bakery.example  ✓
  ┃  folder     ~/work/bakery       ✓




    1 bakery    2 museum

  / find   + new   e edit   ? keys
```

The upper half is this terminal. A tick means a program you start here gets that value. The lower half is where
you can go: press `2` and you're on `museum`. Each of these names, with the settings under it, is a **context**.
(In messages and in the help, this screen is called Here.)

| Key | What it does |
| --- | --- |
| `1` to `5` | switch to the one with that number |
| `/` | find any, from a few letters |
| `+` | make a new one, in a form |
| `e` | change this one for good, in the same form |
| `l` | [change one thing](lanes.md) in this terminal only |
| `r` | put back what you changed |
| `s` | save what you changed under a new name |
| `?` | see every key |
| `q` | leave |

In the form behind `+` and `e`, type `NAME=value` and press Enter, then type the next one.

<a id="commands-youll-type"></a>

## Without the screen

<!-- run -->
<!-- ignore: since \d\d:\d\d -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch ~/work/bakery ~/work/museum
awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/projects.md" > ~/.config/coswitch/config.yaml
coswitch use bakery
-->
```console
$ coswitch show
Contexts read from ~/.config/coswitch/config.yaml
This terminal: bakery, since 06:03
  API_HOST               bakery.test
  git.email              ada@bakery.example
```

In a terminal you never switched, it says `This terminal has no context.` To see which names you have, with a
dot at this terminal's:

<!-- continue -->
```console
$ coswitch list
  ● bakery
    museum
  ● this terminal   ! asks why before switching
```

[Every command](commands.md) has the rest.

<a id="when-a-context-changes-under-you"></a>

## When the context has changed since

The bakery moved its test server, and you changed the address in another terminal. This one still has the old
address, and it knows:

<!-- run -->
<!-- ignore: since \d\d:\d\d -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && printf 'contexts:\n  bakery:\n    API_HOST: bakery.test\n    git: ada@bakery.example\n' > ~/.config/coswitch/config.yaml
coswitch use bakery
(cd ~/.config/coswitch && sed s/bakery.test/new.test/ config.yaml > new && mv new config.yaml)
-->
```console
$ coswitch show
Contexts read from ~/.config/coswitch/config.yaml
This terminal: bakery, since 06:03
  API_HOST               bakery.test   context now says new.test
  git.email              ada@bakery.example
  To update: coswitch use bakery
```

Nothing moves by itself. For a password it says `keychain now has another` and doesn't show either. What you
changed by hand in this terminal is kept.

There's one exception. [`coswitch set`](lanes.md) changes one value in this terminal, and if the terminal is behind
like this one, it brings the context's other changes along. It says so when it does.

## Which number is whose

A number on the screen stays with its context, in every terminal and every day, so your fingers can learn it.
There are five. With more contexts than that, the first ones you switch to get the numbers and keep them, even
one you open only once. If several are waiting for a number, the ones you use most go first.

For the rest, press `/` and type a few letters. Or press `Tab`: it lists those you used lately with a letter
each, `a` to `e`, and you press the letter.

If you delete or rename a context, its number goes to the next one that needs one. The first time you press it
after that, coswitch says whose it was and waits for a second press.

The numbers are remembered on this machine, for each contexts file. To have them handed out afresh, delete
`~/.local/state/coswitch/here-numbers`.

## Next

There may be passwords lying in your project folders: [Get passwords out of your files](secrets.md). Or
[be asked before production](production.md), so that you notice when a terminal is about to go there.
