"""Record the README's demo: a switch that says what each value was, back, a .env given a name, live asking first.

    python3 e2e/demo/readme.py BINARY OUT      # types into a real zsh; needs a Mac
    node e2e/demo/frames.mjs OUT               # draws what it showed
    e2e/demo/gif.sh OUT assets/demo.gif

Everything is made up and lives in a temporary HOME, with a keychain file of its own that is deleted at the
end: the login keychain is neither read nor changed. The whole session is saved to OUT/session.ans, and
OUT/frames.json says how much of it each frame shows and for how long.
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
  bakery:
    folder: ~/bakery
    API_URL: https://stage.bakery.example
    secrets: {DB_PASSWORD: bakery/DB_PASSWORD}
    git: hello@ada.example
    node: "22"
  bakery-live:
    extends: bakery
    API_URL: https://api.bakery.example
    secrets: {DB_PASSWORD: bakery-live/DB_PASSWORD}
    confirm: true
  river:
    folder: ~/river
    API_URL: https://river-gauges.example
    DATA: ~/river/counts
    git: ada@university.example
    python: "3.13"
"""
ENV = """API_URL=https://api.choir.example
MAIL_FROM=hello@choir.example
MAIL_PASSWORD=Basses-Come-In-Late
"""
VERSIONS = {".nvm/versions/node/v22.3.0/bin/node": "v22.3.0", ".pyenv/versions/3.13.1/bin/python": "Python 3.13.1"}
# The real `security`, on the made-up keychain where coswitch would use the login one.
SECURITY = """#!/bin/sh
case "$1" in
default-keychain) echo "    \\"$KEYCHAIN\\"";;
-i) exec /usr/bin/security -i;;
*) exec /usr/bin/security "$@" "$KEYCHAIN";;
esac
"""
# Narrow on purpose: on a phone GitHub draws the picture about 330 pixels wide.
COLS, ROWS = 48, 14
TYPING = 0.06  # seconds a frame of typing is shown; each adds two letters

binary = Path(sys.argv[1]).resolve()
out = Path(sys.argv[2]).resolve()
out.mkdir(parents=True, exist_ok=True)


def world(root):
    home, bin, keychain = root / "home", root / "bin", root / "made-up.keychain-db"
    for d in (bin, home / ".config/coswitch", home / "bakery", home / "river", home / "choir"):
        d.mkdir(parents=True)
    shutil.copy(binary, bin / "coswitch")
    (bin / "security").write_text(SECURITY)
    (bin / "security").chmod(0o755)
    (home / ".config/coswitch/config.yaml").write_text(CONTEXTS)
    (home / "choir/.env").write_text(ENV)
    for file, says in VERSIONS.items():
        (home / file).parent.mkdir(parents=True)
        (home / file).write_text(f"#!/bin/sh\necho {says}\n")
        (home / file).chmod(0o755)
    (home / ".zshrc").write_text(
        "unsetopt PROMPT_SP\nunset zle_bracketed_paste\nPROMPT='%F{8}$%f '\n"
        'eval "$(COSWITCH_INIT=prompt coswitch init zsh)"\n'
    )
    env = {
        "HOME": str(home),
        "ZDOTDIR": str(home),
        "KEYCHAIN": str(keychain),
        "PATH": f"{bin}:/usr/bin:/bin",
        "SHELL": "/bin/zsh",
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "LANG": "en_US.UTF-8",
    }
    for args in (["create-keychain", "-p", ""], ["set-keychain-settings"], ["unlock-keychain", "-p", ""]):
        subprocess.run(["/usr/bin/security", *args, keychain], env=env, check=True)
    for context, password in (("bakery", b"Warm-Rolls-0600"), ("bakery-live", b"Cold-Butter-0400")):
        subprocess.run(
            [bin / "coswitch", "secret", "set", "DB_PASSWORD", "-c", context],
            env=env, input=password, check=True, stderr=subprocess.DEVNULL,
        )
    return home, env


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
        self.caption = ""
        self.master, self.raw, self.frames, self.steps = master, bytearray(), [], 0
        self.read()

    def read(self, quiet=0.7):
        """Read until the terminal has said nothing for a while, answering what a terminal answers."""
        end, stop = time.monotonic() + quiet, time.monotonic() + 15
        while time.monotonic() < min(end, stop):
            if not select.select([self.master], [], [], 0.02)[0]:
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

    def show(self, seconds):
        self.frames.append(dict(end=len(self.raw), caption=self.caption, seconds=seconds))

    def type(self, line):
        for i in range(0, len(line), 2):
            os.write(self.master, line[i : i + 2].encode())
            self.read(0.05)
            self.show(TYPING)
        self.frames[-1]["seconds"] = 0.3
        os.write(self.master, b"\r")
        self.read()

    def step(self, caption, command, expect, seconds, answer=None):
        """Type a command on an empty screen, run it, answer what it asks, and hold what it printed."""
        os.write(self.master, b"\x0c")
        self.read(0.2)
        self.caption = caption
        self.show(0.4)
        before = len(self.raw)
        self.type(command)
        if answer:
            self.show(1.5)
            self.type(answer)
        printed = self.raw[before:].decode(errors="replace")
        for text in expect:
            assert text in printed, f"{command}: no {text!r} in:\n{printed}"
        self.show(seconds)
        self.steps += 1
        self.frames[-1]["name"] = f"step-{self.steps}"

    def close(self):
        os.killpg(self.process.pid, signal.SIGKILL)
        self.process.wait()
        os.close(self.master)


with tempfile.TemporaryDirectory() as tmp:
    home, env = world(Path(tmp).resolve())
    try:
        t = Terminal(home, env)
        try:
            t.step("", "coswitch use bakery", ["Switched to bakery"], 0)
            t.step("Next project. One name changes the window", "coswitch use river",
                   ["was https://stage.bakery.example", "was hello@ada.example", "was ~/bakery"], 6)
            # Open on the finished switch: it is the moment, and all that a page that holds pictures still shows.
            del t.frames[:-1]
            t.step("And back again", "coswitch back", ["Back to bakery", "was ~/river"], 3)
            t.step("Another project? Take the .env it has", "cd ~/choir; cat .env", ["Basses"], 2.5)
            t.step("One command gives all of it a name", "coswitch secret import .env -c choir",
                   ["Created context choir", "MAIL_PASSWORD"], 4.5)
            t.step("Going live? It asks you why first", "coswitch use bakery-live",
                   ["Reason", "Switched to bakery-live", "was https://stage.bakery.example"], 3.5, "new prices")
        finally:
            t.close()
    finally:
        subprocess.run(["/usr/bin/security", "delete-keychain", env["KEYCHAIN"]], env=env, check=True)
(out / "session.ans").write_bytes(t.raw)
(out / "frames.json").write_text(json.dumps(dict(cols=COLS, rows=ROWS, frames=t.frames), indent=1))
print(f"{len(t.frames)} frames, {sum(f['seconds'] for f in t.frames):.1f} s, in {out}")
