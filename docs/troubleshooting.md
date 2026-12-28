# A message on your screen

contextswitch keeps what each piece of work needs under a name: server addresses, passwords, a git email,
versions. Type `coswitch use bakery`, and one terminal has all of the bakery's. This page is for when that
command says something you didn't expect. If you don't have it yet, [your first switch](start.md) is the page to
begin with.

Find the words you see, in the list or with your browser's search. `coswitch doctor` looks over your whole setup
and prints a command for most of what it finds. A name, with the settings under it, is called a
**context**.

**Getting started**

- [command not found](#command-not-found)
- [this terminal has not loaded coswitch's shell
  function](#this-terminal-has-not-loaded-coswitchs-shell-function)
- [there are no contexts yet](#there-are-no-contexts-yet)
- [the installer refuses](#the-installer-says-nothing-installed-or-stops)
- [who built it was not checked](#who-built-it-was-not-checked)

**When you switch**

- [no context of that name](#no-context-in-the-file)
- [is not a lane coswitch knows](#is-not-a-lane-coswitch-knows)
- [is not installed, is not a directory, is not set](#the-switch-stops-and-names-what-is-missing)
- [asks why before switching](#asks-why-before-switching)
- [secrets need secret-tool](#secrets-need-secret-tool)

**After you switched**

- [a tool is not where you expected](#a-tool-is-not-where-you-expected)
- [a file of yours is not read](#not-read)

**From other tools**

- [kubectl asks localhost:8080](#the-connection-to-the-server-localhost8080-was-refused)
- [an expired AWS sign-in](#token-has-expired-and-refresh-failed)
- [the wrong AWS account](#the-wrong-aws-account)

<a id="update"></a><a id="go-back-to-an-earlier-version"></a><a id="what-an-older-version-reads-differently"></a><a id="remove"></a>

**Update, go back or remove:** that has a page of its own. [Get the newest version](update-remove.md#update),
[go back to an earlier one](update-remove.md#go-back-to-an-earlier-version) or [take it off your
machine](update-remove.md#remove).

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

If it isn't, [install it](start.md#install-it). If it is, and you have just installed, this terminal may not
have read your startup file again: type `exec "$SHELL"`. If that doesn't help, your shell isn't looking in that
folder. This adds the `PATH` line where it belongs, after showing it to you:

```sh
~/.local/bin/coswitch init
```

Then open a new terminal. If it says the line is already there and a new terminal still opens with
`command not found`, something later in `~/.zshrc` or `~/.bashrc` sets `PATH` afresh, or your `PATH` is set too
late (Ubuntu does this over SSH). Put this line just above the one that runs `coswitch init`:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

If you installed with `COSWITCH_INSTALL_DIR`, write that folder's full path in place of all of `~/.local/bin` or
`$HOME/.local/bin`.

## this terminal has not loaded coswitch's shell function

```text
coswitch: this terminal has not loaded coswitch's shell function
!   coswitch function is not loaded in this shell
```

The first is from a command, the second from `coswitch doctor`. The line under the first says which case you're
in.

- `~/.zshrc has no coswitch line` (or `~/.bashrc`)\
  Run `coswitch init`, then open a new terminal.
- `~/.zshrc already has coswitch's line: open a new terminal`\
  Open a new terminal: this one started before the line was there. If the new one opens with
  `command not found`, [fix that](#command-not-found).
- `~/.bashrc has coswitch's line, but ~/.bash_profile does not load it`\
  On a Mac, `coswitch init` adds the line that does. Elsewhere, run the command `coswitch doctor` prints under
  `function is not loaded`. Then open a new terminal.

**In a script** you get this message however many terminals you open: a script doesn't load the function. Use
`run`, which needs none:

```sh
coswitch run bakery -- ./deploy.sh
```

## there are no contexts yet

```text
coswitch: there are no contexts yet; run `coswitch new` in a folder you work in, or run `coswitch edit`
```

You haven't saved one, or coswitch reads another file than you think: `coswitch show` begins with the file it
reads. [Make your first switch](start.md) takes you from here to a saved context.

## The installer says nothing installed, or stops

- `coswitch: could not download`\
  The `curl:` line above says why. Check your network or proxy, then run the install command again.
- `coswitch: checksum verification failed`\
  The download was damaged. Run the install command again. If it keeps failing,
  [report it](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
- `coswitch: gh could not verify`, and the `Error:` line says `HTTP 404` or `no attestations found`\
  **Don't use that file.** [Report it privately](../SECURITY.md).
- `coswitch: gh could not verify` and `HTTP 401: Bad credentials`\
  Your GitHub CLI login is stale. `gh auth status` shows which. Run `gh auth login`, or `unset GH_TOKEN` if the
  token comes from there, and install again. Without a login the file is only checked against the release's
  checksums.
- `coswitch: could not write to` or `could not create`\
  You can't write to that folder. `ls -ld ~ ~/.local ~/.local/bin` shows whose it is. Use the command below.
- `coswitch: COSWITCH_INSTALL_DIR must be an absolute path`\
  Use a full path, such as `"$HOME/bin"`.
- `Nobody is here to answer, so no startup file was changed.`\
  It ran without a terminal, or with `CI` set. coswitch is installed; run the command it prints to set up a
  shell.
- `is read-only; add the lines above to it`\
  Something else manages that file, such as a dotfile manager. Add the lines it showed there.
- `PATH resolves coswitch to a different binary`\
  Another copy comes first. Remove it, or run the `export` line it prints and add it to your startup file.

If a folder is owned by `root`, take it back with `sudo chown "$(id -un)" ~/.local ~/.local/bin`. If it's yours
but read-only, `chmod u+w` it. Or install somewhere else:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | COSWITCH_INSTALL_DIR="$HOME/bin" sh && exec $SHELL
```

## Who built it was not checked

The installer checked the download against the release's checksums. Checking who built it takes the [GitHub
CLI](https://cli.github.com), 2.62 or newer and signed in. (An older GitHub CLI refuses a good file.) To check
the program you have:

```sh
gh attestation verify ~/.local/bin/coswitch --repo loosilo/contextswitch
```

If it says `HTTP 404` or `no attestations found`, **don't use that file** and [report it
privately](../SECURITY.md). `HTTP 401: Bad credentials` is your own login: `gh auth login`.

## no context in the file

```text
coswitch: no context "bakry" in ~/.config/coswitch/config.yaml. Did you mean bakery?
```

The name isn't one you have. `coswitch list` shows them, and the start of a name is enough if only one begins
that way.

## is not a lane coswitch knows

```text
coswitch: ~/.config/coswitch/config.yaml:3: bakery: teraform is not a lane coswitch knows; did you mean terraform?
```

A line in your contexts file begins with a word coswitch doesn't know. (A **lane** is one part of a context: a
tool, your git identity, the variables.) The number after the file's name is the line. `coswitch edit` opens the
file. Mend it before anything else: until then you can't switch to any of your contexts.

If it's a tool of yours and not a slip, [add it](your-own-tools.md). If it's meant as a variable, write it in
capitals.

## The switch stops and names what is missing

Nothing has moved yet: a context switches whole or not at all. Look for your line:

- `folder ~/work/bakery is not a directory`\
  Make the folder, or change it with `coswitch edit bakery`.
- `versions.node: 22 is not installed`\
  coswitch picks from the versions you have and installs none. Install it the way you usually do, or write
  another one.
- `~/.aws/config has no profile`\
  `aws configure list-profiles` shows the ones you have.
- `no kube context`\
  `kubectl config get-contexts` shows the ones you have.
- `env.A uses ${env.NOPE}, which is not set`\
  A value in the context refers to a name that has none. Here that name is `NOPE`. Set it in the
  context, or mend the reference with `coswitch edit bakery`.
- `secrets.DB_PASS`, and that the keychain has no such item\
  `coswitch secret set DB_PASS -c bakery` stores the password again.

## asks why before switching

```text
shop-live asks why before switching (confirm: true).
Your reason is kept in `coswitch history`.
Reason (empty to cancel):
```

You're about to go to a context marked as production. Type a reason and press Enter, or press Enter alone to
stay where you are. The same question ending in `(production)` means that a tool you typed a value for, as in
`coswitch set terraform=live`, would go to production. [Be asked before production](production.md) has the
rest. In a script, give the reason on the line, with `--reason`.

## secrets need secret-tool

```text
coswitch: secrets need secret-tool and a running Secret Service (GNOME Keyring or KWallet); install libsecret-tools
```

On Linux, coswitch keeps passwords in your desktop's keyring and needs the program `secret-tool` to reach it. On
Debian and Ubuntu it's in the package `libsecret-tools`. A server usually has no keyring at all. Everything but
passwords works there, and a password can come [from a file only you can
read](scripts.md#a-server-without-a-keyring).

## A tool is not where you expected

`coswitch show` says what this terminal is on, and what's in the way. Look for its line here:

- `✗ GIT_AUTHOR_EMAIL was changed outside coswitch.` (or another variable)\
  Something set it after you switched. `coswitch use NAME` sets it again.
- `✗ GH_TOKEN can override github.` (or another variable)\
  Something set it after you switched, and the tool listens to it first. The line under it takes it out.
- `! Still set, not by coswitch:`\
  You typed the variable, or a startup file sets it, and another context has it while this one doesn't. `unset`
  it, or add it to this context with `coswitch edit NAME`.
- `gh 2.45.0 can mix up accounts` (or another version)\
  Your `gh` can act as whoever signed in last, whichever folder the context names. Get 2.75 or newer from
  [cli.github.com](https://cli.github.com): [the account `gh` uses](git.md#the-github-account-that-gh-uses).
- `docker has no context bakery`, `gcloud has no configuration bakery`, `is not there yet`\
  The switch is right; what it points at isn't on this machine. Make it with the tool itself, or fix the name
  with `coswitch edit`.
- `This terminal has no context.`\
  This terminal was never switched: each one is separate. `coswitch use NAME`.
- `changed here` or `taken from`\
  You [changed that one part](lanes.md) in this terminal. `coswitch reset` goes back to the context as saved.
- `context now says`, `keychain now has another` or `context no longer sets it`\
  The context changed after you switched, and this terminal kept what it had. The line under the list brings the
  change.
- The tool isn't listed\
  The context says nothing about that tool, so coswitch left it as it was. `coswitch edit NAME` adds it.

<a id="a-plugin-is-not-read"></a>

## not read

```text
not read: ~/.config/coswitch/plugins/fly.yaml: line 1: no plugin file has "set"
```

`coswitch plugin` and `coswitch doctor` say this of a file in your plugins folder. Only the contexts that use
that plugin stop working. Fix the line it names. In this example, line 1 begins with `set`, and the word is
`sets`. [Add a tool that isn't listed](your-own-tools.md#make-it-nicer-to-use) has all the words a file can use.

`a context has a meaning for folder already; rename the file` is about its name: that word is taken. Rename the
file, and the key in the contexts that used it.

## The connection to the server localhost:8080 was refused

```text
The connection to the server localhost:8080 was refused - did you specify the right host or port?
error: current-context is not set
```

kubectl has no cluster to ask. Run `coswitch show`:

- `kubernetes.context     none`\
  **The context asks for no cluster**, with `kubernetes: ""`, so that nothing reaches one from here. If that's
  what you want, nothing is broken.
- No `kubernetes.context` line\
  The context says nothing about kubectl, so it reads your own `~/.kube/config`, and that has no current
  context.

To use the cluster of another context, in this terminal only:

```sh
coswitch take kubectl bakery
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
coswitch use bakery
```

Or sign in by hand, with your session's name in place of `acme`:

```sh
aws sso login --sso-session acme
```

If you see `coswitch: aws sso login failed`, read the lines above it: they're the AWS CLI's reason.
`Could not connect to the endpoint URL` is your network, VPN or proxy. Your terminal wasn't changed, so fix that
and run the same command again.

## The wrong AWS account

`aws sts get-caller-identity` says which account you are. `coswitch show` says what this terminal should be on,
and what's in the way:

- `✗ AWS_ACCESS_KEY_ID can override aws.profile.` (or another variable)\
  Keys in this terminal beat your profile. Run what the `To fix:` line says.
- `✗ AWS_PROFILE was changed outside coswitch.`\
  Something set it after you switched. `coswitch use NAME` sets it back.
- `This terminal has no context.`\
  This terminal was never switched: each one is separate. `coswitch use NAME`. Without it, `aws` may say
  `Unable to locate credentials` or `You must specify a region`.
- No `✗`, but `aws.profile` is not the one you expected\
  The context names the wrong profile. `coswitch edit NAME`, fix `aws.profile`, then `coswitch use NAME`.

A command with its own `--profile` or `AWS_PROFILE=...` in front goes where that says.

## Next

None of these? [Ask us](https://github.com/loosilo/contextswitch/issues/new?template=question.yml), with what
you typed and what came back. Leave your passwords out.
