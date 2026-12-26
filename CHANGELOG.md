# Changelog

Every release of coswitch, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Changed

- Installing is one line, `curl ... | sh && exec "$SHELL"`, and `coswitch` is there in that window and every
  new one. The installer asks two questions, Enter being yes: show a context's name in the prompt, and add
  the lines it shows, the `PATH` line among them. No editor opens and no second command is needed.
- [Reinstall an earlier release](docs/troubleshooting.md#go-back-to-an-earlier-version) by setting
  `COSWITCH_VERSION=0.2.1` on the install command.
- `coswitch init` writes the `PATH` line itself, and on a Mac the line that makes bash read `~/.bashrc`.
  `init --uninstall` removes every line it added.
- `init` no longer asks where to keep your contexts: `coswitch init --contexts FOLDER` chooses that. A folder
  you chose before stays.
- `coswitch init --prompt` shows the context's name in your prompt. A prompt of your own is left alone, and
  `coswitch doctor` says what would add the name to it. Run the install line again over an earlier set-up and
  it says how to have the name there, without asking.
- When the installer cannot check who built the download, it says so in one sentence and asks nothing of you.
  Without a terminal it asks nothing and changes no startup file.
- A secret can be used inside another value: `postgres://app:${DB_PASSWORD}@db.example/app` gets the password
  from the keychain, and the whole address is masked. Before, the password was left empty.
- A `${...}` that leads to nothing, or a keychain item that is gone, now stops the switch and names the
  setting, and `show` and `doctor` say it too. Before, it was filled in as nothing. Write `$${` for a
  literal `${`.
- `coswitch back` asks why before it brings back a context with `confirm: true`, a lane taken from one or a
  production value. An expiry that would have to ask turns coswitch off in that terminal instead.
- An expiry goes back past everything done on the expiring context, `set` and `take` included, in one step.
- A keychain variable now replaces a plain variable of the same name inherited from a parent context, with
  no `null` to write.
- A number on Here means the same context every time, whatever you switched to meanwhile and in every
  terminal. Before, the list put the context used last first, so every switch renumbered it. The context you
  are on has its number too.
- With more than five contexts, the first ones you switch to get the numbers, the most used first, and keep
  them. Tab, then a letter, reaches others you used lately.
- A number whose context you removed or renamed says whose it was the first time you press it, and switches on
  the second.
- `coswitch secret import .env -c client-a` makes the context if there is none of that name, and asks first
  when the name is nearly one you have.
- Import writes addresses and names as variables you can read when you switch. A value that may be a secret
  still goes to the keychain.
- An email address on its own, like `MAIL_FROM=shop@bakery.example`, is no longer treated as a secret, in the
  form and in import, unless its name sounds like one.
- Import names the lines that use another, like `${SURVEY_DATA}/survey.csv`, since it keeps them as written,
  with the `${env.SURVEY_DATA}` form coswitch fills in itself. It says how to keep a value that goes over
  several lines, which it does not read.
- Import only adds. Run again after the file changed, it no longer overwrites a value the context has; it
  names it, with the command that changes it.
- When there is no context of the name you typed, coswitch says how to make one, from a `.env` file too.
- One word with capitals, small letters and digits, like `Sunny-Day-2024`, now counts as a secret, in the
  form and in import.
- So does a value that holds a key, even one that looks like a folder: by its shape, like `sk-live-…`, or by
  a part that reads as random, like `/wJalrXUtnFEMI/K7MDENG/…`. Ordinary folders are still shown.
- `coswitch back` and `coswitch off` print the list `coswitch use` prints: a line for each thing by the name
  you gave it, what it is now and what it was, the folder among them. They no longer list the variables
  behind a line, such as `GIT_AUTHOR_EMAIL`; `coswitch show` does.

### Fixed

- Your own plugins named `node`, `python`, `go`, `variables` or `kubectl` work again with the same contexts.
  Existing built-in settings keep their meaning, and coswitch tells you when a plugin shares the name.
- The shell function still loads after you [go back to 0.2.1 or 0.2.0](docs/troubleshooting.md#go-back-to-an-earlier-version), even if you enabled the context name in your prompt.
- `coswitch` and `coswitch show` no longer put a ✓ beside a value your terminal does not have. When a
  context changes after you switched, because another terminal saved into it, you edited it or a password
  was stored again, they show what this terminal has, say what the context says now and give the command
  that brings it. Nothing switches by itself.
- `coswitch show` and `coswitch set` list a value changed by hand as your program gets it, as the `coswitch`
  screen does, instead of the context's value.
- An address with `${DB_PASSWORD}` in it, typed into the context form, is kept as that line and your program
  gets the password in it. Before, it was stored as a secret and the program got the `${DB_PASSWORD}` as
  text. If the password is not there yet, the form gives the command that stores it.
- Importing a `.env` file that holds no password no longer ends by saying that it holds every value in plain
  text.
- `coswitch back` and `coswitch off` take you back to the folder you were in, not only the settings, so
  your next commit no longer lands in the other project. If you have since gone somewhere else, you
  stay there and they say so. An expiry never moves you, and says when you are left in another folder.
- A `coswitch use` of the context you are already on is no longer a step for `coswitch back` when it
  changes and moves nothing, so one `back` returns you to the context before it. An expiry returns you
  there too, also after a `use` that only took you back to the context's folder.
- In the context form, what you type after a variable starts the next one, in the list of tools too, instead
  of going nowhere.
- Folders such as `~/data/estuary2026` or `~/Noor's shop` are no longer drawn as dots and asked about as
  secrets, and a variable you open again shows its value unless it may be a password.
- To change `MIN_COUNT` in the form, type `20` or `MIN_COUNT=20`. Both show and save `20`. If you type
  another variable's name, the form asks you to correct it.
- When you save a context from the form, each changed setting says what it was. Secret values stay hidden.
- Keeping a possible secret in the keychain takes Enter. To use plain text, press `n` and then confirm with `p`.
- A variable like `SURVEY_DATA: ~/data/estuary` now reaches your program as a full path under your home
  directory, with `use`, `run` and `take`.
- A comment after a value in a `.env` file is no longer imported as part of it.
- A value you `set` over a keychain secret now reaches your program, and so does a child context's plain
  value over its parent's secret. Before, both said they were set and the secret stayed. `save` does not
  write such a value to the file; it gives the command that keeps it in the keychain.
- Importing `DATABASE_URL=postgres://app:${DB_PASSWORD}@host/app` gives your program the password, where
  before it got the `${DB_PASSWORD}` as text. If the password is nowhere, import gives the command that
  stores it.
- `secret set`, `ls`, `rm` and `prune` fill in an item name like `${context}/db`, as a switch does. Before,
  `set` stored the value under the name as written, where nothing read it. `rm` keeps such an item while another
  context reads it.
- A broken reference in a lane you `take` is blamed on the context it comes from, not the one you are on.
- A second copy of coswitch on your `PATH`, such as `coswitch-old`, is no longer run as a plugin, which
  made every command slow.
- `export MIN_COUNT=20` and `MIN_COUNT = 20` typed over a value in the form save `20`, instead of turning to
  dots as a secret.
- A plugin script can call coswitch: `coswitch list` anywhere, and `show`, `list --json` and `run` in its `apply`
  and `choices`. Before, the two started each other without end. What cannot work there, such as switching the
  terminal, stops the switch with a message that names your plugin.
- A plugin that starts itself again and again is stopped, with everything it started, and coswitch names it. An
  older coswitch does that, when a script calls it or coswitch cannot tell that a file is one. A sandbox that
  hides which processes run prevents the stop.

## [0.2.1] - 2026-12-26

Secrets under more names are masked, and faults with `git.ssh_key` are mended.

### Security

- MySQL's `MYSQL_PWD` was printed as it is; it is now masked, as is any other name with `PWD` at the end of a
  word, except `PWD` and `OLDPWD`.
- These are masked too: names ending in `_AUTH`, `_PAT`, `_SAS` or `_AUTHKEY` (such as `TS_AUTHKEY`), names
  in capitals ending in `_KEY` (but not key files such as `VAULT_CLIENT_KEY`), names with `CONNECTION_STRING`
  in them, `DOCKER_AUTH_CONFIG`, `BW_SESSION` and `OP_SESSION`.

### Fixed

- With an `ssh_key`, an `Include` in your ssh config written with single quotes, a quote inside the path or a
  backslash is no longer lost, and one with `%` or `$` in its comment no longer keeps your other keys on
  offer. A line that cannot be followed is named when you switch.
- A wildcard in an `Include` no longer takes hidden files, such as `.DS_Store`, into the copy git reads,
  unless the pattern itself starts with a dot, as with `ssh`.
- With an `ssh_key`, an ssh config that includes itself more than once no longer hangs a switch: coswitch stops
  where `ssh` does, after 16 files inside one another, and says so. The
  [release notes](https://github.com/loosilo/contextswitch/releases/tag/v0.2.1) say how to clear the folders
  0.2.0 could leave behind.
- `GIT_ASKPASS` and `SSH_ASKPASS` are shown: they name a program, not a password.

## [0.2.0] - 2026-12-25

A context is whatever a piece of work needs, and every tool is a plugin.

### Added

- Any tool can be a lane of a context. `coswitch plugin new heroku --sets HEROKU_APP` is all it takes,
  and `heroku: acme-staging` in a context then switches it, checked, taken and put back like the rest.
  `coswitch plugin` lists every lane.
- Terraform and OpenTofu, gcloud, Azure, the GitHub CLI, Pulumi, Postgres and Claude Code are lanes
  already.
- One value needs one line: `docker: colima`, `node: "22"`, `git: ada@work.example`, and
  `API_URL: https://...` directly in a context.
- `lane` and `take` work with every lane, variables included: `coswitch take variables acme-staging`.
- `coswitch diff` shows what differs between two contexts, their folder, `confirm` and `expires` included.
- A plugin of yours comes before one coswitch brings with the same name. One whose file can't be read is told
  by `coswitch plugin` and `coswitch doctor`, and stops only the contexts that use it.
- A context can say `variables:` and `kubectl:`, the names coswitch itself uses for those lanes.
- `null` on a lane leaves out all that the parent context says about it: `git: null`.
- `lane`, `take` and `reset` complete lanes, and `lane` the values to pick from, on Tab.
- A git identity can have its own SSH key, `git.ssh_key`: git then offers that key and no other, whatever
  `~/.ssh/config` names.
- A switch to something that isn't on this machine says so: a Docker context, a gcloud configuration, a
  Postgres service, a tool's folder. `coswitch show`, `doctor` and the screen say it too. `check:` does it for
  a tool of yours.
- Variables a tool listens to before its lane, such as `GH_TOKEN`, `DOCKER_HOST` or `ANTHROPIC_API_KEY`, are
  put aside by the switch and come back with `coswitch off`. `unsets:` does it for a tool of yours.
- On the screen, a value no context has can be typed for one lane. Nothing is chosen there before you choose it.
- [Docs](docs/README.md) and [examples](examples), each checked against the program, with
  [a page](docs/troubleshooting.md) for when something fails and for updating or removing coswitch.

### Changed

- **A context touches only what it names.** One that says nothing about kubectl now leaves kubectl as it
  was. To ask for no cluster at all, write `kubernetes: ""`: it holds whatever namespace the context has.
- **A value given to `coswitch lane` is all the lane then has.** `coswitch lane git ada@work.example` no longer
  keeps the name and SSH key the context had, and says what it cleared.
- A lane taken from a context with `confirm: true` keeps its mark, and its question when saved, after one of
  its values is changed.
- `${context}` in a lane taken from another context is that context's name.
- A setting is masked when a variable it sets is named like a secret, whatever the setting is called.
- Run without the shell function, as in a script, `coswitch use` points to `coswitch run`.
- Here shows your contexts, each a number key away, from the first time you open it.
- On Here, `l` switches any lane alone, in place of `a` and `k`, and the form can add every lane there is.
- The form shows what you type and asks nothing when a value is plainly no secret: a web address, a word, a path.
  It hides and asks about the rest, and Tab keeps any value secret.
- A value counts as production when every context that uses it has `confirm: true`, or its name says so.
- `coswitch client-a`, with a context's name, says how to switch to it.
- Settings are shown in the order the context's file has them.
- `coswitch doctor` checks a tool only when something here uses it.
- With no context yet, `coswitch doctor` says how to make the first one. From the empty file `init`
  writes, `coswitch edit` opens an example made from what your machine has.
- Profiles that are only in `~/.aws/credentials` can be picked and switched to, like those in
  `~/.aws/config`.
- On a Mac, the installer tells bash users which login file has to load `~/.bashrc`.

### Fixed

- The installer no longer refuses a genuine release because the GitHub CLI is too old to check it. Below
  2.62 it says so, and checks the checksum only.
- `coswitch discover` reads the errors of newer AWS CLI versions. With 2.34.0 to 2.34.24 a role that
  may not list clusters was reported as a failure instead of skipped, later versions could show a
  detail such as `clusterName` as the reason, and a `cli_error_format` setting hid the error.

## [0.1.0] - 2026-12-25

The first release, for macOS (Intel, Apple silicon) and Linux (x86-64, ARM64), in zsh and bash.

### Added

- `coswitch` switches one terminal's AWS profile and Kubernetes context, together or one alone, and
  leaves your other terminals where they are.
- Here, the screen `coswitch` opens on its own, shows what the terminal points at, switches contexts
  and saves a mix of two as a new one.
- `discover` makes contexts from your AWS SSO accounts, roles and EKS clusters, after showing its plan.
- A context can also set a namespace, language versions, a virtualenv, a git identity, a Docker
  context, variables, keychain secrets and a folder, and ask why before you switch to it.

[0.2.1]: https://github.com/loosilo/contextswitch/releases/tag/v0.2.1
[0.2.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.2.0
[0.1.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.1.0
