# Security

contextswitch keeps what each piece of work needs under a name: addresses, passwords, a git email, tool
versions. Type `coswitch use bakery`, and one terminal has all of the bakery's. So it handles your passwords and
changes that terminal, and this page says how to report a hole in that, and
[which files it reads and writes](#what-coswitch-touches). Passwords stay in your system's keychain. If you're
new here, [start with a first switch](docs/start.md).

Four words come back below. A **context** is such a name with its settings. A **lane** is one part of it, such as
your git identity or one tool. **Here** is the screen that `coswitch` alone opens. And `coswitch discover` writes
contexts for you from the AWS accounts you can sign in to.

## Report a vulnerability

Report it privately through
[GitHub's private vulnerability reporting](https://github.com/loosilo/contextswitch/security/advisories/new),
not in a public issue. Say which version you ran (`coswitch --version`), what an attacker could do, and
how to reproduce it. Made-up values show a problem as well as real ones: leave your own passwords, tokens and
keys out, and if one has got out, revoke it.

Fixes go into the latest release only. Check that the problem is still there in it before reporting.

## What coswitch touches

The paths below are the defaults. `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `COSWITCH_CONFIG`,
`AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE` and `KUBECONFIG` move them.

coswitch reads:

- its config, `~/.config/coswitch/config.yaml`
- `~/.aws/config`, and the AWS CLI's SSO tokens in `~/.aws/sso/cache`
- `~/.aws/credentials`, for the names of the profiles in it; nothing else in that file is kept, shown or written
- your kubeconfig files: those in `KUBECONFIG`, or `~/.kube/config`
- the keychain items your config names, through `security` (macOS) or `secret-tool` (Linux); `secret prune`
  also lists the names of every item coswitch stored
- your shell's startup files (`~/.zshrc` or `~/.bashrc`, and bash's login file), on `init` and `doctor`, and when
  a command finds the shell function missing; `doctor` also reads `starship.toml` and `~/.p10k.zsh`, to see
  whether your prompt shows the context's name
- `~/.pg_service.conf`, for the names of the services in it, when it lists Postgres services to pick from
- the folders where pyenv, uv, mise, nvm, fnm, Go and Homebrew install versions
- `hosts.yml` in the folder of a context's `github` line, when `gh` is older than 2.75, only to see whether the
  folder keeps its own token; the token is not kept, shown or sent
- the `.env` file you give `coswitch secret import`
- while a plugin of yours runs, which processes run, and what those it started were started with, to stop one that
  starts itself again and again

It runs the `aws` CLI, `kubectl`, your editor on `edit`, the command you give `run`, and every plugin in
`~/.config/coswitch/plugins/` or named `coswitch-<name>` on your `PATH`, except a copy of coswitch. To
list the values you can pick from, on Here or on `set`, it runs `docker`, `terraform`, `gcloud`,
`pulumi` and `sed`, each for its own lane, and the command under `choices` in a plugin file of yours. For a
context with a `github` line it runs `gh --version`, pointed away from your `gh` settings. Completing with
Tab reads files and runs none of these, and no plugin.
coswitch opens no network connection of its own; the tools and plugins it runs may.

coswitch writes:

- its config, when you `edit`, `save`, use `secret set`, `secret import` or `secret rm`, create or edit
  a context in Here, or run `discover` and it writes its plan (see below). `edit` works on a copy,
  `.edit-*.yaml` beside it. A changed copy stays there if the editor fails, the edit does not parse or
  you leave without saving it. The next interactive edit offers to reopen or discard it. A reopened
  copy needs an explicit yes after the preview before it replaces the saved config. With `--dry-run`
  the copy goes in the system temporary directory.
- `~/.config/coswitch/plugins/<name>`, on `plugin new`: a file for you to edit, and never over one that is there
- on `init`, which the installer runs, and only once you agree to the lines it shows: the coswitch line and,
  where `PATH` lacks it, a `PATH` line in `~/.zshrc` or `~/.bashrc`, and on a Mac with bash a line in your
  login file that loads `~/.bashrc` (each file keeps its permissions). Also a note in
  `~/.local/state/coswitch/` so that `init --uninstall` can put the file back, an empty config file where
  there is none, and with `--contexts` the config file in the folder you name, with a link to it from
  `~/.config/coswitch/`
- one block of `~/.aws/config`, between `# BEGIN coswitch` and `# END coswitch`, and only on `discover`.
  `discover` writes its plan once you accept it, or without asking with `--yes`, `--json` or without a
  terminal, and never with `--dry-run`. Before writing, it copies each file it changes (this one, the
  config and `eks.kubeconfig`) to a folder of `~/.local/state/coswitch/backups/`, which `discover --undo`
  puts back. While it lists clusters, the AWS CLI reads a copy of `~/.aws/config` with the profiles it
  would add, in `~/.local/state/coswitch/`, removed when it is done.
- `~/.config/coswitch/eks.kubeconfig`, on `discover`
- the directory `~/.aws/cli/cache`, created empty on `discover` if missing, for the AWS CLI's
  credential cache
- in `~/.local/state/coswitch/`: one kubeconfig per terminal, the history of switches, the backups,
  empty markers for tips and warnings shown once, the version of the `gh` installed, and, on Here, which context
  each number key means
- keychain items, added by `secret set`, `secret import` and Here's form, and deleted by `secret rm`,
  `secret prune`, and when a change you saved or accepted leaves no context naming one. On macOS values
  reach `security` on stdin, and on Linux `secret-tool` too, so they never show in the process list.

Every file it creates can be read by you alone (mode 600). The config, `~/.aws/config` and the
kubeconfigs are written to a temporary file and then renamed, so a failed write leaves the old file whole.

coswitch never writes:

- `~/.kube/config` or any other kubeconfig of yours
- your git config: the git identity is set with variables, in one terminal
- Docker's config: the Docker context is set with `DOCKER_CONTEXT`
- the value of a keychain secret to a file: the config names the keychain item

History and output show `••••••` for values from the keychain, for settings named like a secret (`API_TOKEN`,
`DB_PASSWORD`) or that set a variable named like one, and for any setting that refers to one of these with `${...}`. Of those, a setting that is only a
reference, such as `${env.API_TOKEN}`, shows the reference when it can be filled in without the keychain; any
other is masked whole. An error from your own plugin or another program can repeat a value: coswitch masks it there too, and
the password of an address where it stands as a word of its own, but not one of one to three characters. A secret typed in a flag
is not masked: the error that refuses the flag can repeat it, and a `--reason` is kept as typed in
`COSWITCH_STATE` and `~/.local/state/coswitch/history.jsonl`, which `coswitch history` prints. In any other
value, the password, token or signature of an address is masked and the rest is shown
([what is hidden](docs/secrets.md#what-is-hidden) says what counts). The value is still plain text in the
config file, and in `history.jsonl` when you gave it to `set`, `use` or `take`;
`coswitch secret set DATABASE_URL` puts it in the keychain.

A value under `env:` is different: it is stored in the config as written, including one you change with
`coswitch set` and then `save`. Keep secrets under `secrets:` with `coswitch secret set` instead.

A terminal that coswitch has switched has a variable, `COSWITCH_STATE`, with what `back`, `reset` and `off`
need: the values you typed with `set` or `use`, also those of earlier switches, and the value each variable
had before coswitch changed it. It is encoded, not encrypted. Programs you start in that terminal can read it,
and so can find a secret there that the terminal no longer exports. `off` removes it, and `run` does not pass
it to its command.
