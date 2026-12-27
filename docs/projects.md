# Keep two clients apart

Two clients, two folders, two test servers, two email addresses to commit from. With contextswitch you write
down once what goes with each, under a name. Then `coswitch use bakery` moves all of it together, in the
terminal you type it in. A terminal you left on the other client stays there.

Haven't got it yet? [Install it and make a first switch](start.md), then come back here.

## Write them down

A name, with the settings under it, is called a **context**. Yours are all in one file, and this opens it:

```sh
coswitch edit
```

It opens the editor in your `$EDITOR`, or else vi. For another one, just this time: `EDITOR=nano coswitch edit`.
Put these in, with your own names and values:

```yaml
contexts:
  bakery:
    folder: ~/work/bakery
    API_HOST: bakery.test
    git: ada@bakery.example

  museum:
    folder: ~/work/museum
    API_HOST: museum.test
    git: ada@museum.example
```

- `folder` is where you land when you switch. It has to exist.
- A name in capitals is an environment variable. Write as many as you like.
- `git` is the email your commits carry.

When you save, coswitch reads the file first. If something in it is wrong, it names the line and keeps the old
file.

If you'd rather not open a file, type `coswitch` alone and press `+`. The form asks for the same things. And if
a client's settings are already in a `.env` file, [one command brings them in](secrets.md).

## Switch

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch ~/work/bakery ~/work/museum
awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/projects.md" > ~/.config/coswitch/config.yaml; cd ~
-->
```console
$ coswitch use bakery
Switched to bakery
  API_HOST   bakery.test
  git        ada@bakery.example
  folder     ~/work/bakery  was ~
$ coswitch use museum
Switched to museum
  API_HOST   museum.test  was bakery.test
  git        ada@museum.example  was ada@bakery.example
  folder     ~/work/museum  was ~/work/bakery
```

`was` shows what this terminal had before the switch. The folder and the variable really changed:

<!-- continue -->
```console
$ basename "$PWD"
museum
$ echo $API_HOST
museum.test
```

Leave this terminal on the museum and open another for the bakery. Neither notices the other. `coswitch back`
returns to the client before. If the switch moved you to another folder and you're still there, it takes you
back to the one you left. If you have walked somewhere else since, you stay, and when that is the other
client's folder, the last line says so:

```text
! This folder belongs to bakery, but this terminal is on museum.
```

## What doesn't change

**A context touches only what it names.** Neither of these says anything about Docker, so Docker stays as it
was. One with no `folder` doesn't move you.

**What you set yourself stays too.** Say you also give the bakery a `PRINTER_TRAY: 2` line and the museum
none, while this terminal still has a tray you typed by hand. The museum doesn't touch it, so the switch names
it before you print on the wrong tray:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch ~/work/bakery ~/work/museum
awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/projects.md" | awk '{print} /^  bakery:$/{print "    PRINTER_TRAY: 2"}' > ~/.config/coswitch/config.yaml; cd ~
-->
```console
$ export PRINTER_TRAY=2
$ coswitch use museum
Switched to museum
  API_HOST   museum.test
  git        ada@museum.example
  folder     ~/work/museum  was ~
! Still set, not by coswitch: PRINTER_TRAY=2 (bakery sets it, museum doesn't)
```

`coswitch show` says it too. To be rid of it, `unset PRINTER_TRAY`, or give the museum a tray of its own. A
variable no context sets is never mentioned. One that is named like a secret, or looks like one, shows as
dots.

**Walking into a folder switches nothing.** `cd ~/work/bakery` moves you there and that's all. You switch when
you type a name.

**A terminal already on the bakery** doesn't follow when you edit the bakery. `coswitch show` [tells you
so](everyday.md#when-the-context-has-changed-since), and `coswitch use bakery` brings the change.

## Just one command

To run one thing for the bakery without leaving the museum:

<!-- continue -->
```console
$ coswitch run bakery -- printenv API_HOST
bakery.test
$ echo $API_HOST
museum.test
```

Whatever follows the `--` gets the bakery's variables, email and tools, but runs in the folder you're in. This
terminal keeps the museum's.

## Look before you go

`show` with a name changes nothing. It prints what a switch would do, here in a terminal you've just opened:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch ~/work/bakery ~/work/museum
awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/projects.md" > ~/.config/coswitch/config.yaml; cd ~
-->
```console
$ coswitch show museum
museum
  API_HOST               museum.test
  git.email              ada@museum.example
  folder: ~/work/museum

Switching this terminal to it would change:
  + GIT_AUTHOR_EMAIL, GIT_COMMITTER_EMAIL=ada@museum.example   git.email
  + API_HOST=museum.test       API_HOST
  ~ cd ~/work/museum (was ~)   folder of museum
```

## Next

With a terminal open for each, how do you know which is the bakery's? [The prompt can say so](everyday.md).
Then:

- The bakery wants you to push with a key of its own: [Commit under the right address](git.md).
- One of your tools has to move too: [Switch Node, Docker, Terraform and more](tools.md).
- One client has a test server and a live one: [Go from local to staging and live](environments.md).
