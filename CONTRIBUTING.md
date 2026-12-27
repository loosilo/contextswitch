# Contributing

contextswitch is a command, `coswitch`, for people who work on more than one thing in a terminal. It keeps what
each one needs, such as addresses, passwords, a git email and tool versions, under a name. Type `coswitch use`
and the name, and one terminal has it all, while the others stay as they were.
[Make your first switch](docs/start.md) shows it. This page is for changing the tool itself. The quickest way to
help is to [add a tool](#adding-a-tool) it doesn't know, which is mostly one small file.

Found a bug? [Open a bug report](https://github.com/loosilo/contextswitch/issues/new?template=bug_report.yml).
Have a question? [Ask it](https://github.com/loosilo/contextswitch/issues/new?template=question.yml).
A security vulnerability goes to a private report, as [SECURITY.md](SECURITY.md) describes.

## Where things are

| Path | What it is |
| --- | --- |
| `internal/plugins/tools/` | The tools coswitch knows, one small YAML file each. **To add one, add a file here**: what it is, and which variable it reads |
| `internal/plugins/` | The plugins that need code, one file each (`git`, `docker` and the variables in `simple.go`, `versions.go`, `aws.go`, `kubernetes.go`), behind the `Plugin` interface in `plugin.go`. `tool.go` reads the YAML ones, `external.go` runs yours, and `call.go` keeps one that calls coswitch from going on without end |
| `internal/cli/` | The commands: `switch.go` (use, set, reset, save, back, off), `lanes.go` (lane, take), `show.go` (show, list), `diff.go`, `plugin.go`, `history.go`, `run.go`, `edit.go`, `secret.go`, `init.go`, `doctor.go`, `discover.go` (with `discover_contexts.go`, `discover_plan.go` and `undo.go`). `parts.go` is how all of them see a plugin; `part_aws.go` and `part_kubernetes.go` are what only those two know. `here.go` feeds Here, the screen, and `here_edit.go` its form. `plan.go` turns a context into changes, `transition.go` moves the terminal there, `folder.go` says which folder it goes to, `terminal_files.go` writes and removes the terminal's files, `print.go` prints them, and `undone.go` makes the list `back` and `off` end in |
| `internal/config/` | Reads and edits `config.yaml`, and fills in `${...}` |
| `internal/terminal/` | A terminal's state (kept in its own `COSWITCH_STATE` variable), the lane rules (`lanes.go`), the shell function and the shell startup files (`shell_setup.go`) |
| `internal/aws/`, `internal/kube/` | The AWS CLI's files and SSO discovery; kubeconfig files |
| `internal/process/` | Finds what a process has started, and ends it all |
| `internal/secret/` | The macOS Keychain and Secret Service |
| `docs/`, `examples/` | What people read. `TestDocsAreTrue` runs over them and the README: every context has to load, and every command and link has to exist. The comments above an example, `<!-- run -->` and `<!-- setup -->`, say that what it shows came from a run, and from what state |
| `internal/ui/` | Here (`here.go`, `here_lane.go`), its form for a context (`edit.go`) and the list you pick from (`pick.go`) |

A plugin never changes anything itself. `Apply` says which variables, `PATH` entries and files a terminal
needs; the caller writes them, so `coswitch show` can print the same changes without making them.

### Adding a tool

Most tools read a variable, so most need no Go. `internal/plugins/tools/postgres.yaml` is the whole of
the Postgres plugin:

```yaml
about: The database psql and other Postgres tools connect to
sets: PGSERVICE
help: "a service of ~/.pg_service.conf: its host, database and user"
example: acme-dev
choices: "sed -n 's/^\\[\\(.*\\)\\]$/\\1/p' ~/.pg_service.conf 2>/dev/null"
```

Link the tool's own documentation of the variable in your pull request: a variable no document names is
not added.

## Testing

```sh
go test ./...                   # unit tests, and the end-to-end tests that need no AWS
e2e/floci/start.sh              # then go test ./e2e/ runs the end-to-end tests
e2e/floci/start.sh stop
```

The end-to-end tests run coswitch in real zsh and bash, with the real `aws` CLI and `kubectl`, against
[Floci](https://github.com/floci-io/floci), a local AWS emulator. `start.sh` gives it an organization with
IAM Identity Center and two EKS clusters, which are real k3s servers in Docker. They need Docker, the AWS
CLI v2 and kubectl (set `$KUBECTL` if it is not on your `PATH`). `start.sh` does not read your Docker
settings: if your daemon is not at `/var/run/docker.sock`, set `$DOCKER_HOST`. Without Floci running, the
ones that need AWS are skipped. Each test is a short script in `e2e/testdata/`; its README says how to write one.

The tests read nothing under your HOME, your Go caches included, so their builds of coswitch start from
nothing and download the modules each time. To reuse your caches:

```sh
export GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)"
```

To run all of them and trust a pass, set `COSWITCH_REQUIRE_FLOCI=1`: the run then fails, instead of skipping,
when Floci, `aws` or `kubectl` is missing. Pass `-count=1`, because `sandbox.sh` builds coswitch itself and Go's
test cache cannot see a change to the source. On a Mac with Rancher Desktop, `kubectl` is a wrapper that
downloads a kubectl into the sandbox's home on every run; point `$KUBECTL` at a binary instead, such as
`~/.kuberlr/*/kubectl*`.

```sh
KUBECTL=~/.kuberlr/darwin-amd64/kubectl1.37.2 COSWITCH_REQUIRE_FLOCI=1 go test -count=1 -v ./e2e/
```

Floci is one container set on fixed ports (4566, 6500, 6501). Each end-to-end suite and
`start.sh` (including `stop`) takes a machine-wide lock shared by all worktrees for this user.
If another run holds it, the command exits without changing Floci and names the holder's PID and
working directory. Retry after that run ends. The lock is released when the process exits, including
on failure; the lock file in `/tmp` stays in place and must not be removed.

To try coswitch by hand in the same made-up world:

```sh
e2e/sandbox.sh /tmp/cs && . /tmp/cs/env.sh && zsh -i
```

It has a `HOME` of its own and a throwaway keychain, so nothing of yours is read or changed.
`e2e/demo/` holds the scripts that record the README's demo and draw its banner, and `e2e/render` turns a recording into the screens a
terminal showed.

## Pull requests

Open them against `next`. Pull requests there run the Linux checks, except those that change only pictures
and notes such as this one. `next` is merged into `main`, with macOS checked too, before each release.

Say what was wrong or missing and what changed, in a few sentences. Run `go vet ./...`, `gofmt -l .` and
the tests first.
