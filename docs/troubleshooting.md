# Stuck, updating, removing

Search this page for the words on your screen. `coswitch doctor` checks your setup and prints a command
for most of what it finds.

- [command not found](#command-not-found)
- [shell function not loaded](#this-terminal-has-not-loaded-coswitchs-shell-function)
- [not what you expected](#a-tool-is-not-where-you-expected)
- [a plugin isn't read](#a-plugin-is-not-read)
- [the installer refuses](#the-installer-says-nothing-installed-or-stops)
- [who built it was not checked](#who-built-it-was-not-checked)
- [kubectl asks localhost:8080](#the-connection-to-the-server-localhost8080-was-refused)
- [expired AWS sign-in](#token-has-expired-and-refresh-failed)
- [wrong AWS account](#the-wrong-aws-account)
- [update](#update) · [go back](#go-back-to-an-earlier-version) · [remove](#remove)

## command not found

```text
zsh: command not found: coswitch
bash: coswitch: command not found
coswitch: command not found
/Users/you/.zshrc:1: command not found: coswitch
coswitch: cannot find the coswitch binary on PATH; run this, and add it to ~/.zshrc before running init again:
```

See whether the program is there:

```sh
ls ~/.local/bin/coswitch
```

If it isn't, [install it](../README.md#install). If it is, and you have just installed, this terminal may not
have read your startup file again: type `exec "$SHELL"`. Otherwise your shell isn't looking in that folder.
Run it by its path, and it adds the `PATH` line where it belongs, after showing it to you:

```sh
~/.local/bin/coswitch init
```

Then open a new terminal. If it says the line is already there and a new terminal still opens with
`command not found`, something later in `~/.zshrc` or `~/.bashrc` sets `PATH` afresh, or your `PATH` is set
too late (Ubuntu does this over SSH). Put this line just above the one that runs `coswitch init`:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

If you installed with `COSWITCH_INSTALL_DIR`, write that folder's full path in place of all of
`~/.local/bin` or `$HOME/.local/bin`.

## this terminal has not loaded coswitch's shell function

```text
coswitch: this terminal has not loaded coswitch's shell function
!   coswitch function is not loaded in this shell
```

The first is from a command, the second from `coswitch doctor`. The line under the first says which case you're in.

- `~/.zshrc has no coswitch line` (or `~/.bashrc`)\
  Run `coswitch init`, then open a new terminal.
- `~/.zshrc already has coswitch's line: open a new terminal`\
  Open a new terminal: this one started before the line was there. If the new one opens with `command not found`, [fix that](#command-not-found).
- `~/.bashrc has coswitch's line, but ~/.bash_profile does not load it`\
  On a Mac, `coswitch init` adds the line that does. Elsewhere, run the command `coswitch doctor` prints under
  `function is not loaded`. Then open a new terminal.

**In a script** you get this message however many terminals you open: a script doesn't load the function. Use
`run`, which needs none:

```sh
coswitch run client-a -- ./deploy.sh
```

## A tool is not where you expected

```sh
coswitch show     # what this terminal is on, and what's in the way
```

- `✗ GIT_AUTHOR_EMAIL was changed outside coswitch.` (or another variable)\
  Something set it after you switched. `coswitch use NAME` sets it again.
- `✗ GH_TOKEN can override github.` (or another variable)\
  Something set it after you switched, and the tool listens to it first. The line under it takes it out.
- `docker has no context client-a`, `gcloud has no configuration client-a`, `is not there yet`\
  The switch is right; what it points at isn't on this machine. Make it with the tool itself, or fix the name with `coswitch edit`.
- `This terminal has no context.`\
  This terminal was never switched: each one is separate. `coswitch use NAME`.
- The lane isn't listed\
  The context says nothing about that tool, so coswitch left it as it was. `coswitch edit NAME` adds it.
- `context now says …`, `keychain now has another` or `context no longer sets it`\
  The context changed after this terminal was switched. The line under the list is the command that brings it.
- `changed here` or `taken from`\
  You switched that lane alone. `coswitch reset` goes back to the context as saved.

## A plugin is not read

```text
not read: ~/.config/coswitch/plugins/fly.yaml: line 1: no plugin file has "set"
```

`coswitch plugin` and `coswitch doctor` say this of a file in your plugins folder. Only the contexts that use
that plugin stop working. Fix the line it names; [Your own tools](your-own-tools.md) lists what a file can say.

`a context has a meaning for node already; rename the file` is about its name: that word is taken. Rename the file, and the
key in the contexts that used it.

## The installer says nothing installed, or stops

- `coswitch: could not download`\
  The `curl:` line above says why. Check your network or proxy, then run the install command again.
- `coswitch: checksum verification failed`\
  The download was damaged. Run the install command again. If it keeps failing, [report it](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
- `coswitch: gh could not verify`, and the `Error:` line says `HTTP 404` or `no attestations found`\
  **Don't use that file.** [Report it privately](../SECURITY.md).
- `coswitch: gh could not verify` and `HTTP 401: Bad credentials`\
  Your GitHub CLI login is stale. `gh auth status` shows which. Run `gh auth login`, or `unset GH_TOKEN` if the token comes from there, and install again. Without a login the file is only checked against the release's checksums.
- `coswitch: could not write to` or `could not create`\
  You can't write to that folder. `ls -ld ~ ~/.local ~/.local/bin` shows whose it is. Use the command below.
- `coswitch: COSWITCH_INSTALL_DIR must be an absolute path`\
  Use a full path, such as `"$HOME/bin"`.
- `Nobody is here to answer, so no startup file was changed.`\
  It ran without a terminal, or with `CI` set. coswitch is installed; run the command it prints to set up a shell.
- `is read-only; add the lines above to it`\
  Something else manages that file, such as a dotfile manager. Add the lines it showed there.
- `PATH resolves coswitch to a different binary`\
  Another copy comes first. Remove it, or run the `export` line it prints and add it to your startup file.

If a folder is owned by `root`, take it back with `sudo chown "$(id -un)" ~/.local ~/.local/bin`. If it's
yours but read-only, `chmod u+w` it. Or install somewhere else:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | COSWITCH_INSTALL_DIR="$HOME/bin" sh && exec "$SHELL"
```

## Who built it was not checked

The installer checked the download against the release's checksums. Checking who built it takes the
[GitHub CLI](https://cli.github.com), 2.62 or newer and signed in (an older one refuses a good file). To
check the program you have:

```sh
gh attestation verify ~/.local/bin/coswitch --repo loosilo/contextswitch
```

If it says `HTTP 404` or `no attestations found`, **don't use that file** and
[report it privately](../SECURITY.md). `HTTP 401: Bad credentials` is your own login: `gh auth login`.

## The connection to the server localhost:8080 was refused

```text
The connection to the server localhost:8080 was refused - did you specify the right host or port?
error: current-context is not set
```

kubectl has no cluster to ask. Run `coswitch show`:

- `kubernetes.context     none`\
  **The context asks for no cluster**, with `kubernetes: ""`, so that nothing reaches one from here. If that's what you want, nothing is broken.
- No `kubernetes.context` line\
  The context says nothing about kubectl, so it reads your own `~/.kube/config`, and that has no current context.

To use the cluster of another context, in this terminal only:

```sh
coswitch take kubectl client-a
```

To give the context a cluster for good, run `coswitch edit`, write `kubernetes: NAME` with a name from
`kubectl config get-contexts`, and `coswitch use` it again.

## Token has expired and refresh failed

```text
Error when retrieving token from sso: Token has expired and refresh failed
Error loading SSO Token: Token for acme does not exist
!   SSO session acme: token expired 4h34m ago
```

The first two come from the AWS CLI (newer versions put `aws: [ERROR]:` in front), the third from
`coswitch doctor`. Switch to your context again, and coswitch signs you in first:

```sh
coswitch use client-a
```

Or sign in by hand, with your session's name in place of `acme`:

```sh
aws sso login --sso-session acme
```

If you see `coswitch: aws sso login failed`, read the lines above it: they're the AWS CLI's reason.
`Could not connect to the endpoint URL` is your network, VPN or proxy. Your terminal wasn't changed, so fix
that and run the same command again.

## The wrong AWS account

```sh
aws sts get-caller-identity   # which account am I?
coswitch show                 # what coswitch thinks, and what's in the way
```

- `✗ AWS_ACCESS_KEY_ID can override aws.profile.` (or another variable)\
  Keys in this terminal beat your profile. Run what the `To fix:` line says.
- `✗ AWS_PROFILE was changed outside coswitch.`\
  Something set it after you switched. `coswitch use NAME` sets it back.
- `This terminal has no context.`\
  This terminal was never switched: each one is separate. `coswitch use NAME`. Without it, `aws` may say `Unable to locate credentials` or `You must specify a region`.
- No `✗`, but `aws.profile` is not the one you expected\
  The context names the wrong profile. `coswitch edit NAME`, fix `aws.profile`, then `coswitch use NAME`.

A command with its own `--profile` or `AWS_PROFILE=...` in front goes where that says.

## Update

Run the install command again. If you chose a folder with `COSWITCH_INSTALL_DIR`, choose the same one,
after the `|`:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh && exec "$SHELL"
coswitch --version
```

It replaces the program and nothing else: your contexts, secrets, prompt and startup lines stay, and lines
that are there are not added again. To have the context's name in your prompt, see
[In your prompt](everyday.md#in-your-prompt).

Version didn't change? Compare it with the [latest release](https://github.com/loosilo/contextswitch/releases/latest).
If there is a newer one, `coswitch doctor` shows which file runs when you type `coswitch`. It should be
the file the installer said it installed to.

## Go back to an earlier version

If this terminal is switched, run `coswitch off` first so the current version can put you back in the
folder you started in.

Paste this into zsh or bash. Replace `0.2.1` with the release number you want. If you installed into a
folder of your own, pass the same `COSWITCH_INSTALL_DIR` after the `|` as when you update.

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | COSWITCH_VERSION=0.2.1 sh && exec "$SHELL"
```

Your contexts, keychain secrets and switch history stay where they are. In 0.2.1 and 0.2.0 the prompt
goes back to its usual appearance. `coswitch use`, `back` and `off` still work. To come forward again, run
the [Update](#update) command.

If a new terminal says `unknown flag: --prompt`, your startup file has `init zsh --prompt` or
`init bash --prompt`, which only an early 0.3.0 build wrote. In that line, put `COSWITCH_INIT=prompt `
before `coswitch` and take `--prompt` away.

### What an older version reads differently

0.2.1 and earlier read some contexts differently. Check these before you run your programs. Each change
still works once you have come forward again.

- 0.1.0 also refuses a file with variables directly under a context name. Move them under `env:`.
- `T: ~/data/estuary` reaches your program with the `~` still in it. Write the full path, for example
  `T: /Users/ada/data/estuary`.
- A context that sets a plain `DB_PASSWORD` gets the keychain password of the one it `extends` instead.
  Keep its own in the keychain too. If the context is `staging`:

  ```sh
  coswitch secret set DB_PASSWORD -c staging
  ```

  It asks for the password, and takes the plain line out of your file.
- An address such as `DATABASE_URL: postgres://app:${DB_PASSWORD}@db.example/app` loses its keychain
  password. Written with `${secrets.DB_PASSWORD}`, it gets the keychain item's name in that place. Either
  way, keep the whole address in the keychain instead, typing it with the password in place:

  ```sh
  coswitch secret set DATABASE_URL -c warehouse
  ```

  Do the same for each context that `extends` it and has a password of its own, or that context gets this
  address. When a password changes, store its addresses again.

## Remove

Do these in order: the first steps need the program. In a terminal coswitch has switched, run
`coswitch off` first, or close it when you're done.

**1. Secrets**, if you used `coswitch secret`. They're in your keychain, and deleting them can't be undone.
`coswitch secret ls` shows them. To read one you still need:

```sh
security find-generic-password -s coswitch -a client-a/DB_PASSWORD -w   # macOS
secret-tool lookup service coswitch item client-a/DB_PASSWORD           # Linux
```

Then delete every item coswitch stored:

```sh
# macOS
while security delete-generic-password -s coswitch >/dev/null 2>&1; do :; done
# Linux
secret-tool clear service coswitch
```

To check they're gone, `security find-generic-password -s coswitch` (macOS) says the item could not be
found, and `secret-tool search --all service coswitch` (Linux) prints nothing.

**2. The startup lines.** Run this in zsh, in bash, or once in each if you set up both:

```sh
coswitch init --uninstall
```

It removes every line coswitch added, each ending `# added by coswitch`, and prints what it removed. If a
program older than this did the removing, delete what is left ending that way in `~/.zshrc`, `~/.bashrc` and
`~/.bash_profile`. If other programs live in `~/.local/bin`, keep a `PATH` line of your own.

If it says `hand-written line kept`, delete yours yourself. Also delete any `coswitch completion` line you
added, or new terminals will complain.

**3. AWS profiles**, if you ran `coswitch discover`. Open `~/.aws/config` and delete from `# BEGIN coswitch`
to `# END coswitch`, both lines included. Leave the rest: it's yours. Scripts that use one of the deleted
profile names will stop working.

**4. The program:**

```sh
rm ~/.local/bin/coswitch      # or in the folder you chose
```

**5. Its folders.** Look first, because some of this is your own work:

- `~/.config/coswitch/config.yaml`\
  **Yours:** your contexts. Keep a copy if you might come back. If `ls -l` shows it's a link, the file is in the folder you chose: deleting the link keeps it.
- `~/.config/coswitch/plugins/`\
  **Yours:** plugins you wrote, if any.
- `.edit-*.yaml`, next to `config.yaml`\
  Copies of your contexts from a `coswitch edit` that didn't finish. In a folder you chose, `rm -r` below won't reach them.
- `~/.config/coswitch/eks.kubeconfig`\
  Clusters `discover` found.
- `~/.local/state/coswitch/`\
  Your switch history with the reasons you typed, copies of `~/.aws/config` and your contexts from before `discover`, and working files.

```sh
rm -r ~/.config/coswitch ~/.local/state/coswitch
```

If you set `XDG_CONFIG_HOME`, `XDG_STATE_HOME` or `COSWITCH_CONFIG`, look where they point. With
`COSWITCH_KEYCHAIN`, put that file at the end of each `security` command in step 1.

**What's left** is empty folders, and things that aren't coswitch's to delete: lines you wrote yourself (other
tools may need a `PATH` line), any `COSWITCH_PROMPT` you put in your prompt (now empty), `~/.aws/cli` and `~/.aws/sso` (the AWS
CLI's sign-ins), and `~/coswitch-demo` if you tried the demo, which you can delete.
