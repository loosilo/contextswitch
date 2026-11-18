"""Exercise the installer against real binaries on a local release server."""
import functools
import hashlib
import http.server
import os
from pathlib import Path
import platform
import subprocess
import tempfile
import threading
import unittest

ROOT = Path(__file__).resolve().parents[1]


class InstallTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.world = tempfile.TemporaryDirectory()
        cls.release = Path(cls.world.name)
        cls.asset = "coswitch_" + platform.system() + "_" + platform.machine()
        subprocess.run(["go", "build", "-o", str(cls.release / cls.asset),
                        "./cmd/coswitch"], cwd=ROOT, check=True)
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
        self.dest = Path(self.home.name) / ".local/bin"
        (self.release / self.asset).write_bytes(self.binary)
        digest = hashlib.sha256(self.binary).hexdigest()
        (self.release / "checksums.txt").write_text(
            digest + "  " + self.asset + "\n")

    def install(self, **extra):
        env = dict(os.environ, HOME=self.home.name,
                   COSWITCH_RELEASE_URL="http://127.0.0.1:" + str(self.server.server_port))
        env.update(extra)
        return subprocess.run(
            ["sh", "-c", 'curl -fsSL "$COSWITCH_RELEASE_URL/install.sh" | sh'], env=env,
            capture_output=True, text=True, timeout=30)

    def test_installs_runnable_binary_and_prints_working_path_hint(self):
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertIn("Add this line to ~/.zshrc (or ~/.bashrc), above the coswitch line:",
                      result.stderr)
        hint = result.stderr.splitlines()[-1]
        self.assertEqual(hint, 'export PATH="$HOME/.local/bin:$PATH"')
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
        hint = result.stderr.splitlines()[-1]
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


if __name__ == "__main__":
    unittest.main(verbosity=2)
