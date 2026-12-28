"""Exercise the installer against real binaries on a local release server."""
import contextlib
import functools
import hashlib
import http.server
import os
from pathlib import Path
import platform
import re
import shlex
import shutil
import signal
import subprocess
import tempfile
import threading
import time
import unittest
from unittest import mock
import uuid

from terminal import Terminal

ROOT = Path(__file__).resolve().parents[1]
ASSET = "coswitch_" + platform.system() + "_" + platform.machine()
UNCHECKED = "Who built it was not checked."
NOBODY = "Nobody is here to answer, so no startup file was changed."
PATH_LINE = 'export PATH="$HOME/.local/bin:$PATH"'
# Keep every rm on the caller's PATH in order. Claude Code's check looks up the
# next rm on PATH, so wrapping it or putting another rm first can break cleanup.
HOST_PATH_DIRS = [str(Path(path).absolute()) for path in os.get_exec_path()]
RM_PATH = os.pathsep.join(path for path in HOST_PATH_DIRS if shutil.which("rm", path=path))
TERMINAL_PATH = RM_PATH + ":/usr/bin:/bin:/usr/sbin:/sbin"


def setUpModule():
    if not RM_PATH:
        raise RuntimeError("installer tests cannot start: rm is missing from PATH")
    if shutil.which("coswitch", path=TERMINAL_PATH):
        raise RuntimeError("installer tests cannot isolate coswitch while keeping the caller's rm on PATH")
    # Check that rm can find and call its successor without creating a test folder.
    absent = Path(os.environ.get("TMPDIR") or "/tmp").resolve() / ("coswitch-rm-probe-" + uuid.uuid4().hex)
    result = subprocess.run(["rm", "-rf", "--", str(absent)], env=dict(os.environ, PATH=RM_PATH),
                            start_new_session=True, capture_output=True, text=True, timeout=10)
    if result.returncode:
        raise RuntimeError("installer tests cannot start: rm could not clean up through the caller's PATH\n"
                           + result.stderr)


def executable(path, script):
    path.write_text(script)
    path.chmod(0o755)


def isolate_mktemp(tools):
    # BSD mktemp -d can ignore TMPDIR. Keep its file form for the staged executable.
    mktemp = shlex.quote(shutil.which("mktemp"))
    executable(tools / "mktemp", f"""#!/bin/sh
if [ "$#" = 1 ] && [ "$1" = -d ]; then
    set -- -d "${{TMPDIR:?}}/installer.XXXXXX"
fi
exec {mktemp} "$@"
""")


def installer_tmp(home):
    directory = Path(home) / "installer-tmp"
    directory.mkdir()
    return directory


class InstallTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.world = tempfile.TemporaryDirectory()
        cls.release = Path(cls.world.name)
        cls.asset = ASSET
        subprocess.run(["e2e/gobuild.sh", str(cls.release / cls.asset), "./cmd/coswitch"],
                       cwd=ROOT, check=True)
        (cls.release / "install.sh").write_bytes((ROOT / "install.sh").read_bytes())
        cls.binary = (cls.release / cls.asset).read_bytes()
        handler = functools.partial(http.server.SimpleHTTPRequestHandler,
                                    directory=str(cls.release))
        cls.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        cls.worker = threading.Thread(target=cls.server.serve_forever)
        cls.worker.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.worker.join()
        cls.server.server_close()
        cls.world.cleanup()

    def setUp(self):
        self.home = tempfile.TemporaryDirectory()
        self.addCleanup(self.home.cleanup)
        # Nothing a test starts sees your HOME, or a variable that names your files.
        env = mock.patch.dict(os.environ, {"HOME": self.home.name})
        env.start()
        self.addCleanup(env.stop)
        for name in ["XDG_CONFIG_HOME", "XDG_STATE_HOME", "ZDOTDIR", "CURL_HOME", "CI",
                     "COSWITCH_CONFIG", "COSWITCH_INSTALL_DIR", "COSWITCH_VERSION", "COSWITCH_REPO"]:
            os.environ.pop(name, None)
        # A PATH of its own, so a gh installed on the machine running the tests never
        # decides the result. Tests that need a gh put a stub in it.
        self.tools = Path(self.home.name) / "tools"
        self.tools.mkdir()
        self.tmp = installer_tmp(self.home.name)
        isolate_mktemp(self.tools)
        if shutil.which("gh", path=RM_PATH):
            executable(self.tools / "gh", "#!/bin/sh\nexit 127\n")
        for name in ["sh", "curl", "awk", "shasum", "sha256sum", "cp", "chmod",
                     "mv", "mkdir", "sed", "uname", "cat", "fold", "stty"]:
            found = shutil.which(name)
            if found:
                # A wrapper, not a symlink: macOS's shasum is a perl wrapper that checks its own path.
                (self.tools / name).write_text('#!/bin/sh\nexec %s "$@"\n' % shlex.quote(found))
                (self.tools / name).chmod(0o755)
        self.gh_log = Path(self.home.name) / "gh.log"
        self.dest = Path(self.home.name) / ".local/bin"
        (self.release / self.asset).write_bytes(self.binary)
        digest = hashlib.sha256(self.binary).hexdigest()
        (self.release / "checksums.txt").write_text(
            digest + "  " + self.asset + "\n")

    def stub_gh(self, signed_in=True, verifies=True, has_attestation=True, version="2.62.0"):
        """Put a gh in the tools directory that logs `gh attestation verify` and answers."""
        (self.tools / "gh").write_text(
            "#!/bin/sh\n"
            'if [ "$1" = --version ]; then echo "gh version %s (2024-11-14)"; exit 0; fi\n'
            # `auth status` checks the token online and fails when GitHub cannot be reached, or when
            # another configured host is in a bad state: the installer must not rely on it.
            'if [ "$1 $2" = "auth status" ]; then exit 1; fi\n'
            'if [ "$1 $2" = "auth token" ]; then\n'
            '    [ "$3 $4" = "--hostname github.com" ] && [ %d = 1 ] && echo secret-token && exit 0\n'
            "    exit 1\n"
            "fi\n"
            'if [ "$1" = attestation ] && [ %d = 0 ]; then echo "unknown command" >&2; exit 1; fi\n'
            'if [ "$3" = --help ]; then exit 0; fi\n'
            'if [ "$1 $2" = "attestation verify" ]; then\n'
            '    printf "%%s\\n" "$@" > "%s"\n'
            '    printf "%%s\\n" "$GH_HOST" > "%s.host"\n'
            '    echo "%s" >&2\n'
            "    exit %d\n"
            "fi\n"
            "exit 2\n" % (version, 1 if signed_in else 0, 1 if has_attestation else 0, self.gh_log, self.gh_log,
                           "verified" if verifies else
                           "Error: HTTP 404: Not Found (https://api.github.com/repos/loosilo/contextswitch/attestations/sha256:0ab1)",
                           0 if verifies else 1))
        (self.tools / "gh").chmod(0o755)

    def install(self, **extra):
        env = dict(os.environ, HOME=self.home.name, PATH=str(self.tools) + ":" + RM_PATH, TMPDIR=str(self.tmp),
                   COSWITCH_RELEASE_URL="http://127.0.0.1:" + str(self.server.server_port))
        env.update(extra)
        result = subprocess.run(
            ["/bin/sh", "-c", 'curl -fsSL "$COSWITCH_RELEASE_URL/install.sh" | sh'], env=env,
            capture_output=True, text=True, timeout=30, start_new_session=True)
        self.assertEqual(list(self.tmp.iterdir()), [], result.stderr)
        return result

    FILES = 10000

    def start_installer(self, signum, then, files=FILES):
        """Start install.sh, to be sent signum, and wait until it is downloading.

        The stand-in curl leaves `files` empty files in the work folder, so that removing it
        takes a while, and then does `then`. Gives the running installer and its work folder.
        """
        ready = Path(self.home.name) / "ready"
        ready.unlink(missing_ok=True)
        executable(self.tools / "curl", f"""#!/bin/sh
while [ "$1" != -o ]; do shift; done
work=${{2%/*}}
i=0
while [ "$i" -lt {files} ]; do : >"$work/filler$i"; i=$((i + 1)); done
: >{shlex.quote(str(ready))}
{then}
""")
        # A signal the tests were started with ignored, as under nohup, would reach the installer ignored.
        self.addCleanup(signal.signal, signum, signal.signal(signum, lambda *_: None))
        env = dict(os.environ, PATH=str(self.tools) + ":" + RM_PATH, TMPDIR=str(self.tmp),
                   COSWITCH_RELEASE_URL="http://127.0.0.1:1")
        installer = subprocess.Popen(["/bin/sh", str(ROOT / "install.sh")], env=env, start_new_session=True,
                                     stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        def stop():
            if installer.poll() is None:
                os.killpg(installer.pid, signal.SIGKILL)
                installer.wait()
        self.addCleanup(stop)
        deadline = time.monotonic() + 60
        while not ready.exists():
            self.assertLess(time.monotonic(), deadline, "the download never started")
            time.sleep(0.01)
        work, = self.tmp.glob("installer.*")
        return installer, work

    def signal_the_cleanup(self, signum, installer, work):
        """Send signum once the work folder's files start to go, and wait for the installer to end."""
        deadline = time.monotonic() + 60
        while len(os.listdir(work)) >= self.FILES:
            self.assertLess(time.monotonic(), deadline, "the cleanup never started")
        os.killpg(installer.pid, signum)
        self.assertTrue(os.listdir(work), "the cleanup was over before the signal: nothing was tried")
        installer.wait(timeout=60)

    def test_a_second_hangup_does_not_stop_the_cleanup(self):
        # A closing terminal can send a second HUP while the first is being cleaned up after.
        installer, work = self.start_installer(signal.SIGHUP, "exec sleep 30")
        os.killpg(installer.pid, signal.SIGHUP)
        self.signal_the_cleanup(signal.SIGHUP, installer, work)
        self.assertFalse(work.exists(), "installer left " + str(work))

    def test_hangups_in_quick_succession_do_not_stop_the_cleanup(self):
        # Here the second can arrive before the cleanup has begun. It is a race, lost about one time
        # in two or more where the installer is open to it, so it is run many times.
        for attempt in range(1, 16):
            installer, work = self.start_installer(signal.SIGHUP, "exec sleep 30", files=0)
            while installer.poll() is None:
                with contextlib.suppress(ProcessLookupError, PermissionError):  # it has just ended
                    os.killpg(installer.pid, signal.SIGHUP)
            self.assertFalse(work.exists(), f"installer left {work} on attempt {attempt}")

    def test_a_signal_while_a_refused_install_cleans_up_does_not_stop_it(self):
        for signum in [signal.SIGHUP, signal.SIGINT, signal.SIGTERM]:
            with self.subTest(signum.name):
                self.setUp()
                installer, work = self.start_installer(signum, "exit 22")
                self.signal_the_cleanup(signum, installer, work)
                self.assertFalse(work.exists(), "installer left " + str(work))

    def assert_no_startup_file(self):
        self.assertEqual([p.name for p in Path(self.home.name).iterdir()
                          if p.name in (".zshrc", ".bashrc", ".bash_profile", ".profile", ".config")], [])

    def test_without_a_terminal_it_asks_nothing_and_what_it_prints_works(self):
        result = self.install(SHELL="/bin/bash")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertIn(NOBODY, result.stderr)
        self.assertNotIn("[Y/n]", result.stderr)
        self.assert_no_startup_file()
        self.assertIn("  " + PATH_LINE, result.stderr.splitlines())
        last = result.stderr.splitlines()[-1]
        command = last.removeprefix("To set up your shell, run this in a terminal: ")
        self.assertEqual(command, "~/.local/bin/coswitch init", result.stderr)
        # The command, as printed, sets the shell up from a PATH that does not have coswitch.
        isolated = dict(os.environ, HOME=self.home.name, SHELL="/bin/bash", COSWITCH_SHELL="",
                        XDG_STATE_HOME=str(Path(self.home.name) / "state"), PATH="/usr/bin:/bin")
        run = subprocess.run(["sh", "-c", command], env=isolated, input="y\n", capture_output=True,
                             text=True, timeout=10, start_new_session=True)
        self.assertEqual(run.returncode, 0, run.stderr)
        rc = (Path(self.home.name) / ".bashrc").read_text()
        self.assertIn(PATH_LINE + " # added by coswitch\n", rc)
        self.assertIn('eval "$(coswitch init bash)" # added by coswitch\n', rc)
        found = subprocess.run(["bash", "-c", ". ~/.bashrc; type coswitch; coswitch --version"],
                               env=isolated, capture_output=True, text=True, timeout=10)
        self.assertEqual(found.returncode, 0, found.stderr)
        self.assertIn("coswitch is a function", found.stdout)

    def test_custom_directory_with_spaces_and_apostrophe(self):
        self.dest = Path(self.home.name) / "it's my bin"
        result = self.install(COSWITCH_INSTALL_DIR=str(self.dest))
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = result.stderr.splitlines()
        hint = next(line.strip() for line in lines if line.startswith("  export PATH="))
        run = subprocess.run(["sh", "-c", hint + "; coswitch --version"],
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertIn("coswitch ", run.stdout)
        command = lines[-1].removeprefix("To set up your shell, run this in a terminal: ")
        run = subprocess.run(["sh", "-c", command.removesuffix(" init") + " --version"],
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 0, command + run.stderr)

    def test_says_the_path_line_only_where_path_lacks_the_folder(self):
        result = self.install(PATH=f"{self.tools}:{self.dest}:{RM_PATH}")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("export PATH=", result.stderr)

    def test_corruption_preserves_existing_install(self):
        self.dest.mkdir(parents=True)
        target = self.dest / "coswitch"
        target.write_text("previous install")
        (self.release / self.asset).write_bytes(b"corrupt")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("checksum", result.stderr)
        self.assertEqual(target.read_text(), "previous install")

    def test_missing_checksum_refuses_install(self):
        (self.release / "checksums.txt").write_text("")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("checksum", result.stderr)
        self.assertFalse(self.dest.exists())

    def test_failed_download_preserves_install(self):
        self.dest.mkdir(parents=True)
        target = self.dest / "coswitch"
        target.write_text("previous install")
        (self.release / self.asset).unlink()
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("could not download", result.stderr)
        self.assertEqual(target.read_text(), "previous install")

    def test_destination_failure_preserves_file(self):
        self.dest.parent.mkdir(parents=True)
        self.dest.write_text("keep")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("could not create", result.stderr)
        self.assertEqual(self.dest.read_text(), "keep")

    def assert_unchecked(self, result):
        """One sentence says nobody checked who built it, and asks nothing of the reader."""
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Its checksum matches the release. " + UNCHECKED, result.stderr)
        for word in ["gh", "attest", "verify", "GitHub", "built by", "run gh"]:
            self.assertNotRegex(result.stderr.replace(self.home.name, ""), r"\b%s\b" % word)
        self.assertFalse(self.gh_log.exists())
        self.assertTrue((self.dest / "coswitch").exists())

    def test_without_a_working_gh_claims_no_more_than_the_checksum(self):
        self.assert_unchecked(self.install())

    def test_the_command_the_docs_give_to_check_it_yourself_runs(self):
        page = (ROOT / "docs/troubleshooting.md").read_text()
        command = re.search(r"^gh attestation verify .+$", page, re.M).group(0)
        self.assertEqual(self.install().returncode, 0)
        self.stub_gh()
        run = subprocess.run(["/bin/sh", "-c", command], env=dict(PATH=str(self.tools), HOME=self.home.name),
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(self.gh_log.read_text().splitlines(),
                         ["attestation", "verify", str(self.dest / "coswitch"),
                          "--repo", "loosilo/contextswitch"])

    def test_gh_not_signed_in_is_treated_as_no_gh(self):
        self.stub_gh(signed_in=False)
        self.assert_unchecked(self.install())

    def test_gh_without_the_attestation_command_is_treated_as_no_gh(self):
        self.stub_gh(has_attestation=False)
        self.assert_unchecked(self.install())

    def test_a_gh_too_old_to_check_the_release_is_not_asked(self):
        # These have the command, and refuse a genuine release.
        for version in ["2.49.0", "2.55.0", "2.61.2", "1.14.0"]:
            with self.subTest(version):
                self.stub_gh(verifies=False, version=version)
                self.assert_unchecked(self.install())

    def test_a_newer_gh_is_asked(self):
        for version in ["2.62.0", "2.100.1", "3.0.0", "DEV"]:
            with self.subTest(version):
                self.stub_gh(version=version)
                result = self.install()
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("GitHub attests that loosilo/contextswitch built it.", result.stderr)

    def test_gh_signed_in_but_unable_to_reach_github_still_verifies_and_refuses(self):
        # The stub's `auth status` always fails, as it does offline; only `auth token` says signed in.
        self.stub_gh(verifies=False)
        self.dest.mkdir(parents=True)
        target = self.dest / "coswitch"
        target.write_text("previous install")
        result = self.install()
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertNotIn(UNCHECKED, result.stderr)
        self.assertEqual(target.read_text(), "previous install")

    def test_gh_token_is_never_printed(self):
        self.stub_gh()
        result = self.install()
        self.assertNotIn("secret-token", result.stdout + result.stderr)

    def test_with_gh_verifies_the_downloaded_file_and_names_what_was_proven(self):
        self.stub_gh()
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        args = self.gh_log.read_text().splitlines()
        self.assertEqual(args[:2], ["attestation", "verify"])
        self.assertEqual(Path(args[2]).name, self.asset)
        self.assertEqual(args[3:], ["--repo", "loosilo/contextswitch"])
        self.assertIn("Its checksum matches the release, and GitHub attests that loosilo/contextswitch built it.",
                      result.stderr)
        self.assertNotIn(UNCHECKED, result.stderr)
        self.assertTrue((self.dest / "coswitch").exists())

    def test_attestation_that_does_not_verify_installs_nothing_and_keeps_the_old_install(self):
        self.stub_gh(verifies=False)
        self.dest.mkdir(parents=True)
        target = self.dest / "coswitch"
        target.write_text("previous install")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("coswitch: gh could not verify coswitch_", result.stderr)
        self.assertTrue(all(len(line) <= 80 for line in result.stderr.splitlines()[:1]), result.stderr)
        self.assertIn("  Error: HTTP 404: Not Found (", result.stderr)
        advice = result.stderr.split("coswitch: nothing installed.\n", 1)[1]
        self.assertIn('If gh said "HTTP 404" or "no attestations found", GitHub has no record that\n'
                      "loosilo/contextswitch built this file: do not use it.\n"
                      "For any other error, check your connection and run the installer again.", advice)
        self.assertTrue(all(len(line) <= 80 for line in advice.splitlines()), advice)
        self.assertEqual(target.read_text(), "previous install")

    def test_verifies_against_github_com_whatever_host_gh_defaults_to(self):
        self.stub_gh()
        result = self.install(GH_HOST="ghe.example.com")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(Path(str(self.gh_log) + ".host").read_text(), "github.com\n")

    def test_repository_can_be_chosen_for_a_fork_or_a_test_release(self):
        self.stub_gh()
        result = self.install(COSWITCH_REPO="someone/fork")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.gh_log.read_text().splitlines()[3:], ["--repo", "someone/fork"])

    def test_second_run_over_an_existing_install_replaces_it(self):
        first = self.install()
        self.assertEqual(first.returncode, 0, first.stderr)
        before = (self.dest / "coswitch").read_bytes()
        second = self.install()
        self.assertEqual(second.returncode, 0, second.stderr)
        self.assertEqual((self.dest / "coswitch").read_bytes(), before)
        self.assertEqual([p.name for p in self.dest.iterdir()], ["coswitch"])


ONE_LINE = 'curl -fsSL https://raw.githubusercontent.com/loosilo/contextswitch/main/install.sh | sh'
BOX = ONE_LINE + ' && exec $SHELL'
ROLLBACK = BOX.replace("| sh", "| COSWITCH_VERSION=0.2.1 sh")
MAC = platform.system() == "Darwin"
QUESTION = r"\[Y/n\] $"
ADDED = 'Added. If coswitch is not found here, type: exec "$SHELL"'
CAN_SHOW_THE_NAME = "Your prompt can now show the context's name."


def curl_stand_in(release, download_base=""):
    """A curl that answers the two addresses of the box from a local folder."""
    return """#!/bin/sh
out= url=
while [ $# -gt 0 ]; do
    case "$1" in -o) out=$2; shift ;; --connect-timeout | --max-time) shift ;; -*) ;; *) url=$1 ;; esac
    shift
done
base=%s
if [ -n "$out" ] && [ -n "$base" ]; then
    case "$url" in "$base"/*) ;; *) exit 22 ;; esac
fi
file=%s/${url##*/}
[ -f "$file" ] || exit 22
if [ -n "$out" ]; then cp "$file" "$out"; else cat "$file"; fi
""" % (shlex.quote(download_base), shlex.quote(str(release)))


class OlderReleaseTest(unittest.TestCase):
    """What install.sh itself adds for a program that cannot: the script and the release are published
    minutes apart. A stand-in is the program, so only the script is tried."""

    PATH = PATH_LINE + " # added by coswitch"
    ASSETS = ["coswitch_Darwin_x86_64", "coswitch_Darwin_arm64", "coswitch_Linux_x86_64", "coswitch_Linux_aarch64"]

    def setUp(self):
        world = tempfile.TemporaryDirectory()
        self.addCleanup(world.cleanup)
        self.world = Path(world.name).resolve()
        self.home, release, self.stubs = self.world / "home", self.world / "release", self.world / "stubs"
        for folder in [self.home, release, self.stubs]:
            folder.mkdir()
        self.tmp = installer_tmp(self.home)
        isolate_mktemp(self.stubs)
        shutil.copy(ROOT / "install.sh", release)
        program = "#!/bin/sh\ncase $1 in --version) echo 'coswitch v0.2.1' ;; *) echo 'Usage: coswitch init' ;; esac\n"
        sums = ""
        for asset in self.ASSETS:
            (release / asset).write_text(program)
            sums += hashlib.sha256(program.encode()).hexdigest() + "  " + asset + "\n"
        (release / "checksums.txt").write_text(sums)
        self.stub("curl", curl_stand_in(release))
        self.stub("gh", "#!/bin/sh\nexit 1\n")

    def stub(self, name, script):
        (self.stubs / name).write_text(script)
        (self.stubs / name).chmod(0o755)

    def terminal(self, shell, mac, **extra):
        # The system the script thinks it is on, whichever runs the tests.
        system = "Darwin" if mac else "Linux"
        self.stub("uname", "#!/bin/sh\ncase $1 in -m) echo x86_64 ;; *) echo %s ;; esac\n" % system)
        # It then asks for that system's checksum tool: the one this machine has stands in.
        if not shutil.which("shasum"):
            self.stub("shasum", '#!/bin/sh\nshift 2\nexec sha256sum "$@"\n')
        if not shutil.which("sha256sum"):
            self.stub("sha256sum", '#!/bin/sh\nexec shasum -a 256 "$@"\n')
        env = {"HOME": str(self.home), "SHELL": shutil.which(shell, path="/bin:/usr/bin"), "TERM": "xterm-256color",
               "PATH": str(self.stubs) + ":" + TERMINAL_PATH, "TMPDIR": str(self.tmp),
               "NO_COLOR": "1", "LANG": "en_US.UTF-8",
               "BASH_SILENCE_DEPRECATION_WARNING": "1", "skip_global_compinit": "1",
               "https_proxy": "http://127.0.0.1:1", **extra}
        # No startup file is read, so a broken one the test laid down stops nothing.
        bare = ["-f"] if shell == "zsh" else ["--norc", "--noprofile"]
        t = Terminal([shutil.which(shell, path="/bin:/usr/bin"), *bare, "-i"], env, str(self.home), 200)
        self.addCleanup(t.close)
        return t

    def paste(self, shell, mac=False, before=None, answers=("",), **extra):
        t = self.terminal(shell, mac, **extra)
        if before:
            t.run(before)
        t.type(ONE_LINE)
        for answer in answers:
            t.expect(QUESTION)
            t.type(answer)
        t.wait_prompt()
        self.assertEqual(list(self.tmp.iterdir()), [], t.text())
        return t

    def read(self, name):
        path = self.home / name
        return path.read_text() if path.exists() else None

    def line(self, shell):
        return 'eval "$(coswitch init %s)" # added by coswitch' % shell

    def test_a_login_file_that_is_bashrc_gets_no_line_that_loads_bashrc(self):
        for link, target in [(".bash_profile", ".bashrc"), (".bashrc", ".bash_profile")]:
            with self.subTest(link + " is " + target):
                self.setUp()
                (self.home / target).write_text("# shared\n")
                (self.home / link).symlink_to(target)
                self.paste("bash", mac=True)
                self.assertEqual(self.read(target), "# shared\n" + self.PATH + "\n" + self.line("bash") + "\n")

    def test_a_link_to_nothing_gets_no_line(self):
        for shell, link, target in [("zsh", ".zshrc", "gone"), ("bash", ".bash_profile", ".bashrc")]:
            with self.subTest(link):
                self.setUp()
                (self.home / link).symlink_to(target)
                t = self.paste(shell, mac=shell == "bash", answers=())
                self.assertIn("~/%s is a link to a file that is not there." % link, t.text())
                self.assertFalse((self.home / target).exists())
                self.assertFalse((self.home / ".bashrc").exists())

    def test_a_read_only_file_changes_nothing(self):
        (self.home / ".profile").write_text("# managed\n")
        (self.home / ".profile").chmod(0o400)
        t = self.paste("bash", mac=True, answers=())
        self.assertIn("~/.profile is read-only", t.text())
        self.assertEqual(self.read(".profile"), "# managed\n")
        self.assertIsNone(self.read(".bashrc"))

    def test_a_path_typed_into_this_window_still_gets_its_line(self):
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                t = self.paste(shell, before=PATH_LINE)
                self.assertEqual(self.read(".%src" % shell), self.PATH + "\n" + self.line(shell) + "\n")
                self.assertIn(ADDED, t.text())

    def test_a_path_that_a_new_window_sets_gets_no_second_line(self):
        for name, mac, counts in [(".zshenv", False, True), (".zprofile", True, True), (".zprofile", False, False)]:
            with self.subTest(name + (" on a Mac" if mac else "")):
                self.setUp()
                (self.home / name).write_text(PATH_LINE + "\n")
                self.paste("zsh", mac=mac, before=PATH_LINE)
                self.assertEqual(self.read(".zshrc"), ("" if counts else self.PATH + "\n") + self.line("zsh") + "\n")

    def test_the_path_line_of_a_folder_of_your_own_is_one_uninstall_knows(self):
        folder = self.world / "opt"
        t = self.paste("zsh", COSWITCH_INSTALL_DIR=str(folder))
        self.assertEqual(self.read(".zshrc").splitlines()[0],
                         "export PATH='%s':\"$PATH\" # added by coswitch" % folder)
        self.assertIn(ADDED, t.text())

    def test_another_shell_hears_that_the_program_is_installed_and_where(self):
        t = self.paste("zsh", answers=(), SHELL="/usr/local/bin/fish")
        said = " ".join(t.text().split())
        self.assertIn("coswitch sets up zsh and bash, and your shell is fish, so no startup file was changed. "
                      "The program is ~/.local/bin/coswitch.", said)
        self.assertEqual([p.name for p in self.home.iterdir() if p.name.startswith(".")], [".local"])

    def test_the_install_line_works_in_other_shells(self):
        # sh, dash and tcsh read a narrower language than zsh and bash, and the line is pasted into them too.
        self.assertIn(BOX, (ROOT / "README.md").read_text())
        restart = self.world / "restart"
        executable(restart, "#!/bin/sh\necho restarted\n")
        shells = {name: shutil.which(name, path="/bin:/usr/bin") for name in ["sh", "dash", "tcsh"]}
        if MAC:  # which has all three; a Linux need not
            self.assertNotIn(None, shells.values(), shells)
        for name, shell in shells.items():
            if not shell:
                continue
            # tcsh stops at an empty $SHELL, and coswitch does not set it up.
            for value in [str(restart)] if name == "tcsh" else [str(restart), ""]:
                with self.subTest(name, SHELL=value):
                    shutil.rmtree(self.home / ".local", ignore_errors=True)
                    env = {"HOME": str(self.home), "PATH": str(self.stubs) + ":" + TERMINAL_PATH,
                           "TMPDIR": str(self.tmp), "SHELL": value, "https_proxy": "http://127.0.0.1:1"}
                    flags = ["-f"] if name == "tcsh" else []
                    run = subprocess.run([shell, *flags, "-c", BOX], env=env, stdin=subprocess.DEVNULL,
                                         capture_output=True, text=True, timeout=30, start_new_session=True)
                    self.assertEqual(run.returncode, 0, run.stdout + run.stderr)
                    self.assertEqual(run.stdout, "restarted\n" if value else "", run.stderr)
                    self.assertTrue(os.access(self.home / ".local/bin/coswitch", os.X_OK), run.stderr)
                    self.assertEqual(list(self.tmp.iterdir()), [], run.stderr)


class BoxTest(unittest.TestCase):
    """The box from the front page, pasted as it stands into real shells in an empty home.

    curl is a stand-in that answers the two addresses from a local folder. The other releases are built
    from the tags of 0.2.1, so the page and the program can be published in either order, and of 0.3.1,
    which an update starts from.
    """

    @classmethod
    def setUpClass(cls):
        cls.world = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.world.cleanup)
        world = Path(cls.world.name)
        tagged = {}
        for tag in ["v0.2.1", "v0.3.1"]:
            tagged[tag] = world / tag
            tagged[tag].mkdir()
            # CI fetches these tags. Without them these tests fail: a skipped one would pass for checked.
            archive = subprocess.run(["git", "archive", tag], cwd=ROOT, check=True, capture_output=True).stdout
            subprocess.run(["tar", "-x", "-C", str(tagged[tag])], input=archive, check=True)
        old_source = tagged["v0.2.1"]
        cls.releases = {}
        for name, source, version, installer in [
                ("new", ROOT, "v0.3.0", ROOT / "install.sh"),
                ("old program", old_source, "v0.2.1", ROOT / "install.sh"),
                ("old installer", ROOT, "v0.3.0", old_source / "install.sh"),
                ("0.3.1", tagged["v0.3.1"], "v0.3.1", tagged["v0.3.1"] / "install.sh"),
                ("update", ROOT, "v0.4.0", ROOT / "install.sh")]:
            release = world / name
            release.mkdir()
            (release / "install.sh").write_bytes(installer.read_bytes())
            subprocess.run([str(ROOT / "e2e/gobuild.sh"), str(release / ASSET),
                            "-ldflags", "-X github.com/loosilo/contextswitch/internal/cli.version=" + version,
                            "./cmd/coswitch"], cwd=source, check=True)
            (release / "checksums.txt").write_text(
                hashlib.sha256((release / ASSET).read_bytes()).hexdigest() + "  " + ASSET + "\n")
            stubs = world / (name + " stubs")
            stubs.mkdir()
            isolate_mktemp(stubs)
            (stubs / "curl").write_text(curl_stand_in(release))
            # A gh of the machine running the tests must not decide what is said.
            (stubs / "gh").write_text("#!/bin/sh\nexit 1\n")
            for stub in stubs.iterdir():
                stub.chmod(0o755)
            cls.releases[name] = stubs

    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.home = Path(home.name).resolve()
        self.tmp = installer_tmp(self.home)

    def terminal(self, shell, release="new", new_window=False, columns=80, **extra):
        env = {"HOME": str(self.home), "SHELL": shutil.which(shell, path="/bin:/usr/bin"), "TERM": "xterm-256color",
               "PATH": str(self.releases[release]) + ":" + TERMINAL_PATH,
               "TMPDIR": str(self.tmp), "NO_COLOR": "1",
               "BASH_SILENCE_DEPRECATION_WARNING": "1", "skip_global_compinit": "1", "LANG": "en_US.UTF-8",
               # Nothing here may reach the real release: a curl that is not the stand-in gets nowhere.
               "https_proxy": "http://127.0.0.1:1", **extra}
        # A Mac's terminal starts bash as a login shell, which reads another file.
        flags = ["-l"] if new_window and shell == "bash" and MAC else []
        terminal = Terminal([env["SHELL"], *flags, "-i"], env, str(self.home), columns)
        self.addCleanup(terminal.close)
        if flags:  # and puts the system's folders first on PATH, ahead of the stand-ins
            prefix = f"{self.releases[release]}:{RM_PATH}"
            terminal.run("export PATH=" + shlex.quote(prefix) + ':"$PATH"')
        return terminal

    def contents(self):
        names = [".zshrc", ".bashrc", ".bash_profile", ".bash_login", ".profile", ".config/coswitch/config.yaml"]
        return {name: (self.home / name).read_text() for name in names if (self.home / name).exists()}

    def assert_works(self, terminal, version):
        """coswitch is there by name, as the function that changes this terminal."""
        self.assertIn("coswitch " + version, terminal.run("coswitch --version"))
        self.assertRegex(terminal.run("type coswitch"), "function")

    def paste(self, shell, answers, release="new", before=None, box=BOX, **terminal):
        t = self.terminal(shell, release, **terminal)
        if before:
            t.run(before)
        t.type(box)
        questions = []
        for answer in answers:
            questions.append(t.expect(QUESTION))
            t.type(answer)
        t.wait_prompt()
        self.assertEqual(list(self.tmp.glob("installer.*")), [], t.text())
        return t, questions

    def pause_download(self, t):
        gate = self.tmp / "download-gate"
        os.mkfifo(gate)
        # The reader is open when curl prints its marker. Releasing
        # the writer during teardown also unblocks a failed test.
        gate_fd = os.open(gate, os.O_RDWR)
        self.addCleanup(os.close, gate_fd)
        curl = self.home / "curl"
        executable(curl, """#!/bin/sh
case "$*" in
    *"/$TEST_ASSET "*)
        exec 3<"$TMPDIR/download-gate"
        printf 'Download waiting\\n' >/dev/tty
        exec cat <&3
        ;;
esac
exec "$FIXTURE_CURL" "$@"
""")
        t.run("export TEST_ASSET=%s FIXTURE_CURL=%s PATH=%s:\"$PATH\"" % (
            shlex.quote(ASSET), shlex.quote(str(self.releases["new"] / "curl")), shlex.quote(str(self.home))))

    def test_interrupted_install_removes_its_work_directory(self):
        for at, shown in [("download", "Download waiting"), ("question", QUESTION)]:
            for close_window in [False, True]:
                with self.subTest(at=at, action="close window" if close_window else "ctrl-c"):
                    self.setUp()
                    t = self.terminal("zsh")
                    if at == "download":
                        self.pause_download(t)
                    t.type(BOX)
                    t.expect(shown)
                    work, = self.tmp.glob("installer.*")
                    if close_window:
                        t.hangup()
                        # The foreground job can finish its EXIT trap after the tty closes.
                        deadline = time.monotonic() + 3
                        while work.exists() and time.monotonic() < deadline:
                            time.sleep(0.02)
                    else:
                        t.interrupt()
                        t.wait_prompt()
                    self.assertFalse(work.exists(), "installer left " + str(work))
                    installed = self.home / ".local/bin"
                    self.assertEqual(list(installed.iterdir()) if installed.exists() else [],
                                     [installed / "coswitch"] if at == "question" else [])
                    self.assertEqual(self.contents(), {})

    def test_without_a_shell_variable_the_line_ends_well_and_says_what_to_type(self):
        for shell in ["zsh", "bash"]:
            for before in ["unset SHELL", "export SHELL="]:
                with self.subTest(shell + ": " + before):
                    self.setUp()
                    t = self.terminal(shell)
                    t.run(before)
                    t.type("(" + BOX + r"""); printf 'install-status=<%s>\n' "$?" """)
                    said = t.expect(r"install-status=<\d+>\n|" + QUESTION)
                    words = " ".join(said.split())
                    self.assertIn("$SHELL is not set, so no startup file was changed. For zsh, run:", words)
                    self.assertIn("SHELL=/bin/zsh ~/.local/bin/coswitch init", words)
                    self.assertIn("install-status=<0>", said)
                    self.assertNotIn("denied", said)
                    self.assertEqual(list(self.tmp.iterdir()), [], said)
                    self.assertEqual(self.contents(), {})
                    self.assertTrue(os.access(self.home / ".local/bin/coswitch", os.X_OK))

    def test_the_box_and_two_enters(self):
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                t, questions = self.paste(shell, ["", ""])
                self.assertIn(UNCHECKED, " ".join(t.text().split()))
                self.assertIn("show it in the prompt", " ".join(questions[0].split()))
                self.assertNotIn("show it in the prompt", questions[1].split("[Y/n]", 1)[1])
                self.assertEqual(t.text().count("[Y/n]"), 2, t.text())
                said = t.text()
                for name, text in self.contents().items():
                    if name.startswith(".config"):
                        continue
                    for line in text.splitlines():
                        self.assertIn(line, said.split("Added, and this terminal")[0], name + " shows before the yes")
                self.assert_works(t, "v0.3.0")
                (self.home / ".config/coswitch/config.yaml").write_text("contexts:\n  client-a:\n    API: there\n")
                new = self.terminal(shell, new_window=True)
                self.assert_works(new, "v0.3.0")
                for window in [t, new]:
                    window.run("coswitch use client-a")
                    self.assertIn("[client-a] ", window.run("echo $API"), window.text())
                # Run again: nothing is added and nothing is asked.
                before = self.contents()
                again, _ = self.paste(shell, [], new_window=True)
                self.assertIn("already present", again.text())
                self.assertNotIn(CAN_SHOW_THE_NAME, again.text())  # it is on
                self.assertNotIn("[Y/n]", again.text())
                self.assertEqual(self.contents(), before)
                # The docs' way to remove it takes every added line.
                again.run("coswitch init --uninstall")
                self.assertEqual([name for name, text in self.contents().items() if "coswitch" in text
                                  and not name.startswith(".config")], [], again.text())

    def test_no_leaves_the_startup_files_alone(self):
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                (self.home / (".%src" % shell)).write_text("# mine\n")
                before = self.contents()
                t, _ = self.paste(shell, ["n", "n"])
                self.assertIn("Nothing was added. To be asked again: ~/.local/bin/coswitch init",
                              " ".join(t.text().split()))
                self.assertEqual(self.contents(), before)
                t.type("~/.local/bin/coswitch init")  # as printed
                t.expect(QUESTION)
                t.type("")
                t.expect(QUESTION)
                t.type("")
                t.wait_prompt()
                self.assert_works(self.terminal(shell, new_window=True), "v0.3.0")

    def test_a_narrow_terminal_breaks_no_word(self):
        t, _ = self.paste("zsh", ["", ""], columns=60)
        said = " ".join(t.text().split())
        for sentence in ["Its checksum matches the release. " + UNCHECKED, "show it in the prompt:",
                         "Press + to give that work a name and say what it needs."]:
            self.assertIn(sentence, said)
        for word in ["checked.", "prompt:", "switches", "folder"]:
            self.assertRegex(t.text(), r"(?<![a-z])%s" % re.escape(word))

    def test_nothing_is_asked_in_a_ci_job_that_has_a_terminal(self):
        t = self.terminal("bash", CI="true")
        t.type(BOX)
        t.wait_prompt()
        self.assertIn(NOBODY, " ".join(t.text().split()))
        self.assertNotIn("[Y/n]", t.text())
        self.assertEqual(self.contents(), {})

    def test_the_new_installer_with_the_program_of_0_2_1(self):
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                t, questions = self.paste(shell, [""], release="old program")
                self.assert_works(t, "v0.2.1")
                for name, text in self.contents().items():
                    for line in text.splitlines():
                        self.assertIn(line, questions[0].replace("\r", ""), name + " shows before the yes")
                        self.assertTrue(line.endswith("# added by coswitch"), line)
                new = self.terminal(shell, "old program", new_window=True)
                self.assert_works(new, "v0.2.1")
                before = self.contents()
                again, _ = self.paste(shell, [], release="old program", new_window=True)
                self.assertEqual(self.contents(), before)
                # The release arrives and the box is run again. The startup files stay as they are; the new
                # program adds only the empty contexts file, and its way to remove takes every line.
                empty = {".config/coswitch/config.yaml": "contexts: {}\n"}
                after, _ = self.paste(shell, [], new_window=True)
                self.assertEqual(self.contents(), {**before, **empty})
                self.assertIn(CAN_SHOW_THE_NAME, after.text())
                self.assert_works(after, "v0.3.0")
                after.run("coswitch init --uninstall")
                # A file the older release's setup made stays, with nothing in it: nothing recorded that it was made.
                self.assertEqual(self.contents(), {**dict.fromkeys(before, ""), **empty}, after.text())

    def test_rollback_to_0_2_1_loads_the_function_with_prompt_setup(self):
        self.assertIn(ROLLBACK, (ROOT / "docs/update-remove.md").read_text())
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                t, _ = self.paste(shell, ["", ""])
                config = self.home / ".config/coswitch/config.yaml"
                config.write_text("contexts:\n  orders:\n    env: {API: orders}\n  billing:\n    env: {API: billing}\n")
                before = self.contents()
                self.assertIn("value=<orders>", t.run('export API=original; coswitch use orders && printf "value=<%s>\\n" "$API"'))
                self.assertIn("[orders] ", t.run("true"))
                self.assertIn("value=<billing>", t.run('coswitch use billing && printf "value=<%s>\\n" "$API"'))

                tools = self.home / "rollback-tools"
                tools.mkdir()
                curl = tools / "curl"
                curl.write_text(curl_stand_in(self.releases["old program"].parent / "old program",
                                             "https://github.com/loosilo/contextswitch/releases/download/v0.2.1"))
                curl.chmod(0o755)
                t.run('export PATH=%s:"$PATH"' % shlex.quote(str(tools)))
                self.assertNotIn("unknown flag", t.run(ROLLBACK))
                self.assert_works(t, "v0.2.1")
                self.assertIn("value=<orders>", t.run('coswitch back && printf "value=<%s>\\n" "$API"'))
                self.assertIn("value=<original>", t.run('coswitch off && printf "value=<%s>\\n" "$API"'))

                fresh = self.terminal(shell, "old program", new_window=True)
                self.assertNotIn("unknown flag", fresh.text())
                for window in [t, fresh]:
                    self.assert_works(window, "v0.2.1")
                    window.run("export API=original")
                    self.assertIn("value=<orders>", window.run('coswitch use orders && printf "value=<%s>\\n" "$API"'))
                    self.assertIn("value=<billing>", window.run('coswitch use billing && printf "value=<%s>\\n" "$API"'))
                    self.assertIn("value=<orders>", window.run('coswitch back && printf "value=<%s>\\n" "$API"'))
                    self.assertIn("value=<original>", window.run('coswitch off && printf "value=<%s>\\n" "$API"'))
                self.assertEqual(self.contents(), before)

    def test_an_update_from_0_3_1_holds_nothing_until_a_yes(self):
        for shell in ["zsh", "bash"]:
            for answer, told, now in [("", "Left off, and not asked again", "Hold is off: nothing waits."),
                                      ("y", "On for commits.", "Hold is on for commits")]:
                with self.subTest(shell + ": " + (answer or "Enter")):
                    self.setUp()
                    had, _ = self.paste(shell, ["", ""], release="0.3.1")
                    self.assert_works(had, "v0.3.1")
                    (self.home / ".config/coswitch/config.yaml").write_text(
                        "contexts:\n  bikes: {folder: ~/bikes, git: {email: noor@bikes.example}}\n"
                        "  ridge: {folder: ~/thesis, git: {email: noor@ridge.example}}\n")
                    # A repository in one context's folder, whose commits carry the other one's address.
                    repo = self.home / "bikes"
                    repo.mkdir()
                    for args in [["init", "-q"], ["config", "user.name", "Noor"],
                                 ["config", "user.email", "noor@ridge.example"]]:
                        subprocess.run(["git", "-C", str(repo), *args], check=True)

                    def commits():
                        return int(subprocess.run(["git", "-C", str(repo), "rev-list", "--count", "HEAD"],
                                                  check=True, capture_output=True, text=True).stdout)

                    updated, _ = self.paste(shell, [], release="update", new_window=True)
                    self.assertNotIn("[y/N]", updated.text())  # the installer asks nothing about it
                    self.assert_works(updated, "v0.4.0")
                    updated.run("cd ~/bikes && git commit -qm one --allow-empty")
                    self.assertEqual(commits(), 1, updated.text())
                    (self.home / "script").write_text("coswitch list\n")
                    self.assertNotIn("[y/N]", updated.run("sh ~/script"))
                    self.assertFalse((self.home / ".local/state/coswitch/hold-enabled").exists())

                    updated.type("coswitch list")
                    updated.expect(r"\[y/N\] $")
                    updated.type(answer)
                    updated.expect(re.escape(told))
                    updated.wait_prompt()
                    if answer:
                        updated.type("git commit -qm two --allow-empty")
                        updated.expect("don't run it")
                        time.sleep(0.3)  # a key typed ahead of the question is not its answer
                        os.write(updated.fd, b"\x1b")
                        time.sleep(0.5)
                        os.write(updated.fd, b"\x15")  # zsh leaves the held line in its editor
                        updated.wait_prompt()
                        self.assertEqual(commits(), 1, updated.text())
                    else:
                        updated.run("git commit -qm two --allow-empty")
                        self.assertEqual(commits(), 2, updated.text())

                    # Once: not in a new window, and not after the box is run over it again.
                    later = self.terminal(shell, "update", new_window=True)
                    again, _ = self.paste(shell, [], release="update", new_window=True)
                    for window in [updated, later, again]:
                        self.assertNotIn("[y/N]", window.run("coswitch list"))
                        self.assertIn(now, window.run("coswitch hold"))
                    self.assertEqual(updated.text().count("[y/N]"), 1, updated.text())

    def test_no_to_the_program_of_0_2_1_writes_nothing(self):
        t, _ = self.paste("zsh", ["n"], release="old program")
        self.assertIn("Nothing was added.", t.text())
        self.assertEqual(self.contents(), {})

    def test_the_installer_of_0_2_1_with_the_new_program(self):
        # Either box: the one on the page now, and the first of the two lines it had.
        for shell, box in [("zsh", BOX), ("bash", BOX), ("zsh", ONE_LINE), ("bash", ONE_LINE)]:
            with self.subTest(shell + ": " + box.rpartition(".sh ")[2]):
                self.setUp()
                t = self.terminal(shell, "old installer")
                t.type(box)
                t.wait_prompt()
                command = re.search(r"Run ('[^']*' init) to set up", t.text().replace("\n", "")).group(1)
                t.type(command)  # what that installer prints is the way through
                t.expect(QUESTION)
                t.type("")
                t.expect(QUESTION)
                t.type("")
                t.wait_prompt()
                new = self.terminal(shell, "old installer", new_window=True)
                self.assert_works(new, "v0.3.0")

    def test_the_two_lines_of_the_old_page_with_the_new_installer(self):
        for shell in ["zsh", "bash"]:
            for release, version, answers in [("new", "v0.3.0", ["", ""]), ("old program", "v0.2.1", [""])]:
                with self.subTest(shell + " with " + release):
                    self.setUp()
                    t, _ = self.paste(shell, answers, release, box=ONE_LINE)
                    self.assertIn(ADDED, t.text())
                    self.assertIn("not found", t.run("coswitch init"))  # the second line
                    t.run('exec "$SHELL"')
                    self.assert_works(t, version)

    def test_the_two_lines_pasted_together(self):
        t = self.terminal("zsh")
        t.type(ONE_LINE + "\rcoswitch init")
        t.expect(QUESTION)
        # The second line reaches the first question, which asks again and takes nothing for a yes.
        t.expect(r"(?s)\[Y/n\].*\[Y/n\] $")
        self.assertEqual(self.contents(), {})
        t.type("")
        t.expect(QUESTION)
        t.type("")
        t.wait_prompt()
        t.run('exec "$SHELL"')
        self.assert_works(t, "v0.3.0")

    def test_a_path_typed_into_this_window(self):
        for shell in ["zsh", "bash"]:
            for release, version, answers in [("new", "v0.3.0", ["", ""]), ("old program", "v0.2.1", [""])]:
                with self.subTest(shell + " with " + release):
                    self.setUp()
                    self.paste(shell, answers, release, before=PATH_LINE)
                    self.assert_works(self.terminal(shell, release, new_window=True), version)

    def test_a_folder_of_your_own_with_the_program_of_0_2_1(self):
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                folder = tempfile.TemporaryDirectory()
                self.addCleanup(folder.cleanup)
                where = str(Path(folder.name).resolve())
                self.paste(shell, [""], "old program", COSWITCH_INSTALL_DIR=where)
                after, _ = self.paste(shell, [], new_window=True, COSWITCH_INSTALL_DIR=where)
                after.run("coswitch init --uninstall")
                self.assertEqual([name for name, text in self.contents().items()
                                  if "coswitch" in text and not name.startswith(".config")], [], after.text())

    def test_a_hand_set_up_0_2_1_keeps_its_choices(self):
        for shell in ["zsh", "bash"]:
            with self.subTest(shell):
                self.setUp()
                program = self.home / ".local/bin/coswitch"
                program.parent.mkdir(parents=True)
                shutil.copy(self.releases["old program"].parent / "old program" / ASSET, program)
                program.chmod(0o755)
                (self.home / (".%src" % shell)).write_text(PATH_LINE + "\n")
                if shell == "bash":
                    (self.home / ".bash_profile").write_text("[ -r ~/.bashrc ] && . ~/.bashrc\n")
                old = self.terminal(shell, "old program", new_window=True)
                old.type("coswitch init")
                old.expect(QUESTION)
                old.type("")
                old.expect(r"\(Enter keeps it\): $")
                old.type("~/dotfiles/cs")
                old.wait_prompt()
                chosen = self.home / "dotfiles/cs/config.yaml"
                chosen.write_text("contexts:\n  mine:\n    API: there\n")
                link = self.home / ".config/coswitch/config.yaml"
                before = self.contents()
                t, _ = self.paste(shell, [], new_window=True)
                self.assertEqual(self.contents(), before)
                self.assertEqual(os.readlink(link), str(chosen))
                self.assert_works(t, "v0.3.0")
                # An update asks once whether to hold commits, and Enter is no.
                t.type("coswitch use mine")
                self.assertIn("Switched to mine", t.expect(r"\[y/N\] $"))
                t.type("")
                t.expect("not asked again")
                t.wait_prompt()
                # Told how to have the name in the prompt, and the command it was told works.
                self.assertIn(CAN_SHOW_THE_NAME, t.text())
                t.type("coswitch init --prompt")
                t.expect(QUESTION)
                t.type("")
                t.wait_prompt()
                named = self.terminal(shell, new_window=True)
                named.run("coswitch use mine")
                self.assertIn("[mine] ", named.run("echo $API"), named.text())
                self.assertNotIn("[y/N]", named.text())


if __name__ == "__main__":
    unittest.main(verbosity=2)
