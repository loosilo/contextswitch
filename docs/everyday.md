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

<a id="hold"></a>

## Before a commit goes out with the wrong email

You open a client's folder in a terminal you were using for another job. You type `git commit`, and only
then remember which email that client's history carries. With hold, the line does not run yet. In its place
you see what it would have used:

```text
  Not run yet. This folder belongs to bikes, but this terminal has not been switched.

  The commit would be from:
    1    noor@lindgren-bikes.example   switch to bikes, then run it
    r    noor@haddadweb.example        run it without switching
    esc  don't run it
```

Press `1`. The terminal switches to `bikes` and the commit is made with the client's address.

A new install does this from the start, for commits, once you accept the setup that the installer and
`coswitch init` offer. Only a commit that would carry another context's email, in a context's folder, waits.
Everything else runs as it would without hold. The first time, the question ends with one more line:

```text
  To stop this for good: coswitch hold off. To hold deploys and scripts too:
  coswitch hold on.
```

If you had coswitch before, an update leaves hold off. When you next type a command such as `coswitch use` on
its own, in a new terminal, coswitch asks once whether to hold commits, and Enter means no. A script is never
asked.

```sh
coswitch hold           # what waits now
coswitch hold commits   # commits only
coswitch hold on        # commits, annotated tags, deploys and scripts
coswitch hold off       # nothing
```

With `coswitch hold on`, a deploy about to use another project's settings is held the same way, and so is a
script about to read the wrong data. Hold works in zsh and Bash. It goes by folders, so give each context its
`folder:` in [your contexts file](projects.md). On the right context it says nothing.

| Press | What happens |
| --- | --- |
| a number | this terminal switches to that context, then the line runs. If the switch fails or you cancel it, the line does not run |
| `r` | the line runs as it is, and this terminal stops asking about these settings in this folder. A commit's email is still asked about once |
| Esc or Ctrl-C | the line does not run. zsh leaves it for you to edit; in Bash the up arrow brings it back |

A key counts only when it comes alone. Text you paste, or go on typing, answers nothing, and the question
waits for your key. Enter is not an answer, and neither is anything typed before the question appeared.

The folder's context may need something this machine does not have yet, such as a Kubernetes context or a
Node version. The line still waits. The question says what is missing, and offers `r` and Esc.

Sometimes `hold` can't look at a line: git or coswitch is too slow to answer on a busy machine or a slow
disk, or your contexts file can't be read. It doesn't keep you waiting. The line runs, and you are told,
once for each line you type:

```text
hold: this commit was not checked in time. See git log before you push.
```

With `coswitch hold on`, a deploy or a script says:

```text
hold: this command was not checked in time. It runs as this terminal is set.
```

Lines such as `ls`, `cd` and `git status` say nothing. While coswitch can't read your folders it doesn't know
which folder is whose, so you may see the message in a folder that no context names. You never do if none of
your contexts has a `folder:`.

`coswitch hold off` stops it in every open terminal, and it stays off after an update or a new install over
this one. If a terminal was open when you updated, `hold on` prints the one line that starts it there.

What it does not catch:

- It reads what you type. A commit from your editor's button, what a script, a shell function of your own or
  an AI agent runs, and `coswitch run` go ahead.
- Of git it asks about the commands that can make a commit, and `git push` goes ahead. An annotated tag waits
  only with `coswitch hold on`.
- It goes by the folder the line runs in. `python3 ~/thesis/summary.py` typed at home goes ahead.
- In Bash, `git -C site commit` and commands in brackets, such as `(cd site && ./deploy)`, go ahead wherever
  you type them. `cd site && ./deploy` and `cd site && git commit` go ahead too, unless you type them in a folder
  where this terminal is already on the wrong context. Go into the folder on a line of its own.
- In Bash, the first line of a new terminal goes ahead in VS Code's terminal, and where
  [bash-preexec](https://github.com/rcaloras/bash-preexec) is loaded after coswitch. Load it above the coswitch
  line to have the first line looked at too.
- In Bash, a terminal that is already open when you type `coswitch hold on` in another one lets its next line
  go ahead, and asks from the line after.
- If staging and live share a folder, being on either counts as right.
- For `make`, `npm` and others that read more files than the line names, the setting shown may not be the one
  they use. A command's own flags still apply, so look at those too.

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
