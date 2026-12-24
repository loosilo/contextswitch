#!/bin/sh
# Usage, from the repository's root: e2e/gobuild.sh OUTPUT PACKAGE
#
# go build for the tests, using nothing under your HOME: neither your Go settings (go env -w) nor your
# git settings are read. $GOCACHE and $GOMODCACHE name caches to reuse. Without them a build starts
# from nothing and downloads the modules, into a folder it removes afterwards.
set -eu
empty=$(mktemp -d "${TMPDIR:-/tmp}/coswitch-home.XXXXXX")
trap 'rm -rf "$empty"' 0
export GOCACHE="${GOCACHE:-$empty/build}" GOMODCACHE="${GOMODCACHE:-$empty/mod}"
# -modcacherw, so the folder can be removed. No VCS stamp: it would run git on the checkout.
HOME=$empty GOPATH=$empty/go XDG_CONFIG_HOME='' GOENV=off go build -modcacherw -buildvcs=false -o "$@"
