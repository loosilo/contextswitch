"""Record the README's demo: Here, a switch, and one lane taken from another context.

    python3 e2e/demo/readme.py BINARY OUT
    node e2e/demo/frames.mjs OUT
    e2e/demo/gif.sh OUT assets/demo.gif

Everything is made up and lives in a temporary HOME: 30 AWS accounts as profiles that need no
sign-in, a kube context for each, and a context per account. One real zsh is typed into, and the
screens are saved to OUT/*.ans for frames.mjs to draw. No AWS account or cluster is used.
"""

import fcntl
import json
import os
import pty
import select
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
from pathlib import Path

ACCOUNTS = """analytics-dev analytics-prod billing-dev billing-prod checkout-dev checkout-prod
data-lake-dev data-lake-prod docs-dev identity-dev identity-prod ledger-dev ledger-prod
ml-sandbox mobile-dev mobile-prod notify-dev notify-prod ops-tools partners-dev partners-prod
payments-dev payments-prod platform-dev platform-prod search-dev search-prod security-audit
shared-services support-dev""".split()
COLS, ROWS = 64, 20

binary = Path(sys.argv[1]).resolve()
out = Path(sys.argv[2]).resolve()
out.mkdir(parents=True, exist_ok=True)


def world(root):
    home, bin = root / "home", root / "bin"
    for d in (bin, home / ".aws", home / ".kube", home / ".config/coswitch"):
        d.mkdir(parents=True)
    shutil.copy(binary, bin / "coswitch")
    profiles, clusters, contexts = [], [], ["contexts:"]
    for name in ACCOUNTS:
        prod = name.endswith("-prod")
        profile = name + ("/ReadOnly" if prod else "/Developer")
        profiles.append(f"[profile {profile}]\nregion = eu-west-1\n")
        clusters.append(f"- {{name: {name}, context: {{cluster: demo, user: demo}}}}")
        contexts.append(f"  {name}:")
        if prod:
            contexts.append("    confirm: true")
        contexts.append(f"    aws: {{profile: {profile}}}")
        namespace = name.rsplit("-", 1)[0]
        contexts.append(f"    kubernetes: {{context: {name}, namespace: {namespace}}}")
    (home / ".aws/config").write_text("\n".join(profiles))
    (home / ".kube/config").write_text(
        "apiVersion: v1\nkind: Config\n"
        "clusters:\n- {name: demo, cluster: {server: 'https://127.0.0.1:6443'}}\n"
        "users:\n- {name: demo, user: {}}\ncontexts:\n" + "\n".join(clusters) + "\n"
    )
    (home / ".config/coswitch/config.yaml").write_text("\n".join(contexts) + "\n")
    (home / ".zshrc").write_text(
        'eval "$(coswitch init zsh)"\nunsetopt PROMPT_SP\nunset zle_bracketed_paste\n'
        "PROMPT='%F{8}$%f '\n"
    )
    return home, {
        "HOME": str(home),
        "ZDOTDIR": str(home),
        "PATH": f"{bin}:/usr/bin:/bin",
        "SHELL": "/bin/zsh",
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "LANG": "en_US.UTF-8",
    }


class Terminal:
    def __init__(self, home, env):
        master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
        self.process = subprocess.Popen(
            ["/bin/zsh", "-d", "-i"],
            env=env,
            cwd=home,
            stdin=slave,
            stdout=slave,
            stderr=slave,
            start_new_session=True,
        )
        os.close(slave)
        self.master, self.raw, self.frames = master, bytearray(), []
        self.read()

    def read(self, quiet=0.7):
        """Read until the terminal has said nothing for a while, answering what a terminal answers."""
        end, stop = time.monotonic() + quiet, time.monotonic() + 15
        while time.monotonic() < min(end, stop):
            if not select.select([self.master], [], [], 0.05)[0]:
                continue
            data = os.read(self.master, 65536)
            if not data:
                return
            self.raw.extend(data)
            end = time.monotonic() + quiet
            if b"\x1b[6n" in data:
                os.write(self.master, b"\x1b[1;1R")
            if b"\x1b]11;?" in data:
                os.write(self.master, b"\x1b]11;rgb:1d1d/1f1f/2323\x07")

    def send(self, keys):
        for key in keys:
            os.write(self.master, key.encode())
            self.read(0.15)
        self.read()

    def frame(self, name, caption, expect, seconds):
        screen = self.raw.decode(errors="replace")
        for text in expect:
            assert text in screen[self.since :], f"{name}: no {text!r} on screen"
        self.since = len(screen)
        (out / f"{name}.ans").write_bytes(self.raw)
        self.frames.append(
            dict(name=name, cols=COLS, rows=ROWS, caption=caption, seconds=seconds)
        )

    since = 0

    def close(self):
        os.killpg(self.process.pid, signal.SIGKILL)
        self.process.wait()
        os.close(self.master)


with tempfile.TemporaryDirectory() as tmp:
    t = Terminal(*world(Path(tmp)))
    try:
        # Before the recording: two switches, so Here has recent contexts to show.
        t.send("coswitch use payments-dev\r")
        t.send("coswitch use checkout-dev\r")
        t.send("clear\r")
        t.send("coswitch\r")
        t.frame("1-here", "coswitch opens Here", ["checkout-dev", "30", "find"], 3.5)
        t.send("/ledger")
        t.frame("2-find", "/ finds among 30 accounts", ["ledger"], 2.5)
        t.send("\r")
        t.frame("3-switched", "Enter switches this terminal", ["Switched to ledger-dev"], 3)
        t.send("clear\r")
        t.send("coswitch\r")
        t.send("adata")
        t.frame("4-lane", "a takes AWS alone from another context", ["data"], 3)
        t.send("\r")
        t.frame("5-took", "kubectl stays where it was", ["Took aws from data-lake-dev"], 3)
        t.send("clear\r")
        t.send("coswitch\r")
        t.frame("6-mix", "Here says where each lane comes from", ["data-lake-dev"], 4.5)
        t.send("q")
    finally:
        t.close()
(out / "frames.json").write_text(json.dumps(t.frames, indent=1))
print(f"{len(t.frames)} frames in {out}")
