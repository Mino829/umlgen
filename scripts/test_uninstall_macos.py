"""Offline regression tests for the macOS uninstaller's ~/.zprofile edits."""

import os
from pathlib import Path
import stat
import subprocess
import tempfile
import unittest


UNINSTALLER = Path(__file__).with_name("uninstall-macos.sh")
MARKER = "# Added by umlgen installer"


def path_line(directory):
    return f'export PATH="{directory}:$PATH"'


class MacOSUninstallerProfile(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="umlgen-uninstall-test-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.home = self.root / "home"
        self.home.mkdir()
        self.profile = self.home / ".zprofile"

    def uninstall(self, install_dir):
        environment = {**os.environ, "HOME": str(self.home), "TMPDIR": str(self.root)}
        result = subprocess.run(["bash", str(UNINSTALLER), "--install-dir", str(install_dir)],
                                env=environment, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout

    def test_symlinked_profile_keeps_link_mode_and_other_install_dirs(self):
        removed, kept = self.root / "removed", self.root / "kept"
        removed.mkdir()
        (removed / "umlgen").write_text("binary")
        dotfiles = self.root / "dotfiles"
        dotfiles.mkdir()
        target = dotfiles / "zprofile"
        target.write_text("\n".join([
            "export EDITOR=vim", "", MARKER, path_line(kept), "", MARKER, path_line(removed),
            "# Added by umlgen installer, kept: not directly above a matching line", MARKER, "",
            path_line(removed), MARKER, "",
        ]))
        target.chmod(0o640)
        self.profile.symlink_to(target)

        output = self.uninstall(removed)

        self.assertTrue(self.profile.is_symlink())
        self.assertEqual(stat.S_IMODE(target.stat().st_mode), 0o640)
        self.assertEqual(target.read_text(), "\n".join([
            "export EDITOR=vim", "", MARKER, path_line(kept), "",
            "# Added by umlgen installer, kept: not directly above a matching line", MARKER, "",
            MARKER, "",
        ]))
        self.assertFalse((removed / "umlgen").exists())
        self.assertIn(f"Removed umlgen from: {removed / 'umlgen'}", output)
        self.assertIn(f"Removed {removed} from PATH in: {self.profile}", output)

    def test_profile_without_matching_line_is_not_rewritten(self):
        other = self.root / "other"
        content = f"export EDITOR=vim\n{MARKER}\n{path_line(other)}\n{MARKER}\n"
        self.profile.write_text(content)
        # Read-only: any rewrite fails or replaces the file with another mode.
        self.profile.chmod(0o444)
        inode = self.profile.stat().st_ino

        output = self.uninstall(self.root / "missing")

        self.assertEqual(self.profile.read_text(), content)
        self.assertEqual(self.profile.stat().st_ino, inode)
        self.assertEqual(stat.S_IMODE(self.profile.stat().st_mode), 0o444)
        self.assertIn("umlgen was not found at:", output)
        self.assertNotIn("Removed", output)
        self.assertNotIn("refresh PATH", output)


if __name__ == "__main__":
    unittest.main()
