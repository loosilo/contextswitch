"""Record the README's demo: whole contexts, a tool of one's own, and one lane switched alone.

    python3 e2e/demo/readme.py BINARY OUT
    node e2e/demo/frames.mjs OUT
    e2e/demo/gif.sh OUT assets/demo.gif

Everything is made up and lives in a temporary HOME, with a stand-in for the Mac's `security`, so no
keychain is read. One real zsh is typed into, and the screens are saved to OUT/*.ans for frames.mjs to
draw.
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

CONTEXTS = """contexts:
  shop:
    API_URL: http://localhost:4000
    git: ada@home.example
    github: ~/.config/gh-home
  client-a:
    API_URL: https://staging.client-a.test
    secrets: {DB_PASSWORD: client-a/DB_PASSWORD}
    git: ada@client-a.example
    terraform: staging
    gcloud: client-a
  client-a-live:
    extends: client-a
    API_URL: https://api.client-a.test
    terraform: live
    confirm: true
  client-b:
    API_URL: https://dev.client-b.test
    git: ada@client-b.example
    postgres: client-b
    docker: colima
"""
SECURITY = """#!/bin/sh
case "$1" in
default-keychain|list-keychains|login-keychain) echo "    \\"$HOME/made-up.keychain-db\\"";;
show-keychain-info) ;;
*) echo 'password: "made-up"' >&2;;
esac
"""
COLS, ROWS = 64, 20

binary = Path(sys.argv[1]).resolve()
out = Path(sys.argv[2]).resolve()
out.mkdir(parents=True, exist_ok=True)


def world(root):
    home, bin = root / "home", root / "bin"
    for d in (bin, home / ".config/coswitch", home / ".config/gh-home"):
        d.mkdir(parents=True)
    shutil.copy(binary, bin / "coswitch")
    (bin / "security").write_text(SECURITY)
    (bin / "security").chmod(0o755)
    (home / "made-up.keychain-db").touch()
    (home / ".config/coswitch/config.yaml").write_text(CONTEXTS)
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
            assert text in screen[self.since :], f"{name}: no {text!r} on screen:\n{screen[self.since :]}"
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
        t.send("coswitch use client-b\r")
        t.send("coswitch use shop\r")
        t.send("clear\r")
        t.send("coswitch use client-a\r")
        t.frame("1-use", "One name switches everything", ["Switched to client-a"], 3.5)
        t.send("clear\r")
        t.send("coswitch plugin new heroku --sets HEROKU_APP\r")
        t.frame("2-plugin", "A tool it does not know takes one line", ["Wrote"], 3.5)
        t.send("clear\r")
        t.send("coswitch lane heroku client-a-staging\r")
        t.send("clear\r")
        t.send("coswitch\r")
        t.frame("3-here", "coswitch opens Here: what this terminal has, checked", ["client-a-staging"], 4)
        t.send("l")
        t.send("var\r")
        t.send("shop")
        t.frame("4-lane", "Take one lane from another context", ["shop"], 3.5)
        t.send("\r")
        t.frame("5-took", "The other lanes stay where they were", ["Took variables from shop"], 3)
        t.send("clear\r")
        t.send("coswitch\r")
        t.frame("6-mix", "Keep the mix as a new context, or put it back", ["from shop"], 4.5)
        t.send("q")
    finally:
        t.close()
(out / "frames.json").write_text(json.dumps(t.frames, indent=1))
print(f"{len(t.frames)} frames in {out}")
