#!/bin/sh
# Starts Floci (https://github.com/floci-io/floci), a local AWS emulator, and gives it an AWS
# organization signed in through IAM Identity Center: three accounts, two permission sets, one user,
# and an EKS cluster in two of the accounts. Each cluster is a real k3s server in Docker, so kubectl
# and `aws eks get-token` run for real. Needs Docker, at $DOCKER_HOST or else /var/run/docker.sock:
# your Docker settings are not read.
#
#   e2e/floci/start.sh            then point the AWS CLI at it: AWS_ENDPOINT_URL=http://localhost:4566
#   e2e/floci/start.sh stop       removes the containers it started
set -eu
cd "$(dirname "$0")/../.."
builddir=$(mktemp -d "${TMPDIR:-/tmp}/coswitch-floci.XXXXXX")
trap 'rm -f "$builddir/floci"; rmdir "$builddir"' 0
e2e/gobuild.sh "$builddir/floci" ./e2e/floci
"$builddir/floci" "$@"
