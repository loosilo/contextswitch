# Make your first switch

If you work on two projects in the same terminal, the second one gets the first one's settings: its database,
its password, its email on your commits. contextswitch keeps the settings of each project under a name. You type
the name, and the terminal you're in gets that project's settings and loses the other's. Your other terminals
don't change.

On this page you install it, name two projects, switch between them and come back. The tool is called
contextswitch and the command you type is `coswitch`. It works in zsh and bash, on macOS and Linux.

<a id="install"></a>

## Install it

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh && exec $SHELL
```

It asks whether your prompt should show the name you're on, and whether it may add the lines it shows you to
your shell's startup file. Press Enter for yes. There is more on [what the installer
does](#what-the-installer-does) below. If you then see `command not found`, [here is
why](troubleshooting.md#command-not-found).

<a id="your-first-two-contexts"></a>

## Name two projects

Have you got two projects with a `.env` file? Use those. coswitch reads the files and doesn't change them. If
not, this makes two to practise on:

<!-- run: needs a keychain -->
<!-- setup
eval "$(coswitch init bash)"
git config --global user.name Ada && git config --global user.email ada@home.example
-->
```sh
mkdir -p ~/try/bakery ~/try/museum
cd ~/try
echo DB_NAME=bakery > bakery/.env
echo DB_PASS=plum-tart >> bakery/.env
echo DB_NAME=museum > museum/.env
```

Now give each one a name:

<!-- continue: needs a keychain -->
```console
$ coswitch secret import bakery/.env -c bakery
Created context bakery in ~/.config/coswitch/config.yaml.
Written in ~/.config/coswitch/config.yaml:
  DB_NAME
Hidden in the macOS Keychain:
  DB_PASS
Switch to it with `coswitch use bakery`.
bakery/.env still holds every value in plain text; delete it once nothing else
reads it.
$ coswitch secret import museum/.env -c museum
Created context museum in ~/.config/coswitch/config.yaml.
Written in ~/.config/coswitch/config.yaml:
  DB_NAME
Switch to it with `coswitch use museum`.
museum/.env still holds every value in plain text; delete it once nothing else
reads it.
```

Such a name, with the settings under it, is called a **context**, and you have two. They're in a file you can
read, `~/.config/coswitch/config.yaml`. The password isn't in there: it went to the macOS Keychain, or on Linux
to your desktop's keyring. On a server that has no keyring, leave the `DB_PASS` line out; [passwords work
differently there](scripts.md#a-server-without-a-keyring).

How did it know the password? By the name, and by how the value looks. It prints which names went where. Leave
the `.env` files where they are for now. [When to delete them](secrets.md#then-delete-the-file) comes later.

## Switch

<!-- continue: needs a keychain -->
```console
$ coswitch use bakery
Switched to bakery
  DB_NAME    bakery
  DB_PASS    ••••••  new
$ coswitch use museum
Switched to museum
  DB_NAME    museum  was bakery
  DB_PASS    not set  was ••••••
```

Each line says what you have now and what was there before. Dots look alike, so beside a password coswitch
says `new`, `changed` or `same`. The museum has no password, so the bakery's was taken away. Nothing you start
here can use it by mistake. (A program that was already running keeps what it was started with.) Your shell
agrees:

<!-- continue: needs a keychain -->
```console
$ echo $DB_NAME
museum
```

Now open a second terminal and type `echo $DB_NAME` there. It prints an empty line: nothing changed in that one.
A switch belongs to the terminal you type it in.

## Come back

<!-- continue: needs a keychain -->
```console
$ coswitch back
Back to bakery (was museum).
  DB_NAME    bakery  was museum
  DB_PASS    ••••••  new
$ coswitch off
coswitch is off in this terminal; every variable is as it was before.
  DB_NAME    not set  was bakery
  DB_PASS    not set  was ••••••
```

`back` undoes the last switch. `off` undoes all of them, and the terminal is as it was when you opened it.

You needn't type a name out: after `coswitch use mu`, press [Tab](commands.md#tab) and it becomes `museum`.

## Add your git email

A context can hold more than a `.env` file does. Switch to the bakery and set the email your commits should
carry. `set` changes this terminal only, and `save` keeps the change in the context:

<!-- continue: needs a keychain -->
```console
$ coswitch use bakery
Switched to bakery
  DB_NAME    bakery
  DB_PASS    ••••••  new
$ coswitch set git.email=ada@bakery.example
Set git.email to ada@bakery.example in this terminal only (was not set).
  + GIT_AUTHOR_EMAIL, GIT_COMMITTER_EMAIL=ada@bakery.example   git.email
bakery is unchanged in ~/.config/coswitch/config.yaml. Undo: coswitch back. Keep: coswitch save
$ coswitch save --yes
Saved to bakery in ~/.config/coswitch/config.yaml:
  git.email: not set → ada@bakery.example
```

From now on, git uses that email in any terminal that's on the bakery, and in no other:

<!-- continue: needs a keychain -->
```console
$ git var GIT_AUTHOR_IDENT
Ada <ada@bakery.example> 1798347841 +0100
$ coswitch use museum
Switched to museum
  DB_NAME    museum  was bakery
  DB_PASS    not set  was ••••••
  git        not set  was ada@bakery.example
$ git var GIT_AUTHOR_IDENT
Ada <ada@home.example> 1798347841 +0100
```

## Next

[Keep two clients apart](projects.md) adds a folder to go to, and shows the file with your contexts. Or go
straight to what you need:

- My app reads `.env` by itself. [Which value does it get?](secrets.md#if-your-app-reads-env-itself)
- I want to be [asked before I touch production](production.md).
- I have [a tool of my own](your-own-tools.md) that should switch too.
- I was only trying. Remove the two contexts with `coswitch edit`, the password goes with them, and delete
  `~/try`. To remove coswitch too, see [Update or remove it](update-remove.md).

## What the installer does

It puts one program, `coswitch`, in `~/.local/bin`, without sudo. Then it asks:

```text
When a terminal is switched to client-a, show it in the prompt: [client-a] ~ %? [Y/n]

So that every new terminal has it, this goes at the end of ~/.zshrc:
  export PATH="$HOME/.local/bin:$PATH" # added by coswitch
  eval "$(COSWITCH_INIT=prompt coswitch init zsh)" # added by coswitch
Add it? [Y/n]
```

`client-a` is only an example of a name. Nothing goes into a startup file that you haven't been shown. The
`exec $SHELL` at the end of the install line starts your shell again in the same window, so that `coswitch` is
there at once.

- **You said no and changed your mind.** `~/.local/bin/coswitch init` asks again.
- **You have a prompt of your own,** such as Starship. Then it doesn't ask the first question.
  [Here is how to add the name](everyday.md#in-your-prompt).
- **You use bash on a Mac.** It also adds a line to `~/.bash_profile`, or the login file you have, that loads
  `~/.bashrc`.
- **Nobody is there to answer,** as in a CI job. It asks nothing and changes no startup file.
- **You want the program in another folder.** Set `COSWITCH_INSTALL_DIR`, [as shown
  here](troubleshooting.md#the-installer-says-nothing-installed-or-stops).
- **You want your contexts with your dotfiles.** `coswitch init --contexts ~/dotfiles/coswitch` keeps them
  there.

It checks the download against the release's `checksums.txt`. If you have the [GitHub
CLI](https://cli.github.com) 2.62 or newer and are signed in, it also checks GitHub's record that this
repository built the file, and installs nothing if that fails. Otherwise it says
`Who built it was not checked.`, and you can [check it
yourself](troubleshooting.md#who-built-it-was-not-checked).
