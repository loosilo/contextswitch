"""Record the real panel in the world made by panel-seed.py: python3 e2e/demo/panel.py DIR.

Build DIR/coswitch first. Requires zsh, the real AWS CLI, and the seeded local Floci.
PANEL_FLOCI_PORT selects the port (default 4577).
Writes six asciinema sessions and snapshots of open/filter/settings/keys/production/long states.
"""
import os, pty, fcntl, termios, struct, select, time, json, pathlib, re, urllib.request, sys, datetime
port=int(os.environ.get("PANEL_FLOCI_PORT","4577"))
root = pathlib.Path(sys.argv[1]).resolve()
home = root / 'home'
(home / '.config/coswitch').mkdir(parents=True, exist_ok=True)
(home / '.aws').mkdir(exist_ok=True)

def record(cols, theme):
    # Reset only this sandbox's history so every frame has the same recent ordering.
    state = home / '.local/state/coswitch'
    state.mkdir(parents=True, exist_ok=True)
    now = datetime.datetime.now(datetime.timezone.utc)
    entries = [{'at':(now-datetime.timedelta(hours=hours)).isoformat(), 'command':'use', 'context':name}
               for name,hours in [('identity-dev',96),('analytics-staging',48),('payments-production',25),('payments-staging',2)]]
    (state / 'history.jsonl').write_text(''.join(json.dumps(entry)+'\n' for entry in entries))
    rows=24 if cols==80 else 36
    pid, fd = pty.fork()
    if pid == 0:
        env = dict(os.environ, HOME=str(home), ZDOTDIR=str(home), TERM='xterm-256color', PATH=str(root) + ':/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin', AWS_ENDPOINT_URL=f'http://localhost:{port}', AWS_PAGER='', BROWSER=str(root / 'approve-sso'), SHELL='/bin/zsh')
        for key in list(env):
            if key.startswith(('COSWITCH_', 'XDG_')) or (key.startswith('AWS_') and key not in ('AWS_ENDPOINT_URL', 'AWS_PAGER')) or key in ('KUBECONFIG', 'NO_COLOR', 'VIRTUAL_ENV'):
                env.pop(key, None)
        if theme == 'nocolor':
            env['NO_COLOR'] = '1'
        os.execve('/bin/zsh', ['zsh', '-d', '-i'], env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack('HHHH', rows, cols, 0, 0))
    raw = bytearray()
    cast = []
    start = time.monotonic()

    def read_until(needle=None, quiet=0.5):
        deadline = time.monotonic() + 45
        last = time.monotonic()
        buf = b''
        approved = set()
        while time.monotonic() < deadline:
            if select.select([fd], [], [], 0.1)[0]:
                try:
                    b = os.read(fd, 65536)
                except OSError:
                    break
                code = re.search(b'[A-Z0-9]{4}-[A-Z0-9]{4}', buf + b)
                if code and code[0] not in approved and (b'Then enter the code' in buf + b):
                    approved.add(code[0])
                    urllib.request.urlopen(f'http://localhost:{port}/device?user_code=' + code[0].decode(), timeout=5).read()
                if not b:
                    return
                raw.extend(b)
                cast.append([round(time.monotonic() - start, 4), 'o', b.decode(errors='replace')])
                buf += b
                last = time.monotonic()
                if b'\x1b]11;?' in b:
                    bg = b'ffff/ffff/ffff' if theme == 'light' else b'1d1d/1f1f/2323'
                    os.write(fd, b'\x1b]11;rgb:' + bg + b'\x1b\\')
                if b'\x1b[6n' in b:
                    os.write(fd, b'\x1b[1;1R')
            elif needle is None and time.monotonic() - last > quiet:
                return
            if needle and needle in re.sub(rb'\x1b\[[0-9;?]*[A-Za-z]', b'', buf):
                return
        if needle:
            raise RuntimeError('timeout ' + repr(needle) + ' ' + repr(buf[-1000:]))

    def send(s):
        os.write(fd, s.encode())

    def frame(label):
        read_until()
        name = f'B-{label}-{cols}-{theme}'
        (root / (name + '.ans')).write_bytes(bytes(raw))
        frames.append(dict(name=name, cols=cols, rows=rows, theme=theme))
    try:
        read_until(b'PANEL% ')
        send('coswitch use ledger-dev\r')
        read_until(b'PANEL% ')
        send('clear; coswitch\r')
        read_until(b'esc quit')
        send('\x1b[B')
        frame('open')
        send('zzz')
        frame('nomatch')
        send('\x15pay stag')
        frame('filter')
        send('\x1b[C')
        read_until()
        for _ in range(3):
            send('\x1b[B')
            read_until()
        frame('settings')
        send('\x1b[D?')
        frame('keys')
        send('?')
        read_until()
        send('\x15')
        read_until()
        send('\x1b[B')
        read_until()
        send('\x1b[B')
        read_until()
        send('\r')
        frame('production-full')
        send('n')
        read_until()
        send('pay prod')
        read_until()
        send('\r')
        frame('production')
        send('n')
        read_until()
        send('\x15ship prod')
        frame('restore')
        send('\r')
        frame('restore-confirm')
        reason_start=len(raw)
        send('y')
        read_until(b'Reason (empty to cancel): ')
        send('preview check\r')
        read_until(b'PANEL% ')
        send('print "production=$AWS_PROFILE kubernetes=${KUBECONFIG:-unset}"\r')
        read_until(b'PANEL% ')
        reason_output=bytes(raw[reason_start:])
        (root / f'{cols}-{theme}.reason.txt').write_text(re.sub(rb'\x1b\[[0-?]*[ -/]*[@-~]',b'',reason_output).replace(b'\r',b'').decode(errors='replace'))
        assert b'production=shipping-production/ReadOnly kubernetes=unset' in raw
        send('coswitch use ledger-dev >/dev/null 2>&1\r')
        read_until(b'PANEL% ')
        send('coswitch\r')
        read_until(b'esc quit')
        send('support dev')
        frame('long')
        send('\x1b')
        read_until(b'PANEL% ')
        send('print "cancel=$?"\r')
        read_until(b'PANEL% ')
        send('coswitch use\r')
        read_until(b'esc quit')
        send('stag pay')
        read_until()
        send('\r')
        read_until(b'PANEL% ')
        send('print "profile=$AWS_PROFILE"\r')
        read_until(b'PANEL% ')
        send('exit\r')
        read_until()
        assert b'profile=payments-staging/Developer' in raw, raw[-3000:]
        assert b'cancel=2' in raw, raw[-3000:]
    finally:
        os.close(fd)
        os.waitpid(pid, 0)
    (root / f'{cols}-{theme}.raw').write_bytes(raw)
    with (root / f'{cols}-{theme}.cast').open('w') as f:
        f.write(json.dumps(dict(version=2, width=cols, height=rows)) + '\n')
        for event in cast:
            f.write(json.dumps(event) + '\n')
frames = []
for cols in [80, 140]:
    for theme in ['dark', 'light', 'nocolor']:
        record(cols, theme)
(root / 'frames.json').write_text(json.dumps(frames))
