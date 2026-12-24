#!/bin/sh
# 30 made-up accounts with 3 roles each, in the Floci on port 4587.
# Start a private emulator first, without a Docker socket:
# docker run -d --name coswitch-contexts-proof -p 4587:4566 -e FLOCI_SERVICES_UI_ENABLED=false -e FLOCI_SERVICES_SSOOIDC_LOCAL_PRINCIPAL_ID=11111111-2222-3333-4444-555555555555 floci/floci:2.5.0
# Then, from the repository:
# sh e2e/demo/contexts-seed.sh
# python3 e2e/demo/contexts.py /tmp/coswitch-contexts-proof
# Remove only this emulator after the recording:
# docker rm -f coswitch-contexts-proof
set -eu
# Container startup returns before Floci can accept requests.
deadline=$(($(date +%s) + 30))
until curl --connect-timeout 1 --max-time 2 -fsS http://localhost:4587/_floci/health >/dev/null 2>&1; do
 if [ "$(date +%s)" -ge "$deadline" ]; then
  echo 'Floci is not healthy at localhost:4587; start it with the command above' >&2
  exit 1
 fi
 sleep 1
done
export AWS_ENDPOINT_URL=http://localhost:4587 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test
export AWS_REGION=eu-west-1 AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null AWS_PAGER= AWS_MAX_ATTEMPTS=1
principal=11111111-2222-3333-4444-555555555555
a() { command aws "$@" --cli-connect-timeout 2 --cli-read-timeout 10 --output text; }
a organizations create-organization --feature-set ALL >/dev/null
instance=$(a sso-admin list-instances --query 'Instances[0].InstanceArn')
ps() { a sso-admin create-permission-set --instance-arn "$instance" --name "$1" --query PermissionSet.PermissionSetArn; }
admin=$(ps AdministratorAccess); dev=$(ps Developer); nonprod=$(ps NonProdAdmin); ro=$(ps ReadOnly)
account() {
	id=$(a organizations create-account --account-name "$1" --email "$1@example.com" --query CreateAccountStatus.AccountId)
	shift
	for p in "$@"; do
		a sso-admin create-account-assignment --instance-arn "$instance" --target-id "$id" --target-type AWS_ACCOUNT \
			--permission-set-arn "$p" --principal-type USER --principal-id $principal >/dev/null
	done
}
for svc in payments orders search identity ledger notifications catalog checkout; do
	account acme-$svc-dev "$dev" "$nonprod" "$ro"
	account acme-$svc-staging "$dev" "$nonprod" "$ro"
	account acme-$svc-production "$ro" "$admin" "$dev"
done
for shared in security log-archive network data-lake; do account acme-$shared "$ro" "$admin" "$dev"; done
account acme-sandbox "$admin" "$dev" "$ro"
account acme-tooling "$dev" "$ro" "$admin"
echo "seeded 30 accounts"
