#!/usr/bin/env python3
"""Drive and check discover, then Here's find list, at 80x24 against 30 synthetic Floci accounts, and keep the frames.

Seed a private emulator with the accompanying contexts-seed.sh; pass an empty DIR. The real AWS
CLI must be on PATH. FLOCI_ENDPOINT defaults to localhost:4587. COSWITCH_BINARY tests a binary
already built instead of this checkout. Frames go to DIR/frames as .ans files with a frames.json
index, for e2e/render or xterm.js; every name in them is made up.
"""
import fcntl
import json
import os
from pathlib import Path
import pty
import re
import select
import shutil
import struct
import subprocess
import sys
import termios
import time

root = Path(sys.argv[1]).resolve()
root.mkdir(parents=True, exist_ok=True)
frames = root / 'frames'
frames.mkdir(exist_ok=True)
home = root / 'home'
(home / '.aws').mkdir(parents=True, exist_ok=True)
(home / '.config/coswitch').mkdir(parents=True, exist_ok=True)
(root / 'bin').mkdir(exist_ok=True)
aws = shutil.which('aws')
if '--use-device-code' in subprocess.run([aws, 'sso', 'login', 'help'], capture_output=True, text=True).stdout:
    shutil.copy('e2e/aws-device-login.sh', root / 'bin/aws')
else:
    (root / 'bin/aws').symlink_to(aws)
if not (root / 'bin/aws-real').exists():
    (root / 'bin/aws-real').symlink_to(aws)
endpoint = os.environ.get('FLOCI_ENDPOINT', 'http://localhost:4587')
port = endpoint.rsplit(':', 1)[1]
approve = root / 'bin/approve'
approve.write_text('#!/bin/sh\ncurl --connect-timeout 2 --max-time 5 -fsS "$(printf %s "$1" | sed s/4566/' + port + '/g)" >/dev/null\nexit 0\n')
approve.chmod(0o755)

admin_env = dict(os.environ, AWS_ENDPOINT_URL=endpoint, AWS_ACCESS_KEY_ID='test', AWS_SECRET_ACCESS_KEY='test',
                 AWS_REGION='eu-west-1', AWS_CONFIG_FILE='/dev/null', AWS_SHARED_CREDENTIALS_FILE='/dev/null', AWS_PAGER='')


def floci(*args):
    return subprocess.run([aws, *args, '--cli-connect-timeout', '2', '--cli-read-timeout', '10', '--output', 'text'], env=admin_env, check=True, capture_output=True, text=True).stdout.strip()


ids = dict(line.split('\t')[::-1] for line in floci('organizations', 'list-accounts', '--query', 'Accounts[].[Id,Name]').splitlines())
# Synthetic hand-made profiles are reused, including a production administrator.
own = [('pay', 'acme-payments-dev', 'Developer'), ('pay-stg', 'acme-payments-staging', 'Developer'),
       ('pay-prod', 'acme-payments-production', 'AdministratorAccess'), ('ledger', 'acme-ledger-dev', 'Developer'),
       ('ledger-stg', 'acme-ledger-staging', 'Developer'), ('ledger-prod', 'acme-ledger-production', 'ReadOnly'),
       ('net', 'acme-network', 'ReadOnly'), ('sandbox', 'acme-sandbox', 'AdministratorAccess'),
       ('catalog-power', 'acme-catalog-dev', 'PowerUser')]  # a role the account does not offer
config = home / '.aws/config'
config.write_text('[default]\nregion = eu-west-1\n[sso-session acme]\nsso_start_url = https://acme.awsapps.com/start\nsso_region = eu-west-1\n'
                  '[sso-session other]\nsso_start_url = https://other.awsapps.com/start\nsso_region = eu-west-1\n' +
                  ''.join(f'\n[profile {p}]\nsso_session = acme\nsso_account_id = {ids[a]}\nsso_role_name = {r}\nregion = eu-west-1\n' for p, a, r in own))
cc = home / '.config/coswitch/config.yaml'
cc.write_text('')
if os.environ.get('COSWITCH_BINARY'):  # a binary already built, such as a release
    shutil.copy(os.environ['COSWITCH_BINARY'], root / 'bin/coswitch')
else:
    subprocess.run(['go', 'build', '-o', str(root / 'bin/coswitch'), './cmd/coswitch'], check=True)
subprocess.run(['go', 'build', '-o', str(root / 'bin/render'), './e2e/render'], check=True)
screens = {}  # each frame's screen as text, as e2e/render draws it
base_env = dict(os.environ, HOME=str(home), PATH=str(root / 'bin') + ':' + os.environ['PATH'], TERM='xterm-256color',
                AWS_ENDPOINT_URL=endpoint, AWS_PAGER='', AWS_MAX_ATTEMPTS='1', AWS_CONFIG_FILE=str(config),
                AWS_SHARED_CREDENTIALS_FILE='/dev/null', BROWSER=str(approve), XDG_CONFIG_HOME=str(home / '.config'),
                XDG_STATE_HOME=str(home / '.local/state'))
for key in ['AWS_ACCESS_KEY_ID', 'AWS_SECRET_ACCESS_KEY', 'AWS_SESSION_TOKEN', 'AWS_PROFILE', 'NO_COLOR', 'COSWITCH_CONFIG']:
    base_env.pop(key, None)
index = []
BACKGROUND = {'dark': b'\x1b]11;rgb:1d1d/1f1f/2323\x07', 'light': b'\x1b]11;rgb:ffff/ffff/ffff\x07'}
strip = re.compile(r'\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78]|\r')


class Terminal:
    """An 80x24 pseudo-terminal running a coswitch command, or Here under zsh when command is None, answering as a terminal would."""

    def __init__(self, args, theme='dark', label='run', command='discover'):
        env = dict(base_env)
        if theme == 'nocolor':
            env['NO_COLOR'] = '1'
        self.theme, self.label, self.out = theme, label, bytearray()
        self.master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 24, 80, 0, 0))
        argv = [str(root / 'bin/coswitch'), command, *args]
        if command is None:  # Here switches the shell it was opened from, so it needs the shell function
            argv = ['/bin/zsh', '-f', '-c', 'eval "$(coswitch init zsh)"; coswitch; rc=$?; print "context=[$COSWITCH_CONTEXT]"; exit $rc']
        self.proc = subprocess.Popen(argv, env=env, stdin=slave, stdout=slave,
                                     stderr=slave, start_new_session=True)
        os.close(slave)
        self.seen = 0

    def read(self, seconds):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            if not select.select([self.master], [], [], .05)[0]:
                if self.proc.poll() is not None:
                    return False
                continue
            try:
                data = os.read(self.master, 65536)
            except OSError:
                return False
            if not data:
                return False
            self.out.extend(data)
            if b'\x1b[6n' in data:
                os.write(self.master, b'\x1b[1;1R')
            if b'\x1b]11;?' in data:
                os.write(self.master, BACKGROUND.get(self.theme, BACKGROUND['dark']))
        return True

    def wait(self, marker, limit=180):
        end = time.monotonic() + limit
        while marker.encode() not in self.out[self.seen:]:
            if time.monotonic() > end or not self.read(.2) and marker.encode() not in self.out[self.seen:]:
                raise RuntimeError(f'{self.label}: never showed {marker!r}:\n' + self.text()[-3000:])
        self.seen = self.out.index(marker.encode(), self.seen) + len(marker)

    def keys(self, *keys):
        for k in keys:
            os.write(self.master, k.encode())
            self.read(.25)
        self.read(.6)

    def frame(self, name, caption, plan=False):
        data = bytes(self.out)
        rows = 24
        if plan:  # retain the complete plan's scrollback as well as its 24-row viewport
            data = data[data.rfind(b'\x1b[?1049l') + len(b'\x1b[?1049l'):] if b'\x1b[?1049l' in data else data
            rows = max(24, data.count(b'\n') + 2)
        (frames / f'{name}.ans').write_bytes(data)
        index.append({'name': name, 'cols': 80, 'rows': rows, 'caption': caption, 'theme': self.theme})
        recording = root / 'frame.rec'
        recording.write_bytes(data + f'@@FRAME {name}@@'.encode())
        subprocess.run([str(root / 'bin/render'), str(recording), str(root / 'screens')], check=True)
        screens[name] = (root / 'screens' / f'{name}.txt').read_text()
        assert all(len(line) <= 80 for line in screens[name].splitlines()), (name, screens[name])

    def finish(self, expected=0):
        while self.read(.5):
            pass
        status = self.proc.wait(timeout=10)
        os.close(self.master)
        (root / f'{self.label}.raw').write_bytes(self.out)
        assert status == expected, (self.label, status, self.text()[-3000:])
        return self.text()

    def text(self):
        text = re.sub(r'\x1b\[(\d*)C', lambda m: ' ' * int(m.group(1) or 1), self.out.decode(errors='replace'))
        return strip.sub('', text)


def flat(text):
    return ' '.join(text.split())


def files():
    return config.read_bytes(), cc.read_bytes()


def first_run(theme, answer):
    t = Terminal([], theme, f'first-{theme}')
    t.wait('signs in only to those')
    t.keys(' ', '\r')
    t.wait('[Y/n]')
    t.read(.5)
    # A real 80x24 viewport and the complete scrollback plan are both retained.
    t.frame(f'plan-screen-{theme}', '30 accounts, 90 pairs: one yes to import')
    t.frame(f'plan-{theme}', 'complete plan (scrollback)', plan=True)
    text = flat(t.text())
    assert '30 accounts with 90 roles' in text, text
    assert 'Create 90 contexts, add 82 profiles? [Y/n]' in text, text
    for name in ids:
        if name != 'management-account':
            assert name + ':' in text, name
    for want in ['payments-production-administratoraccess', 'AdministratorAccess via pay-prod',
                 '! acme-payments-production:', 'ReadOnly via ledger-prod']:
        assert want in text, (want, text)
    plan = text[text.index('Read SSO session'):]  # after the session question, which ticks sessions
    assert 'enter review' not in plan and 'tick' not in plan, plan
    t.keys(answer + '\r')
    return t.finish(0)  # declining is not an error


initial = files()
for theme in ['dark', 'light', 'nocolor']:
    first_run(theme, 'n')
    assert files() == initial
first_run('dark', 'y')
saved = cc.read_text()
assert '  payments-production-administratoraccess:\n    aws:\n      profile: pay-prod\n    confirm: true' in saved, saved
assert '  ledger-staging-developer:\n    aws:\n      profile: ledger-stg' in saved, saved
contexts = re.search(r'^contexts:\n(.*?)(?=^\S|\Z)', saved, re.M | re.S).group(1)
assert len(re.findall(r'^  [a-z][^ ]*:$', contexts, re.M)) == 90, saved
(root / 'written-config.yaml').write_text(saved)
written = files()
for label, args in [('again', []), ('again-dry-run', ['--dry-run']), ('again-yes', ['--yes'])]:
    assert 'Nothing to write' in Terminal(args, label=label).finish()
    assert files() == written

# Fresh --yes, JSON and piped runs import the same profiles and contexts as one interactive yes.
for label, args in [('yes', ['--yes']), ('json', ['--json']), ('pipe', [])]:
    config.write_bytes(initial[0]); cc.write_bytes(initial[1])
    if label == 'pipe':
        subprocess.run([str(root / 'bin/coswitch'), 'discover', '--session', 'acme'], env=base_env,
                       stdin=subprocess.DEVNULL, check=True, capture_output=True)
    else:
        Terminal(['--session', 'acme', *args], label=label).finish()
    assert config.read_bytes() == written[0]
    # Only an interactive session choice is remembered.
    assert cc.read_text().split('discover:')[0] == saved.split('discover:')[0]
config.write_bytes(written[0]); cc.write_bytes(written[1])

# --name and --dry-run still offer every pair, write nothing.
cc.write_text('')
before = files()
text = Terminal(['--session', 'acme', '--name', '{{account}}', '--dry-run'], label='full-name').finish()
assert '+ acme-payments-staging ' in text and '+ acme-payments-production' in text and files() == before
cc.write_text(saved)

# Here's find list over all 90 contexts at 80x24: typing finds the production administrator, which asks why.
for theme in ['dark', 'light', 'nocolor']:
    t = Terminal([], theme, f'here-{theme}', command=None)
    t.wait('find')
    t.frame(f'here-{theme}', 'Here, before a context is chosen')
    t.keys('/', *'pay production admin')  # "prod" alone is also inside "nonprod"
    t.frame(f'find-filter-{theme}', 'typing finds the production administrator among 90 contexts')
    screen = screens[f'find-filter-{theme}']
    assert 'payments-production-administratoraccess' in screen and '1 of 90' in screen, screen
    t.keys('\x1b[B', '\r')  # production is never preselected
    t.frame(f'find-why-{theme}', 'production asks why before switching')
    screen = screens[f'find-why-{theme}']
    assert 'payments-production-administratoraccess' in screen and 'Why are you switching?' in screen, screen
    t.keys('\x1b', '\x1b', 'q')  # leave the question, the find list and Here
    assert 'context=[]' in t.finish(2)

# AWS removes one role and offers a new one. Automated runs keep the gone context; only an
# accepted interactive plan removes it. Always restore emulator assignments.
instance = floci('sso-admin', 'list-instances', '--query', 'Instances[0].InstanceArn')
sets = {floci('sso-admin', 'describe-permission-set', '--instance-arn', instance, '--permission-set-arn', arn,
              '--query', 'PermissionSet.Name'): arn
        for arn in floci('sso-admin', 'list-permission-sets', '--instance-arn', instance, '--query', 'PermissionSets').split()}
assignment = ['--instance-arn', instance, '--target-type', 'AWS_ACCOUNT', '--principal-type', 'USER',
              '--principal-id', '11111111-2222-3333-4444-555555555555']
floci('sso-admin', 'delete-account-assignment', *assignment, '--target-id', ids['acme-ledger-staging'], '--permission-set-arn', sets['Developer'])
floci('sso-admin', 'create-account-assignment', *assignment, '--target-id', ids['acme-network'], '--permission-set-arn', sets['NonProdAdmin'])
try:
    for label, args in [('changed-yes', ['--yes']), ('changed-json', ['--json']), ('changed-dry', ['--dry-run'])]:
        text = Terminal(args, label=label).finish()
        assert 'ledger-staging-developer:' in cc.read_text()
        if label == 'changed-yes':
            assert '! ledger-staging-developer role Developer is gone from AWS; kept' in flat(text), text
            assert 'Run coswitch discover in a terminal to remove it.' in flat(text), text
        if label != 'changed-dry':
            assert 'network-nonprodadmin:' in cc.read_text()
        config.write_bytes(written[0]); cc.write_bytes(written[1])
    for theme in ['dark', 'light', 'nocolor']:
        t = Terminal([], theme, f'changed-{theme}')
        t.wait('[Y/n]')
        t.frame(f'changed-{theme}', 'gone role removed only after acceptance', plan=True)
        assert '- ledger-staging-developer role Developer is gone from AWS' in flat(t.text())
        assert '+ network-nonprodadmin' in flat(t.text())
        t.keys(('y' if theme == 'nocolor' else 'n') + '\r')
        t.finish(0)
        if theme != 'nocolor':
            assert files() == written
    assert 'ledger-staging-developer:' not in cc.read_text()
    assert 'network-nonprodadmin:' in cc.read_text()
finally:
    floci('sso-admin', 'create-account-assignment', *assignment, '--target-id', ids['acme-ledger-staging'], '--permission-set-arn', sets['Developer'])
    floci('sso-admin', 'delete-account-assignment', *assignment, '--target-id', ids['acme-network'], '--permission-set-arn', sets['NonProdAdmin'])

(frames / 'frames.json').write_text(json.dumps(index, indent=1) + '\n')
(root / 'proof.txt').write_text('PASS: 30 synthetic accounts, 90 pairs, 80x24, dark/light/NO_COLOR; all pairs in one plan;\n'
                              'own profiles reused; production admin confirm; decline writes nothing; unattended parity;\n'
                              'repeat stable; full names; Here\'s find list; new and gone roles with accepted removal.\n')
print((root / 'proof.txt').read_text())
