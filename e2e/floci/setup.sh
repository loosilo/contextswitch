#!/bin/sh
# Floci provisioning, invoked under the lock by start.sh.
set -eu
name=coswitch-floci
principal=11111111-2222-3333-4444-555555555555 # the user Floci's local sign-in signs in as

# docker and aws read and write under HOME, so they get an empty one.
empty=$(mktemp -d "${TMPDIR:-/tmp}/coswitch-home.XXXXXX")
trap 'rm -rf "$empty"' 0
export HOME="$empty" DOCKER_CONFIG="$empty/.docker"
unset DOCKER_CONTEXT AWS_PROFILE AWS_SESSION_TOKEN
if ! docker version >/dev/null; then
	echo "no Docker daemon at ${DOCKER_HOST:-/var/run/docker.sock}. If yours is elsewhere, name it and retry:
  export DOCKER_HOST=\$(docker context inspect --format '{{.Endpoints.docker.Host}}')" >&2
	exit 1
fi

stop() {
	ids=$(docker ps -aq --filter "name=^$name\$" --filter "name=^floci-aws-")
	[ -z "$ids" ] || docker rm -f $ids >/dev/null
	vols=$(docker volume ls -q --filter "name=^floci-aws-eks-")
	[ -z "$vols" ] || docker volume rm $vols >/dev/null
}
if [ "${1:-}" = stop ]; then stop; exit 0; fi
stop

docker run -d --name "$name" -p 4566:4566 -v /var/run/docker.sock:/var/run/docker.sock \
	-e FLOCI_SERVICES_UI_ENABLED=false -e FLOCI_SERVICES_SSOOIDC_LOCAL_PRINCIPAL_ID=$principal \
	floci/floci:2.5.0 >/dev/null
deadline=$(($(date +%s) + 30))
until curl -q --connect-timeout 1 --max-time 2 -sf localhost:4566/_floci/health >/dev/null; do
	if [ "$(date +%s)" -ge "$deadline" ]; then
		echo "Floci is not healthy at localhost:4566 after 30s; check docker logs $name" >&2
		exit 1
	fi
	sleep 1
done

export AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test
export AWS_REGION=eu-west-1 AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null AWS_PAGER= AWS_MAX_ATTEMPTS=1
aws() { command aws "$@" --cli-connect-timeout 2 --cli-read-timeout 5 --output text; }

aws organizations create-organization --feature-set ALL >/dev/null
instance=$(aws sso-admin list-instances --query 'Instances[0].InstanceArn')
admin=$(aws sso-admin create-permission-set --instance-arn "$instance" --name AdministratorAccess --query PermissionSet.PermissionSetArn)
readonly=$(aws sso-admin create-permission-set --instance-arn "$instance" --name ReadOnly --query PermissionSet.PermissionSetArn)

account() { # name, roles...
	id=$(aws organizations create-account --account-name "$1" --email "$1@example.com" --query CreateAccountStatus.AccountId)
	shift
	for ps in "$@"; do
		aws sso-admin create-account-assignment --instance-arn "$instance" --target-id "$id" --target-type AWS_ACCOUNT \
			--permission-set-arn "$ps" --principal-type USER --principal-id $principal >/dev/null
	done
	echo "$id"
}
cluster() { # account id, name
	AWS_ACCESS_KEY_ID=$1 command aws --cli-connect-timeout 2 --cli-read-timeout 5 iam create-role --role-name eks-cluster --output text --query Role.Arn \
		--assume-role-policy-document '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"eks.amazonaws.com"},"Action":"sts:AssumeRole"}]}' >/dev/null
	subnet=$(AWS_ACCESS_KEY_ID=$1 aws ec2 describe-subnets --query 'Subnets[0].SubnetId')
	AWS_ACCESS_KEY_ID=$1 command aws --cli-connect-timeout 2 --cli-read-timeout 30 eks create-cluster --name "$2" --role-arn "arn:aws:iam::$1:role/eks-cluster" \
		--resources-vpc-config "subnetIds=$subnet" >/dev/null
}

dev=$(account acme-dev "$admin" "$readonly")
staging=$(account acme-staging "$admin")
prod=$(account acme-prod "$admin" "$readonly")
cluster "$dev" api
cluster "$prod" api
# Floci marks a cluster ACTIVE once its k3s server answers and has deployed its add-ons. Two of
# them starting at once on Docker's VM take 25 s when it is idle and over 50 s when its CPUs are
# busy (two cores, 18 Nov), so one deadline covers both, with room to spare.
wait=180
deadline=$(($(date +%s) + wait))
for id in $dev $prod; do
	while :; do
		status=$(AWS_ACCESS_KEY_ID=$id aws eks describe-cluster --name api --query cluster.status || true)
		[ "$status" = ACTIVE ] && break
		if [ "$(date +%s)" -ge "$deadline" ]; then
			echo "Floci EKS cluster api in account $id is ${status:-unreadable}, not ACTIVE, ${wait}s after it was created; its k3s server last said:" >&2
			docker logs --tail 5 "floci-aws-eks-eu-west-1.$id.api" >&2 2>&1 || true
			exit 1
		fi
		sleep 1
	done
done
echo "acme-dev=$dev acme-staging=$staging acme-prod=$prod"
