# Get started

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh
coswitch init
```

The installer puts `coswitch` in `~/.local/bin`, without sudo. If it prints a `PATH` line, add that to
`~/.zshrc` or `~/.bashrc` and open a new terminal before `coswitch init`.

`init` asks before it adds one line to your shell's startup file, then asks where to keep your contexts: enter keeps
`~/.config/coswitch`. Open a new terminal and type `coswitch`. `coswitch doctor` says what's missing if something is.

<details>
<summary>bash on a Mac</summary>

A new terminal on a Mac starts bash as a login shell, which doesn't read `~/.bashrc` by itself. Put this line
in the first of `~/.bash_profile`, `~/.bash_login` and `~/.profile` that you have, or in a new
`~/.bash_profile`:

```sh
[ -r ~/.bashrc ] && . ~/.bashrc
```

</details>

<details>
<summary>What the installer checks</summary>

It checks the download against the release's `checksums.txt`. With the [GitHub CLI](https://cli.github.com)
2.62 or newer, signed in, it also checks that this repository built the file, and says so when it can't.
`COSWITCH_INSTALL_DIR` puts the binary somewhere else.

</details>

## Your first two contexts

Run `coswitch`, press `+`, and fill in the form. Or open the file with `coswitch edit` and write them:

```yaml
contexts:
  shop:
    API_URL: http://localhost:4000
    git: ada@home.example

  client-a:
    API_URL: https://staging.client-a.test
    git: ada@client-a.example
```

## Switch

```sh
coswitch use shop
coswitch use client-a
```

```text
Switched to client-a
  API_URL  https://staging.client-a.test  was http://localhost:4000
  git      ada@client-a.example  was ada@home.example
```

Open a second terminal: nothing there has changed. That's the point.

## Come back

```sh
coswitch back    # to shop
coswitch off     # to how the terminal was before coswitch
```

## Next

- Add what your work needs: a [secret](secrets.md), a [Node version, a Terraform workspace](lanes.md), or
  [a tool of your own](your-own-tools.md).
- On AWS with SSO? [One command](aws.md) makes a context for every account.
- See [Everyday use](everyday.md) for the screen, the keys and your prompt.
- Something fails, or you want to update or remove it? [Look it up](troubleshooting.md).
