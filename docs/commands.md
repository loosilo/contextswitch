# Every command

contextswitch keeps what each piece of work needs under a name, and gives it to one terminal when you type that
name. Your other terminals stay as they were. Its command is `coswitch`, and this is all you can type after it.
If you're only getting to know it, three will do: `coswitch use bakery` switches this terminal to the bakery's
settings and says what changed, `coswitch back` returns, and `coswitch show` says where you are. [Your first
switch](start.md) shows them at work, and how to install it.

`bakery` and `museum` stand for names of yours. Such a name, with the settings under it (variables, passwords, a
git email, tools), is called a **context**.

## In this terminal

| You want to | Type |
| --- | --- |
| switch to a context | `coswitch use bakery` |
| undo the last switch or change | `coswitch back` |
| undo all of them, as if you had never switched | `coswitch off` |
| run one command in a context, and stay where you are | `coswitch run bakery -- npm test` |
| change one value | `coswitch set PORT=4000` |
| list everything you can change, and pick | `coswitch set` |
| point one tool somewhere else, here Terraform at its workspace `sandbox` | `coswitch lane terraform sandbox` |
| borrow one part of another context, here its variables | `coswitch take variables museum` |
| drop what you changed, and stay on the context | `coswitch reset` |
| keep what you changed, in this context | `coswitch save` |
| keep it as a new context | `coswitch save bakery-compare` |

The start of a name will do, if only one context begins that way: `coswitch use bak`. How `set`, `lane`, `take`,
`reset` and `save` go together is on [Change one thing for now](lanes.md).

## Tab

Press Tab and `coswitch` finishes what you're typing: a command, the name of a context wherever one goes, or
what `lane` and `set` take, your variables among them. `coswitch use mu` and Tab gives `coswitch use museum`,
and `coswitch set DB` offers `DB_NAME=`. It comes with the line that
[setting up your shell](start.md#what-the-installer-does) adds, for zsh and bash, so there is nothing more to
add. After an update, open a new terminal.

Tab only reads files: your contexts, and the lists your tools keep on disk, such as AWS profiles or the Node
versions you have installed. It starts none of those tools and none of your plugins, and asks your keychain
nothing. Of your variables and secrets it shows the names, never a value.

Where only a name `coswitch` knows can go, as after `use`, `secret rm`, or `lane aws` when it knows any values,
Tab finds no file for a word that fits none of them. Where a file can go, as in `secret import` or
`set API_URL=`, you get file names, and after the `--` of `run` you get commands and files.

A completion for `coswitch` that you set up yourself stays. To have none from coswitch, put this line in
`~/.zshrc`, or in `~/.bashrc` above the coswitch line:

```sh
COSWITCH_TAB=off
```

## To look

| You want to | Type |
| --- | --- |
| see it all on one screen, and switch from there | `coswitch` |
| see what this terminal has | `coswitch show` |
| see every variable too | `coswitch show -v` |
| see what a switch would change, without switching | `coswitch show bakery` |
| list your contexts | `coswitch list` |
| see what differs between two | `coswitch diff bakery museum` |
| see past switches, and [why you went to production](production.md) | `coswitch history` |
| find out what's wrong | `coswitch doctor` |

## To set up

| You want to | Type |
| --- | --- |
| turn a `.env` file into a context, its passwords in your keychain | `coswitch secret import .env -c bakery` |
| open your contexts in your editor | `coswitch edit` |
| store a password | `coswitch secret set DB_PASS -c bakery` |
| list your passwords, without their values | `coswitch secret ls` |
| delete one | `coswitch secret rm DB_PASS -c bakery` |
| delete those that no context uses | `coswitch secret prune` |
| see which tools it knows | `coswitch plugin` |
| add a tool of yours | `coswitch plugin new heroku --sets HEROKU_APP` |
| get a context for every AWS account you sign in to with SSO | `coswitch discover` |
| set up your shell, if the installer didn't | `coswitch init` |
| be asked before a commit goes out with the wrong email | [`coswitch hold commits`](everyday.md#hold) |
| be asked before a deploy or a script uses the wrong settings too | `coswitch hold on` |
| see what waits now | `coswitch hold` |
| stop being asked, in every terminal | `coswitch hold off` |
| show the name in your prompt | `coswitch init --prompt` |
| keep your contexts with your dotfiles | `coswitch init --contexts ~/dotfiles/coswitch` |

`coswitch --help` lists the commands, and `coswitch use --help` tells you all about one.

## In a script

A script has no terminal of its own to switch, so it uses `coswitch run`. [Use it in scripts, cron and on
servers](scripts.md) has that, the exit codes and `--json`.

## Next

What can stand in a context: [Every setting](contexts.md).
