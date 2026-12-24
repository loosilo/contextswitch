# Security

## Report a vulnerability

Report it privately through
[GitHub's private vulnerability reporting](https://github.com/loosilo/contextswitch/security/advisories/new),
not in a public issue. Say which version you ran (`coswitch --version`), what an attacker could do, and
how to reproduce it.

Fixes go into the latest release only. Check that the problem is still there in it before reporting.

## What coswitch touches

The paths below are the defaults. `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `COSWITCH_CONFIG`,
`AWS_CONFIG_FILE` and `KUBECONFIG` move them.

coswitch reads:

- its config, `~/.config/coswitch/config.yaml`
- `~/.aws/config`, and the AWS CLI's SSO tokens in `~/.aws/sso/cache`
- your kubeconfig files: those in `KUBECONFIG`, or `~/.kube/config`
- the keychain items your config names, through `security` (macOS) or `secret-tool` (Linux)
- the `.env` file you give `coswitch secret import`

It runs the `aws` CLI, `kubectl`, and every plugin in `~/.config/coswitch/plugins/` or named
`coswitch-<name>` on your `PATH`. coswitch opens no network connection of its own; the AWS CLI and
kubectl do.

coswitch writes:

- its config, when you `edit`, `save`, use `secret set`, `secret import` or `secret rm`, change a
  context in the panel, or accept the contexts `discover` offers. `edit` works on a copy,
  `.edit-config.yaml` beside it, which stays there if the editor fails or the edit does not parse.
- one block of `~/.aws/config`, between `# BEGIN coswitch` and `# END coswitch`, and only on `discover`
  once you accept its plan. Before writing, it copies each file it changes (this one, the config and
  `eks.kubeconfig`) to a folder of `~/.local/state/coswitch/backups/`, which `discover --undo` puts back.
  While it lists clusters, the AWS CLI reads a copy of `~/.aws/config` with the profiles it would add,
  in `~/.local/state/coswitch/`, removed when it is done.
- `~/.config/coswitch/eks.kubeconfig`, on `discover`
- the directory `~/.aws/cli/cache`, created empty on `discover` if missing, for the AWS CLI's
  credential cache
- in `~/.local/state/coswitch/`: one kubeconfig per terminal, the history of switches, the backups,
  and empty markers for tips shown once
- keychain items, added by `secret set` and `secret import` and deleted by `secret rm`. Values reach
  the keychain on stdin, so they never show in the process list.

Every file it writes can be read by you alone (mode 600). The config, `~/.aws/config` and the
kubeconfigs are written to a temporary file and then renamed, so a failed write leaves the old file whole.

coswitch never writes:

- `~/.kube/config` or any other kubeconfig of yours
- your git config: the git identity is set with variables, in one terminal
- Docker's config: the Docker context is set with `DOCKER_CONTEXT`
- the value of a keychain secret to a file. The config names the keychain item, and history and output
  show `••••••` for values from the keychain and for settings named like a secret (`API_TOKEN`,
  `DB_PASSWORD`).

A value under `env:` is different: it is stored in the config as written, including one you change with
`coswitch set` and then `save`. Keep secrets under `secrets:` with `coswitch secret set` instead.
