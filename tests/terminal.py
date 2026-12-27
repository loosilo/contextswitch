"""A real shell in a pseudo-terminal, typed into and read as a person would."""
import fcntl
import os
import pty
import re
import select
import signal
import struct
import termios
import time

ESCAPES = re.compile(r"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78]|\r")


class Terminal:
    def __init__(self, argv, env, cwd, columns):
        self.shell = argv[0]
        pid, fd = pty.fork()
        if pid == 0:
            try:
                fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 40, columns, 0, 0))
                os.chdir(cwd)
                os.execve(argv[0], argv, env)
            finally:
                os._exit(127)
        self.pid, self.fd = pid, fd
        self.raw = b""
        self.mark = 0
        self.commands = 0
        self.wait_prompt()

    def read(self, wait):
        if not select.select([self.fd], [], [], wait)[0]:
            return False
        try:
            data = os.read(self.fd, 65536)
        except OSError:
            return False
        self.raw += data
        if b"zsh-newuser-install" in data:  # zsh's own first-run screen, where the system has it
            os.write(self.fd, b"q")
        return bool(data)

    def text(self, since=0):
        return ESCAPES.sub("", self.raw[since:].decode(errors="replace"))

    def expect(self, pattern, limit=30):
        """Wait until what has come since the last line was typed ends in, or holds, pattern."""
        end = time.time() + limit
        while time.time() < end:
            if re.search(pattern, self.text(self.mark)):
                return self.text(self.mark)
            self.read(0.1)
        raise AssertionError("never showed %r in:\n%s" % (pattern, self.text()))

    def type(self, line):
        self.mark = len(self.raw)
        os.write(self.fd, line.encode() + b"\r")

    def wait_prompt(self, limit=40):
        """Wait until the shell takes another command: one that says so has run."""
        end = time.time() + limit
        # The line editor has to be reading before anything is typed for it.
        while self.read(0.5) and time.time() < end:
            pass
        self.commands += 1
        word = "ready-%d" % self.commands
        mark = self.mark
        os.write(self.fd, ('echo "%s""-ok"\r' % word).encode())
        while time.time() < end:
            if word + "-ok" in self.text(mark):
                while self.read(0.3):
                    pass
                return
            self.read(0.1)
        raise AssertionError("the shell never came back:\n" + self.text())

    def run(self, command):
        """Run one command and give what it showed, prompt included."""
        self.type(command)
        mark = self.mark
        self.wait_prompt()
        return self.text(mark)

    def interrupt(self):
        os.write(self.fd, b"\x03")

    def hangup(self):
        os.close(self.fd)
        self.fd = None

    def close(self):
        if self.pid:
            if self.fd is not None:
                self.hangup()
            os.kill(self.pid, signal.SIGKILL)
            os.waitpid(self.pid, 0)
            self.pid = 0
