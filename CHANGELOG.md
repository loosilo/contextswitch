# Changelog

Every release of coswitch, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [0.1.0] - Unreleased

The first release: binaries for macOS (Intel, Apple silicon) and Linux (x86-64, ARM64), for zsh and
bash. Discovery has been tested against [Floci](https://github.com/floci-io/floci), a local AWS
emulator; a test on a real AWS organization is pending.

### Added

- `coswitch use NAME` switches this terminal to a context and prints one line per changed variable,
  with the setting behind it. Other terminals keep what they had, and nothing happens on `cd`.
- `set`, `reset`, `back` and `off` change, undo or drop what coswitch changed in this terminal. `save`
  keeps this terminal's changes in its context.
- `run NAME -- COMMAND` runs one command in a context without switching the terminal.
- `show`, `list` and `history` preview a switch, list contexts and show past switches with their reasons.
- Plugins for `aws`, `kubernetes`, `versions` (pyenv, uv, mise, nvm, fnm, Homebrew), `venv`, `git`,
  `docker`, `env` and `secrets`, and your own plugins as executables.
- `discover` asks which SSO sessions to read (remembered as `discover.sessions`, or `--session`),
  then imports every offered account and role pair with one plan and one yes. Hand-made profiles
  are reused, production contexts get confirmation, and names you have stay. Later runs add new
  pairs; deleted contexts stay absent through `discover.offered`. Gone roles are removed only
  after an accepted plan; unattended runs keep them. `--dry-run` writes nothing, and `--undo`
  restores the files from before the last discover. Each cluster signs in with read-only roles
  first, in name order.
- Each terminal gets its own kubeconfig. `~/.kube/config` is never written.
- `secret set`, `import`, `ls` and `rm` keep values in the macOS Keychain or the Linux Secret Service.
- `confirm: true` asks why before a switch and keeps the reason in `history`. `expires: 1h` switches the
  terminal back at the next prompt after an hour.
- `edit` opens the config from a commented template and refuses an edit that does not parse.
- Release binaries carry GitHub build attestations. `install.sh` verifies them when `gh` is installed and
  signed in, and otherwise says that it checked only `checksums.txt` and prints the command to verify the build.
- `coswitch` alone opens a panel to browse, edit and switch contexts.
- `init zsh|bash` prints the shell function, and `completion` prints shell completions.

[0.1.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.1.0
