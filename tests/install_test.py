"""Exercise the installer against real binaries on a local release server."""
import functools
import hashlib
import http.server
import os
from pathlib import Path
import platform
import shlex
import shutil
import subprocess
import tempfile
import threading
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]


class InstallTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.world = tempfile.TemporaryDirectory()
        cls.release = Path(cls.world.name)
        cls.asset = "coswitch_" + platform.system() + "_" + platform.machine()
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
        for name in ["XDG_CONFIG_HOME", "XDG_STATE_HOME", "ZDOTDIR", "CURL_HOME", "COSWITCH_CONFIG"]:
            os.environ.pop(name, None)
        # A PATH of its own, so a gh installed on the machine running the tests never
        # decides the result. Tests that need a gh put a stub in it.
        self.tools = Path(self.home.name) / "tools"
        self.tools.mkdir()
        for name in ["sh", "curl", "awk", "mktemp", "shasum", "sha256sum", "cp", "chmod",
                     "mv", "mkdir", "rm", "sed", "uname", "cat"]:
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
        env = dict(os.environ, HOME=self.home.name, PATH=str(self.tools),
                   COSWITCH_RELEASE_URL="http://127.0.0.1:" + str(self.server.server_port))
        env.update(extra)
        return subprocess.run(
            ["/bin/sh", "-c", 'curl -fsSL "$COSWITCH_RELEASE_URL/install.sh" | sh'], env=env,
            capture_output=True, text=True, timeout=30)

    def test_installs_runnable_binary_and_prints_working_path_hint(self):
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertIn("Add this line to ~/.zshrc (or ~/.bashrc), above the coswitch line:",
                      result.stderr)
        hints = [line for line in result.stderr.splitlines() if line.startswith("export PATH=")]
        self.assertEqual(len(hints), 1, result.stderr)
        self.assertEqual(result.stderr.splitlines()[-1],
                         "Run '" + str(self.dest / "coswitch").replace("'", "'\\''") + "' init to set up your shell, then open a new terminal and run coswitch doctor")
        hint = hints[0]
        self.assertEqual(hint, 'export PATH="$HOME/.local/bin:$PATH"')
        setup = result.stderr.splitlines()[-1].removeprefix("Run ").split(" init to set up", 1)[0] + " init"
        isolated = dict(os.environ, HOME=self.home.name, SHELL="/bin/bash",
                        COSWITCH_SHELL="", ZDOTDIR=self.home.name,
                        XDG_STATE_HOME=str(Path(self.home.name) / "state"), PATH="/usr/bin:/bin")
        before = subprocess.run(["sh", "-c", setup], env=isolated, input="y\n",
                                capture_output=True, text=True, timeout=10)
        self.assertEqual(before.returncode, 1, before.stderr)
        self.assertIn("export PATH=", before.stderr)
        self.assertFalse((Path(self.home.name) / ".bashrc").exists())
        after = subprocess.run(["sh", "-c", hint + "; " + setup], env=isolated, input="y\n",
                               capture_output=True, text=True, timeout=10)
        self.assertEqual(after.returncode, 0, after.stderr)
        self.assertIn('eval "$(coswitch init bash)" # added by coswitch',
                      (Path(self.home.name) / ".bashrc").read_text())
        run = subprocess.run(["sh", "-c", hint + "; coswitch --version"],
                             env=dict(os.environ, HOME=self.home.name),
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertIn("coswitch ", run.stdout)

    def test_custom_directory_with_spaces_and_apostrophe(self):
        self.dest = Path(self.home.name) / "it's my bin"
        result = self.install(COSWITCH_INSTALL_DIR=str(self.dest))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Add this line to ~/.zshrc (or ~/.bashrc), above the coswitch line:",
                      result.stderr)
        hints = [line for line in result.stderr.splitlines() if line.startswith("export PATH=")]
        self.assertEqual(len(hints), 1, result.stderr)
        self.assertEqual(result.stderr.splitlines()[-1],
                         "Run '" + str(self.dest / "coswitch").replace("'", "'\\''") + "' init to set up your shell, then open a new terminal and run coswitch doctor")
        hint = hints[0]
        run = subprocess.run(["sh", "-c", hint + "; coswitch --version"],
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertIn("coswitch ", run.stdout)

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

    def test_without_gh_says_what_the_checksum_proves_and_how_to_check_the_rest(self):
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("checksum verified", result.stderr)
        self.assertIn("matches the release's checksums.txt", result.stderr)
        self.assertIn("not who built it", result.stderr)
        self.assertIn("gh attestation verify %s/coswitch --repo loosilo/contextswitch" % self.dest,
                      result.stderr)

    def test_printed_verify_command_is_runnable_for_a_directory_with_spaces_and_an_apostrophe(self):
        self.dest = Path(self.home.name) / "it's my bin"
        result = self.install(COSWITCH_INSTALL_DIR=str(self.dest))
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = result.stderr.splitlines()
        self.assertEqual(lines[3], "The build was not checked. To check it, run:")
        command = lines[4]
        self.assertTrue(command.startswith("  gh attestation verify "), command)
        self.assertTrue(all(len(line) <= 80 for line in lines[1:4]), lines[1:4])
        self.stub_gh()
        run = subprocess.run(["/bin/sh", "-c", command], env=dict(PATH=str(self.tools)),
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(self.gh_log.read_text().splitlines(),
                         ["attestation", "verify", str(self.dest / "coswitch"),
                          "--repo", "loosilo/contextswitch"])

    def test_gh_not_signed_in_is_treated_as_no_gh_and_says_so(self):
        self.stub_gh(signed_in=False)
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("gh is not signed in", result.stderr)
        self.assertIn("matches the release's checksums.txt", result.stderr)
        self.assertFalse(self.gh_log.exists())

    def test_gh_without_the_attestation_command_is_treated_as_no_gh_and_says_so(self):
        self.stub_gh(has_attestation=False)
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("gh cannot run `gh attestation verify` (it needs gh 2.62 or newer)", result.stderr)
        self.assertIn("not who built it", result.stderr)
        self.assertFalse(self.gh_log.exists())

    def test_a_gh_too_old_to_check_the_release_is_not_asked_and_says_so(self):
        # These have the command, and refuse a genuine release.
        for version in ["2.49.0", "2.55.0", "2.61.2", "1.14.0"]:
            with self.subTest(version):
                self.stub_gh(verifies=False, version=version)
                result = self.install()
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("gh %s is too old to check the build (it needs 2.62 or newer)." % version, result.stderr)
                self.assertNotIn("check your connection", result.stderr)
                self.assertTrue((self.dest / "coswitch").exists())
                self.assertFalse(self.gh_log.exists())

    def test_a_newer_gh_is_asked(self):
        for version in ["2.62.0", "2.100.1", "3.0.0", "DEV"]:
            with self.subTest(version):
                self.stub_gh(version=version)
                result = self.install()
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("Verified with gh", result.stderr)

    def test_the_reason_lines_fit_80_columns_for_every_case_without_verification(self):
        cases = {"no gh": lambda: None,
                 "gh too old": lambda: self.stub_gh(version="2.55.10"),
                 "gh without the command": lambda: self.stub_gh(has_attestation=False),
                 "gh signed out": lambda: self.stub_gh(signed_in=False)}
        for name, setup in cases.items():
            with self.subTest(name):
                setup()
                result = self.install()
                self.assertEqual(result.returncode, 0, result.stderr)
                lines = result.stderr.splitlines()
                self.assertEqual(lines[3], "The build was not checked. To check it, run:")
                self.assertTrue(all(len(line) <= 80 for line in lines[1:4]), lines[1:4])
                (self.tools / "gh").unlink(missing_ok=True)

    def test_gh_signed_in_but_unable_to_reach_github_still_verifies_and_refuses(self):
        # The stub's `auth status` always fails, as it does offline; only `auth token` says signed in.
        self.stub_gh(verifies=False)
        self.dest.mkdir(parents=True)
        target = self.dest / "coswitch"
        target.write_text("previous install")
        result = self.install()
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertNotIn("not signed in", result.stderr)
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
        self.assertIn("built by loosilo/contextswitch", result.stderr)
        self.assertNotIn("not who built it", result.stderr)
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

    # init needs coswitch on PATH, which the terminal that ran the installer does not have yet.
    NEW_TERMINAL = "Then open a new terminal, so that the PATH line takes effect."

    def test_says_to_open_a_new_terminal_before_init_only_after_a_path_line(self):
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr.splitlines()[-2], self.NEW_TERMINAL, result.stderr)
        result = self.install(PATH=str(self.tools) + ":" + str(self.dest))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("new terminal, so that", result.stderr)
        self.assertNotIn("export PATH=", result.stderr)

    def as_system(self, system):
        """Make the installer see this system, with a release file for it."""
        (self.tools / "uname").write_text(
            '#!/bin/sh\nif [ "$1" = -s ]; then echo %s; else echo x86_64; fi\n' % system)
        if not (self.tools / "sha256sum").exists():  # a Mac playing Linux
            (self.tools / "sha256sum").write_text('#!/bin/sh\nexec shasum -a 256 "$@"\n')
            (self.tools / "sha256sum").chmod(0o755)
        asset = "coswitch_%s_x86_64" % system
        (self.release / asset).write_bytes(self.binary)
        (self.release / "checksums.txt").write_text(
            hashlib.sha256(self.binary).hexdigest() + "  " + asset + "\n")

    def test_bash_on_a_mac_is_told_which_login_file_must_load_bashrc(self):
        self.as_system("Darwin")
        for existing, named in [([], ".bash_profile"), ([".profile"], ".profile"),
                                ([".profile", ".bash_login"], ".bash_login")]:
            with self.subTest(existing):
                for name in existing:
                    (Path(self.home.name) / name).touch()
                result = self.install(SHELL="/bin/bash")
                self.assertEqual(result.returncode, 0, result.stderr)
                lines = result.stderr.splitlines()
                self.assertIn("A Mac's terminal starts bash with ~/%s, not ~/.bashrc." % named, lines)
                self.assertEqual(lines[-3], "[ -r ~/.bashrc ] && . ~/.bashrc", result.stderr)
                self.assertEqual(lines[-2], self.NEW_TERMINAL, result.stderr)
                self.assertTrue(lines[-1].startswith("Run "), result.stderr)
                self.assertTrue(all(len(line) <= 80 for line in lines[-5:-1]), lines)

    def test_no_login_file_advice_for_zsh_or_on_linux(self):
        for system, shell in [("Darwin", "/bin/zsh"), ("Linux", "/bin/bash"), ("Darwin", "")]:
            with self.subTest(system=system, shell=shell):
                self.as_system(system)
                result = self.install(SHELL=shell)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertNotIn("login", result.stderr)
                self.assertNotIn("terminal starts bash", result.stderr)

    def test_second_run_over_an_existing_install_replaces_it(self):
        first = self.install()
        self.assertEqual(first.returncode, 0, first.stderr)
        before = (self.dest / "coswitch").read_bytes()
        second = self.install()
        self.assertEqual(second.returncode, 0, second.stderr)
        self.assertEqual((self.dest / "coswitch").read_bytes(), before)
        self.assertEqual([p.name for p in self.dest.iterdir()], ["coswitch"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
