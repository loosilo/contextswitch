# Changelog

Every release of coswitch, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Changed

- With no context yet, `coswitch doctor` says how to make the first one. From the empty file `init`
  writes, `coswitch edit` opens an example made from your own AWS profile and kube context.
- Profiles that are only in `~/.aws/credentials` can be picked and switched to, like those in
  `~/.aws/config`.
- `coswitch doctor` speaks of AWS SSO only if your AWS config uses it, and a missing or old `aws`, or
  a `kubectl`, that nothing needs is no longer a problem.
- On a Mac, the installer tells bash users which login file has to load `~/.bashrc`.

## [0.1.0] - 2026-12-25

The first release, for macOS (Intel, Apple silicon) and Linux (x86-64, ARM64), in zsh and bash. Tested
with [Floci](https://github.com/floci-io/floci), a stand-in for AWS; this version has not been run
against real AWS.

### Added

- `coswitch` switches one terminal's AWS profile and Kubernetes context, together or one alone, and
  leaves your other terminals where they are.
- Here, the screen `coswitch` opens on its own, shows what the terminal points at, switches contexts
  and saves a mix of two as a new one.
- `discover` makes contexts from your AWS SSO accounts, roles and EKS clusters, after showing its plan.
- A context can also set a namespace, language versions, a virtualenv, a git identity, a Docker
  context, variables, keychain secrets and a folder, and ask why before you switch to it.

[0.1.0]: https://github.com/loosilo/contextswitch/releases/tag/v0.1.0
