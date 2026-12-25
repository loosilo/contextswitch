# Stuck, updating, removing

Search this page for the words on your screen. `coswitch doctor` checks your setup and prints a command
for most of what it finds.

- [command not found](#command-not-found)
- [shell function not loaded](#this-terminal-has-not-loaded-coswitchs-shell-function)
- [expired sign-in](#token-has-expired-and-refresh-failed)
- [kubectl asks localhost:8080](#the-connection-to-the-server-localhost8080-was-refused)
- [the installer refuses](#the-installer-says-nothing-installed-or-stops)
- [wrong account](#the-wrong-aws-account)
- [update](#update) · [remove](#remove)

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

If it isn't, [install it](../README.md#install). If it is, your shell isn't looking in that folder. Open
`~/.zshrc` (bash: `~/.bashrc`) and add this line **above** the one ending `# added by coswitch`, or at the
end if there's no such line:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Open a new terminal. The same fix applies if `coswitch` works when you type it but a new terminal opens with
`command not found`: your `PATH` is being set too late (Ubuntu does this over SSH).

If you installed with `COSWITCH_INSTALL_DIR`, write that folder's full path in place of all of
`~/.local/bin` or `$HOME/.local/bin`.

**bash on a Mac, and it still says so:** a new terminal there doesn't read `~/.bashrc`. Put this line in
the first of `~/.bash_profile`, `~/.bash_login` and `~/.profile` that you have, or in a new
`~/.bash_profile` if you have none:

```sh
[ -r ~/.bashrc ] && . ~/.bashrc
```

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
  Run `coswitch doctor`, run the command it prints under `function is not loaded`, then open a new terminal.

**In a script** you get the `already has coswitch's line` message however many terminals you open. A script
doesn't load the function, so use `run`:

```sh
coswitch run acme-dev -- aws sts get-caller-identity
```

## Token has expired and refresh failed

```text
Error when retrieving token from sso: Token has expired and refresh failed
Error loading SSO Token: Token for acme does not exist
!   SSO session acme: token expired 4h34m ago
```

The first two come from the AWS CLI (newer versions put `aws: [ERROR]:` in front), the third from
`coswitch doctor`. Switch to your context again, and coswitch signs you in first:

```sh
coswitch use acme-dev
```

Or sign in by hand, with your session's name in place of `acme`:

```sh
aws sso login --sso-session acme
```

If you see `coswitch: aws sso login failed`, read the lines above it: they're the AWS CLI's reason.
`Could not connect to the endpoint URL` is your network, VPN or proxy. Your terminal wasn't changed, so fix
that and run the same command again.

## The connection to the server localhost:8080 was refused

```text
The connection to the server localhost:8080 was refused - did you specify the right host or port?
error: current-context is not set
```

In a terminal coswitch has switched, this usually means **the context has no cluster**, and that's on
purpose: kubectl mustn't fall back to whatever `~/.kube/config` points at, which could be production.
`coswitch show` lists no `kubernetes.context` for this terminal.

If you didn't want a cluster, nothing is broken. If you did, borrow one from a context that has it, for
this terminal only:

```sh
coswitch take kubectl acme-dev
```

To give the context a cluster for good, run `coswitch edit`, copy the `kubernetes:` lines from a context
that has one, and `coswitch use` it again.

## The installer says nothing installed, or stops

- `coswitch: could not download`\
  The `curl:` line above says why. Check your network or proxy, then run the install command again.
- `coswitch: checksum verification failed`\
  The download was damaged. Run the install command again. If it keeps failing, [report it](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
- `coswitch: gh could not verify`, and the `Error:` line says `HTTP 404` or `no attestations found`\
  **Don't use that file.** [Report it privately](../SECURITY.md).
- `coswitch: gh could not verify`, and the `Error:` line says `unsupported tlog public key type`\
  Your GitHub CLI is too old to check the file. Upgrade it to 2.62 or newer and run the install command again.
- `coswitch: gh could not verify` and `HTTP 401: Bad credentials`\
  Your GitHub CLI login is stale. `gh auth status` shows which. Run `gh auth login`, or `unset GH_TOKEN` if the token comes from there, and install again. Without a login the file is only checked against the release's checksums.
- `coswitch: could not write to` or `could not create`\
  You can't write to that folder. `ls -ld ~ ~/.local ~/.local/bin` shows whose it is. Use the command below.
- `coswitch: COSWITCH_INSTALL_DIR must be an absolute path`\
  Use a full path, such as `"$HOME/bin"`.

If a folder is owned by `root`, take it back with `sudo chown "$(id -un)" ~/.local ~/.local/bin`. If it's
yours but read-only, `chmod u+w` it. Or install somewhere else:

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | COSWITCH_INSTALL_DIR="$HOME/bin" sh
```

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
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh
coswitch --version
```

It replaces the program and nothing else: your contexts, secrets and shell line stay. You don't need to run
`coswitch init` again. The installer may repeat its advice about the `PATH` line and, for bash on a Mac,
your login file: if you've added those lines once, skip both.

Version didn't change? Compare it with the [latest release](https://github.com/loosilo/contextswitch/releases/latest).
If there is a newer one, `coswitch doctor` shows which `coswitch binary on PATH` you're running. It should be
the file the installer said it installed to.

## Remove

Do these in order: the first steps need the program. In a terminal coswitch has switched, run
`coswitch off` first, or close it when you're done.

**1. Secrets**, if you used `coswitch secret`. They're in your keychain, and deleting them can't be undone.
`coswitch secret ls` shows them. To read one you still need:

```sh
security find-generic-password -s coswitch -a acme-dev/DB_PASSWORD -w   # macOS
secret-tool lookup service coswitch item acme-dev/DB_PASSWORD           # Linux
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

**2. The shell line.** Run this in zsh, in bash, or once in each if you set up both:

```sh
coswitch init --uninstall
```

It removes the line `init` added. If it says `hand-written line kept`, delete yours yourself. Also delete any
`coswitch completion` line you added, or new terminals will complain.

**3. AWS profiles**, if you ran `coswitch discover`. Open `~/.aws/config` and delete from `# BEGIN coswitch`
to `# END coswitch`, both lines included. Leave the rest: it's yours. Scripts that use one of the deleted
profile names will stop working.

**4. The program:**

```sh
rm ~/.local/bin/coswitch      # or in the folder you chose
```

**5. Its folders.** Look first, because some of this is your own work:

- `~/.config/coswitch/config.yaml`\
  **Yours:** your contexts. Keep a copy if you might come back. If `ls -l` shows it's a link, the file is in the folder you chose at `init`: deleting the link keeps it.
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

**What's left** is empty folders, and things that aren't coswitch's to delete: the `PATH` and `~/.bashrc` lines you added (other tools may need
them), any `COSWITCH_PROMPT` you put in your prompt (now empty), `~/.aws/cli` and `~/.aws/sso` (the AWS
CLI's sign-ins), and `~/coswitch-demo` if you tried the demo, which you can delete.
