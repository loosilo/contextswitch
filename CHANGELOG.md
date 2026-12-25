# Changelog

Every release of coswitch, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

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
- `coswitch diff` shows what differs between two contexts.
- A git identity can have its own SSH key, `git.ssh_key`.
- [Docs](docs/README.md) and [examples](examples), each checked against the program.

### Changed

- **A context touches only what it names.** One that says nothing about kubectl now leaves kubectl as it
  was. To ask for no cluster at all, write `kubernetes: ""`.
- On Here, `l` switches any lane alone, in place of `a` and `k`, and the form can add every lane there is.
- Settings are shown in the order the context's file has them.
- `coswitch doctor` checks a tool only when something here uses it.
- With no context yet, `coswitch doctor` says how to make the first one. From the empty file `init`
  writes, `coswitch edit` opens an example made from what your machine has.
- Profiles that are only in `~/.aws/credentials` can be picked and switched to, like those in
  `~/.aws/config`.
- On a Mac, the installer tells bash users which login file has to load `~/.bashrc`.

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

[0.2.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.2.0
[0.1.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.1.0
