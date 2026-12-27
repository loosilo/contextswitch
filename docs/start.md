# Get started

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh && exec "$SHELL"
```

The installer puts `coswitch` in `~/.local/bin`, without sudo, and asks two questions. Enter is yes to both:

```text
When a terminal is switched to client-a, show it in the prompt: [client-a] ~ %? [Y/n]

So that every new terminal has it, this goes at the end of ~/.zshrc:
  export PATH="$HOME/.local/bin:$PATH" # added by coswitch
  eval "$(COSWITCH_INIT=prompt coswitch init zsh)" # added by coswitch
Add it? [Y/n]
```

Nothing goes into a startup file that you haven't been shown. `exec "$SHELL"` starts your shell again in the
same window, so `coswitch` is there at once, and in every new one. Said no? `~/.local/bin/coswitch init`
asks again.

- With a prompt of your own, such as Starship, the first question isn't asked: see
  [In your prompt](everyday.md#in-your-prompt).
- On a Mac, bash also gets a line in `~/.bash_profile` (or the login file you have) that loads `~/.bashrc`.
- Where nobody can answer, such as a CI job, it asks nothing and changes no startup file.

Your contexts are in `~/.config/coswitch`. To keep them somewhere else, such as with your dotfiles:

```sh
coswitch init --contexts ~/dotfiles/coswitch
```

<details>
<summary>What the installer checks</summary>

It checks the download against the release's `checksums.txt`. With the [GitHub CLI](https://cli.github.com)
2.62 or newer, signed in, it also checks GitHub's attestation that this repository built the file, and
installs nothing if that fails. Otherwise it says `Who built it was not checked.`, and you can
[check it yourself](troubleshooting.md#who-built-it-was-not-checked). `COSWITCH_INSTALL_DIR` puts the binary
somewhere else.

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
