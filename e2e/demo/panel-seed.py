"""Seed a fresh Floci with 30 made-up accounts and a sandbox HOME.
PANEL_FLOCI_PORT selects the local port (default 4577).

python3 e2e/demo/panel-seed.py DIR. Requires the real AWS CLI and a fresh local emulator.
Build DIR/coswitch before running panel.py. No real AWS account is used.
"""
import subprocess, os, json, pathlib, sys, shlex
port=int(os.environ.get("PANEL_FLOCI_PORT","4577"))
root = pathlib.Path(sys.argv[1]).resolve()
home = root / 'home'
(home / '.config/coswitch').mkdir(parents=True, exist_ok=True)
(home / '.aws').mkdir(exist_ok=True)
contexts = {}
for service in ['payments', 'ledger', 'identity', 'analytics', 'data-platform', 'search', 'shipping', 'catalog', 'warehouse', 'support']:
    for stage in ['dev', 'staging', 'production']:
        name = service + '-' + stage
        role = 'ReadOnly' if stage == 'production' else 'Developer'
        key = 'support-platform-with-a-very-long-context-name-for-this-terminal-dev' if name == 'support-dev' else name
        contexts[key] = {'description': {'ledger-dev':'billing events', 'payments-staging':'checkout and refunds'}.get(name,''), 'aws': {'profile': name + '/' + role, 'region': 'eu-west-1'}, 'env': {'API_URL': 'https://' + name + '.example'}, 'confirm': stage == 'production'}
(home / '.config/coswitch/config.yaml').write_text(json.dumps({'contexts': contexts}))
(home / '.zshrc').write_text('eval "$(' + shlex.quote(str(root / 'coswitch')) + ' init zsh)"\nunsetopt PROMPT_SP\nPROMPT="PANEL%% "\n')
(root / 'approve-sso').write_text('#!/bin/sh\nurl=$(printf \'%s\' "$1" | sed \'s/:4566/:4577/\')\ncurl --connect-timeout 1 --max-time 5 -fsS "$url" >/dev/null || echo \'sandbox SSO approval failed\' >&2\nexit 0\n')
(root / 'approve-sso').chmod(448)
(root / 'approve-sso').write_text((root / 'approve-sso').read_text().replace(':4577', ':'+str(port)))
env = dict(os.environ, AWS_ENDPOINT_URL=f'http://localhost:{port}', AWS_ACCESS_KEY_ID='test', AWS_SECRET_ACCESS_KEY='test', AWS_REGION='eu-west-1', AWS_CONFIG_FILE='/dev/null', AWS_SHARED_CREDENTIALS_FILE='/dev/null', AWS_PAGER='')

def aws(*args):
    p = subprocess.run(['aws', '--cli-connect-timeout', '2', '--cli-read-timeout', '5', *args, '--output', 'json'], env=env, capture_output=True, text=True, timeout=10)
    if p.returncode:
        raise RuntimeError(p.stderr)
    return json.loads(p.stdout) if p.stdout else None
aws('organizations', 'create-organization', '--feature-set', 'ALL')
instance = aws('sso-admin', 'list-instances')['Instances'][0]['InstanceArn']
roles = {r: aws('sso-admin', 'create-permission-set', '--instance-arn', instance, '--name', r)['PermissionSet']['PermissionSetArn'] for r in ['Developer', 'ReadOnly']}
contexts = json.loads((home / '.config/coswitch/config.yaml').read_text())['contexts']
profiles = []
for name, c in contexts.items():
    account = aws('organizations', 'create-account', '--account-name', c['aws']['profile'].split('/')[0], '--email', c['aws']['profile'].split('/')[0] + '@example.com')['CreateAccountStatus']['AccountId']
    session = 'kestrel' if name.startswith(('warehouse', 'support')) else 'northwind'
    for role in ['Developer', 'ReadOnly']:
        aws('sso-admin', 'create-account-assignment', '--instance-arn', instance, '--target-id', account, '--target-type', 'AWS_ACCOUNT', '--permission-set-arn', roles[role], '--principal-type', 'USER', '--principal-id', '11111111-2222-3333-4444-555555555555')
        profile = c['aws']['profile'].split('/')[0] + '/' + role
        profiles.append('[profile ' + profile + ']\nregion = eu-west-1\nsso_account_id = ' + account + '\nsso_role_name = ' + role + '\nsso_session = ' + session + '\n# account: ' + name)
(home / '.aws/config').write_text('[sso-session kestrel]\nsso_start_url = https://kestrel.awsapps.com/start\nsso_region = eu-west-1\nsso_registration_scopes = sso:account:access\n\n[sso-session northwind]\nsso_start_url = https://northwind.awsapps.com/start\nsso_region = eu-west-1\nsso_registration_scopes = sso:account:access\n\n' + '\n'.join(profiles))
print(f'Created 30 accounts, two roles each, and two SSO sessions on Floci :{port}')

(home / '.kube').mkdir(exist_ok=True)
kube = {'apiVersion':'v1', 'kind':'Config', 'current-context':'ledger-dev', 'contexts':[], 'clusters':[], 'users':[]}
for name in ['ledger-dev','payments-staging','payments-production']:
    contexts[name]['kubernetes'] = {'context':name, 'namespace':'checkout' if name.startswith('payments') else 'orders'}
    kube['contexts'].append({'name':name,'context':{'cluster':name,'namespace':'default'}})
    kube['clusters'].append({'name':name,'cluster':{'server':'https://127.0.0.1:1'}})
(home / '.kube/config').write_text(json.dumps(kube))
(home / '.config/coswitch/config.yaml').write_text(json.dumps({'contexts':contexts}))
