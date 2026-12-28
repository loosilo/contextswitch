# Update or remove it

contextswitch keeps what each piece of work needs under a name, and `coswitch use bakery` gives the bakery's
settings to one terminal. This page is for when you have it: getting the newest version, going back to an
earlier one, or taking it off your machine again with all it left there. To get it, [start here](start.md).

## Update

Run the install line again:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh && exec $SHELL
```

It replaces the program and nothing else. Your contexts (the names you switch to, with their settings), your
passwords and your prompt stay, and so do the lines in your startup file. If you put coswitch in a folder of
your own with `COSWITCH_INSTALL_DIR`, name it again: [here is the
line](troubleshooting.md#the-installer-says-nothing-installed-or-stops).

`coswitch --version` says which one you have now. If it isn't the [latest
release](https://github.com/loosilo/contextswitch/releases/latest), another copy comes first on your `PATH`, and
`coswitch doctor` shows where it is.

An update does not switch [hold](everyday.md#hold) on. coswitch asks you once whether it should, and a
`coswitch hold off` of yours stays.

[What's new](../CHANGELOG.md) in each version. To have the name in your prompt, which older versions didn't
offer, see [In your prompt](everyday.md#in-your-prompt).

[Tab](commands.md#tab) completes names in any terminal you open after the update. If you added a
`coswitch completion` line for that, it still works, and you can delete it.

## Go back to an earlier version

If this terminal is switched, type `coswitch off` first, so that the version you have can put you back in the
folder you started in. Then name the release you want, here `0.2.1`:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | COSWITCH_VERSION=0.2.1 sh && exec $SHELL
```

If you put the program in a folder of your own, name that too, after the `|`:
`COSWITCH_VERSION=0.2.1 COSWITCH_INSTALL_DIR="$HOME/bin" sh`. Your contexts, passwords and history stay where
they are. In 0.2.1 and 0.2.0 the prompt goes back to how it usually looks. `coswitch use`, `back` and `off`
still work. To come forward again, [update](#update).

### What an older version reads differently

0.2.1 and earlier read some contexts differently. Check these before you run your programs. Each change still
works once you have come forward again.

- 0.1.0 refuses a file with variables directly under a context's name. Move them under `env:`.
- `DATA: ~/data/estuary` reaches your program with the `~` still in it. Write the full path, such as
  `DATA: /Users/ada/data/estuary`.
- Say `staging` [builds on another context](environments.md) with `extends`, and both have a `DB_PASSWORD`. The
  other's is in the keychain, and staging's is written in the file. An older version gives `staging` the other's
  password. So put staging's own in the keychain too:

  ```sh
  coswitch secret set DB_PASSWORD -c staging
  ```

  It asks for the password, and takes the plain line out of your file.
- An address with a password filled in, such as `DATABASE_URL: postgres://app:${DB_PASSWORD}@db.example/app`,
  reaches your program without the right password. That's so for `${secrets.DB_PASSWORD}` too. Keep the whole
  address in the keychain instead, and type it with the password in it. If the context is `warehouse`:

  ```sh
  coswitch secret set DATABASE_URL -c warehouse
  ```

  If another context `extends` `warehouse` and has a password of its own, store an address for that one too, or
  it gets the one from `warehouse`. When a password changes, store its addresses again.

## Remove

Go from top to bottom, since the first steps need the program. In a terminal that is switched, type
`coswitch off` first, or close it when you're done.

### 1. Your passwords

Skip this if `coswitch secret ls` lists nothing. Otherwise your keychain has them, and deleting them can't be
undone. To read one you still need, on a Mac:

```sh
security find-generic-password -s coswitch -a bakery/DB_PASS -w
```

On Linux:

```sh
secret-tool lookup service coswitch item bakery/DB_PASS
```

Then delete what coswitch stored, and only that. Take each name from the list that `coswitch secret ls` prints:

```sh
coswitch secret rm DB_PASS -c bakery
```

If you have many, this deletes all of coswitch's at once. On a Mac:

```sh
while security delete-generic-password -s coswitch >/dev/null 2>&1; do :; done
```

On Linux:

```sh
secret-tool clear service coswitch
```

To see that they're gone, `security find-generic-password -s coswitch` says the item could not be found, and
`secret-tool search --all service coswitch` prints nothing.

### 2. The lines in your startup file

```sh
coswitch init --uninstall
```

It takes out the lines that end in `# added by coswitch` and prints them. If you set up both zsh and bash, run
it once in each. An older version may leave some: delete any line that still ends in `# added by coswitch` from
`~/.zshrc`, `~/.bashrc` and `~/.bash_profile`.

- **You have other programs in `~/.local/bin`.** The line that was taken out may be the one that let your shell
  find them. If a command of yours is not found in a new terminal, add `export PATH="$HOME/.local/bin:$PATH"` to
  your startup file yourself.
- **It says `hand-written line kept`.** That's a coswitch line you typed yourself, so it's left to you: delete
  it.
- **You added a `coswitch completion` line.** Delete it too, or new terminals will complain.
- **You added `COSWITCH_TAB=off`.** Delete that line too.

### 3. AWS profiles

Only if you ran `coswitch discover`. In `~/.aws/config`, delete from `# BEGIN coswitch` to `# END coswitch`,
both lines included. The rest is yours. Scripts that use one of those profiles will stop working.

### 4. The program

```sh
rm ~/.local/bin/coswitch
```

If you chose another folder, it's there.

### 5. Its folders

Look inside first, because your own work is there:

- `~/.config/coswitch/config.yaml` has your contexts. Keep a copy if you might come back. If you keep your
  contexts with your dotfiles, this is only a link (`ls -l` shows it), and the real file stays where it is.
- `~/.config/coswitch/plugins/` has the tools you added.
- `~/.config/coswitch/eks.kubeconfig` has the clusters `coswitch discover` found.
- `~/.local/state/coswitch/` has the history with the reasons you typed, copies of your contexts and
  `~/.aws/config` from before `discover`, and working files.

```sh
rm -r ~/.config/coswitch ~/.local/state/coswitch
```

If you set `XDG_CONFIG_HOME`, `XDG_STATE_HOME` or `COSWITCH_CONFIG`, look where they point. If you chose the
folder yourself, it may hold a few `.edit-*.yaml` files too, copies from an edit that didn't finish. If you set
`COSWITCH_KEYCHAIN` to a keychain file of your own, put that file's path at the end of each `security` command
in step 1.

### What's left

Empty folders, and things that aren't coswitch's to delete: lines you wrote yourself, a `COSWITCH_PROMPT` you
put in your prompt (now empty), the AWS CLI's sign-ins in `~/.aws/cli` and `~/.aws/sso`, and `~/coswitch-demo`
or `~/try` if you tried the examples.

## Next

Something in here didn't do what it says? [Look up the message](troubleshooting.md), or [tell
us](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
