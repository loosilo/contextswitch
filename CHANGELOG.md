# Changelog

contextswitch keeps what each piece of work needs under a name: addresses, passwords, a git email, tool versions.
Type `coswitch use bakery`, and one terminal has all of the bakery's; `coswitch back` returns.
[Make your first switch](docs/start.md) installs it, and [updating](docs/update-remove.md#update) is the same line
again.

Here is every release, newest first. A **context** is such a name with its settings, a **lane** is one part of it
(your git identity, one tool), and **Here** is the screen that `coswitch` alone opens. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- An address with a password from the keychain in it, as `postgres://app:${DB_PASS}@db.bakery.test`, now
  shows everything but the password, so you can see which database a terminal is on. Before, all of it was
  dots. [What shows as dots](docs/secrets.md#what-is-hidden) says when it still is.
- A switch that replaces a value you had set before your first switch now says what it was, with anything
  secret as dots.
- A password that is missing names the command that stores it.
- Run `coswitch new` in a work folder to name a context and switch to it. It offers the git address used
  there and the variables in its `.env`, with possible secrets going to the keychain. Run `coswitch folder`
  to give a context its folder. A `PATH` in `.env` is taken only with `$PATH` in it, so the terminal keeps
  its programs, and not when part of it reads like a secret.
- Tab completes in zsh and bash with nothing to set up: commands, your context names wherever one goes, and
  what `lane` and `set` take, the names of your variables too. It comes with the line `coswitch init` added, so
  after updating you only open a new terminal. It also works in a zsh that never runs `compinit`, and in the
  bash of a Mac. A completion you set up yourself stays, and `COSWITCH_TAB=off` turns this one off.
- `coswitch hold on` can catch a commit, deploy or script about to use another project's settings. It shows
  the values before the command runs and lets you switch and run it with one key. If git is too slow to
  answer, the commit runs and a line says it was not checked. Hold starts off. See
  [Before a commit goes out with the wrong email](docs/everyday.md#hold).
- `use` and `back` end with a `!` line for a variable that is still set from outside coswitch, when another
  context sets it and the one you're on doesn't. `coswitch show` lists them too. Nothing is unset, and a
  secret shows as dots.
- When they leave the terminal in another context's folder, the `!` line says whose it is, in place of the
  `folder stays …` line.
- In the list a switch prints, a hidden value says `new`, `changed` or `same`. A value too long for its
  line is now cut in its middle, so that its end still shows. Where the old value is shown with the new one,
  what is cut is what the two share, so that the part where they differ can be read in both.

### Changed

- Tab starts no program. It no longer runs your plugins, or `docker`, `terraform`, `gcloud`, `pulumi` or
  `kubectl`, to list values; it offers what your contexts and your files hold. `coswitch set KEY` still
  lists them all.

### Fixed

- `coswitch edit` asks again when it cannot read the answer to the save question. The next interactive
  edit offers to reopen or discard a kept copy. Reopening shows a preview before saving, and saving
  reports any context with a missing folder.
- `coswitch run` names the working folder on stderr when the requested context has a folder and the
  current folder belongs to another context.
- With `gh` older than 2.75, a context's `github` folder does not choose the account by itself: `gh` can go on
  as whoever signed in last. coswitch now says so at your first switch to such a context, and keeps saying it in
  `show` (under `cautions` with `--json`), on Here and in `doctor`, where the line also loses its check. Update
  `gh` from [cli.github.com](https://cli.github.com): the one that Debian 13 and Ubuntu 24.04 and 26.04 ship is
  older.
  [The account `gh` uses](docs/git.md#the-github-account-that-gh-uses) says more.
- `coswitch set terraform=live` asks why before it goes to production, as `coswitch lane terraform live`
  always has, and so do `use` and `run` for a value typed beside the context's name. A script that types such
  a value now needs `--reason`. Several values in one command are asked for once, before anything moves.
  Variables, namespaces and regions don't ask why.
- A reason in `coswitch history` stands on the line of the move you gave it for. Later `lane` and `take`
  lines no longer repeat it.
- `coswitch history` also lists what you switched with `set`, such as a workspace or a namespace. A `set` of
  variables alone is listed only when you give it a `--reason`.
- A startup file with `set -u`, or in Bash `set -e`, no longer closes the shell once coswitch is set up in it.
- Closing the terminal during installation could leave the downloaded files behind; it no longer does.
- On a Mac with no `$SHELL`, the install line finishes successfully and prints how to set up zsh.

## [0.3.1] - 2026-12-27

A password that coswitch recognises inside an address now shows as dots. It can miss one. The
[release notes](https://github.com/loosilo/contextswitch/releases/tag/v0.3.1) say what to do if one was seen.

### Security

- A password that coswitch recognises in an address such as `DATABASE_URL` shows as `••••••`, and so do
  signatures and tokens in the query, the password in `BUNDLE_<HOST>`, and a token before the `@`, unless it
  could be a plain user name. The rest of the address is still shown, and programs get the value unchanged. Up
  to 0.3.0 all of it was printed, unless it came from the keychain. A variable named like a secret, such as `AUTH_TOKEN_URL`, is dots only, as before.
- While you type an address at a prompt, its password is hidden too. Digits at its start show for as long as they
  could be a port.
- It goes by how the address is written. A `/`, `?` or `#` in a password, not written as `%2F`, `%3F` or `%23`,
  can leave part or all of it shown. [The limits](docs/secrets.md#which-part-of-an-address-is-hidden).

### Changed

- `coswitch show --json`, `list --json` and `history --json` have the same dots. A script that needs the value
  gets it with `coswitch run NAME -- ./script.sh`.
- The docs are rewritten, with a page for each thing to do, and say that the `github` setting needs `gh` 2.75 or newer.

## [0.3.0] - 2026-12-27

A `.env` file becomes a context with one command, going back takes you back to the folder too, and nothing
that is missing is hidden any more. The [release notes](https://github.com/loosilo/contextswitch/releases/tag/v0.3.0)
say what behaves differently if you used 0.2.1.

### Added

- `coswitch secret import .env -c client-a` makes the context if there is none of that name, and asks first
  when the name is nearly one you have. Addresses and names are written as variables you can read; a value
  that may be a secret goes to the keychain.
- A secret can be used inside another value: `postgres://app:${DB_PASSWORD}@db.example/app` gets the password
  from the keychain, and the whole address is masked. The form and `.env` import keep such a line too, and
  give the command that stores the password if it is not there yet.
- The installer and `coswitch init --prompt` show the context's name in your prompt. A prompt of your own is
  left alone, and `coswitch doctor` says what would add the name to it.
- A variable like `SURVEY_DATA: ~/data/estuary` reaches your program as a full path under your home directory.
- When a context changes after you switched, because another terminal saved into it, you edited it or a password
  was stored again, `coswitch` and `coswitch show` say what this terminal has, what the context says now, and the
  command that brings it. Nothing switches by itself.
- A plugin script can call coswitch: `coswitch list` anywhere, and `show`, `list --json` and `run` in its `apply`
  and `choices`. What cannot work there, such as switching the terminal, stops the switch with a message that
  names your plugin.
- `coswitch init --contexts FOLDER` chooses where your contexts are kept.
- When there is no context of the name you typed, coswitch says how to make one, from a `.env` file too.

### Changed

- **A `${...}` that leads to nothing stops the switch** and names the setting; `coswitch run`, `show` and `doctor`
  say it too. Before, it was filled in as nothing. Write `$${` for a literal `${`.
- **`~` at the start of a variable is your home directory.** For a folder on another machine, write the path
  without it.
- **`coswitch back` asks why** before it brings back a context with `confirm: true`, a lane taken from one or a
  production value; `--reason` answers in a script. An expiry that would have to ask turns coswitch off in that
  terminal instead.
- **Import only adds.** Run again after the file changed, it names a value the context has and the command that
  changes it, and no longer overwrites it.
- **A context's own value wins over its parent's secret** of the same name, and a secret over its parent's plain
  value, with no `null` to write.
- `${secrets.NAME}` gives the secret. Before, it gave the name of its keychain item.
- Installing is one line, and `coswitch` is there in that window and every new one. The installer asks two
  questions, Enter being yes, and shows the lines before it adds them. Without a terminal it asks nothing and
  changes no startup file.
- `COSWITCH_VERSION=0.2.1` on the install line [brings back an earlier release](docs/troubleshooting.md#go-back-to-an-earlier-version).
  The lines coswitch adds to your startup file work with 0.2.0 and 0.2.1 too.
- `coswitch init` writes the `PATH` line itself, and on a Mac the line that makes bash read `~/.bashrc`.
  `init --uninstall` removes every line it added. `init` no longer asks where to keep your contexts; a folder
  you chose before stays.
- A number on Here means the same context every time and in every terminal. With more than five contexts, the
  first ones you switch to get the numbers and keep them; Tab, then a letter, reaches others. A number whose
  context you removed says whose it was before it switches.
- `coswitch back` and `coswitch off` print the list `coswitch use` prints: a line for each thing by the name you
  gave it, what it is now and what it was. `coswitch show` lists the variables behind a line.
- An expiry goes back past everything done on the expiring context, `set` and `take` included, in one step.
- An email address on its own, like `MAIL_FROM=shop@bakery.example`, is no longer treated as a secret unless its
  name sounds like one. One word with capitals, small letters and digits, like `Sunny-Day-2024`, is, and so is a
  value that holds a key, even one that looks like a folder.

### Fixed

- coswitch no longer starts itself without end. This happened with a second copy of it on your `PATH`, such as
  `coswitch-old`, and with a plugin script that called coswitch. A copy is no longer taken for a plugin.
- A plugin that starts itself again and again is stopped, with what it started, and named. This happened when a
  plugin script called an older coswitch. A sandbox that hides which processes run prevents the stop.
- Your own plugins named `node`, `python`, `go`, `variables` or `kubectl` work again with the contexts you wrote
  for them. A setting coswitch had under that name keeps its meaning, and coswitch says when a plugin shares it.
- `coswitch back` and `coswitch off` take you back to the folder you were in, so your next commit no longer lands
  in the other project. If you have since gone somewhere else, you stay there and they say so.
- `coswitch` and `coswitch show` no longer put a ✓ beside a value your terminal does not have.
- A value you `set` over a keychain secret reaches your program. Before, `set` said so and the secret stayed.
  `save` does not write such a value to the file; it gives the command that keeps it in the keychain.
- A `coswitch use` of the context you are already on is no longer a step for `coswitch back` when it changes
  nothing.
- In the form, what you type after a variable starts the next one instead of going nowhere; folders are no
  longer drawn as dots; `20`, `MIN_COUNT=20` and `export MIN_COUNT=20` all save `20`; and each changed setting
  says what it was.
- `secret set`, `ls`, `rm` and `prune` fill in an item name like `${context}/db`, as a switch does. `rm` keeps such
  an item while another context reads it.
- A broken reference in a lane you `take` is blamed on the context it comes from.
- Import leaves out a comment after a value, says how to keep a value that goes over several lines, and says that
  a file holds passwords only when it does.

### Security

- In the form, a password under an ordinary name was drawn as you typed it. It now shows as dots.
- In the form, one stray `n` kept a password as plain text in your contexts file. Plain text now takes `n` and then
  `p`. If you added secrets in the form, look through your contexts with `coswitch edit`.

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

[0.3.1]: https://github.com/loosilo/contextswitch/releases/tag/v0.3.1
[0.3.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.3.0
[0.2.1]: https://github.com/loosilo/contextswitch/releases/tag/v0.2.1
[0.2.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.2.0
[0.1.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.1.0
