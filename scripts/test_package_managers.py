"""Offline regression tests for unsafe package-manager update inputs."""

import contextlib
import copy
import hashlib
import io
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch


UPDATER = runpy.run_path(str(Path(__file__).with_name("update-package-managers.py")))
ARCHIVES = UPDATER["ARCHIVES"]
VERSION = "0.6.0"
BASE = f"{UPDATER['HOMEPAGE']}/releases/download/v{VERSION}"


def manifest_text():
    return "".join(f"{'a' * 64}  {name}\n" for name in ARCHIVES)


def release_metadata():
    return {
        "tag_name": f"v{VERSION}", "draft": False, "prerelease": False,
        "assets": [{"name": name, "browser_download_url": f"{BASE}/{name}"}
                   for name in (*ARCHIVES, "SHA256SUMS.txt")],
    }


class PackageManagerInputs(unittest.TestCase):
    def test_exact_stable_version_only(self):
        validate = UPDATER["stable_version"]
        self.assertEqual(validate("v0.6.0"), VERSION)
        self.assertEqual(validate(VERSION), VERSION)
        for value in ("latest", "v0.06.0", "0.6", "0.6.0-rc.1", "0.6.0+build", "0.6.0\n", "../0.6.0"):
            with self.subTest(value=value), self.assertRaises(ValueError):
                validate(value)

    def test_strict_complete_checksums(self):
        parse = UPDATER["parse_checksums"]
        self.assertEqual(set(parse(manifest_text())), set(ARCHIVES))
        duplicate = f"{'b' * 64}  {ARCHIVES[0]}\n"
        for text in (
            manifest_text() + duplicate,
            manifest_text() + manifest_text().splitlines(keepends=True)[0],
            "".join(manifest_text().splitlines(keepends=True)[1:]),
            manifest_text().replace("a" * 64, "a" * 63, 1),
            manifest_text().replace("a" * 64, "g" * 64, 1),
            manifest_text().replace(ARCHIVES[0], "../" + ARCHIVES[0]),
            manifest_text() + "\n",
            "",
        ):
            with self.subTest(text=text), self.assertRaises(ValueError):
                parse(text)

    def test_release_must_match_published_exact_tag(self):
        validate = UPDATER["validate_release"]
        self.assertEqual(len(validate(release_metadata(), VERSION)), 5)
        for field, value in (("draft", True), ("prerelease", True), ("tag_name", "v0.7.0")):
            metadata = release_metadata()
            metadata[field] = value
            with self.subTest(field=field), self.assertRaises(ValueError):
                validate(metadata, VERSION)
        for mutation in ("missing", "duplicate", "foreign-url"):
            metadata = release_metadata()
            if mutation == "missing":
                metadata["assets"].pop()
            elif mutation == "duplicate":
                metadata["assets"].append(copy.deepcopy(metadata["assets"][0]))
            else:
                metadata["assets"][0]["browser_download_url"] = "https://example.com/package.tar.gz"
            with self.subTest(mutation=mutation), self.assertRaises(ValueError):
                validate(metadata, VERSION)

    def test_download_and_api_hashes_must_agree(self):
        verify = UPDATER["verify_digest"]
        asset = {"name": ARCHIVES[0], "digest": "sha256:" + "a" * 64}
        verify(asset, "a" * 64, "a" * 64)
        with self.assertRaisesRegex(ValueError, "SHA-256 mismatch"):
            verify(asset, "b" * 64, "a" * 64)
        with self.assertRaisesRegex(ValueError, "API digest mismatch"):
            verify(asset, "b" * 64, "b" * 64)

    def test_bad_download_preserves_both_definitions(self):
        metadata = release_metadata()
        checksums = manifest_text().encode("ascii")
        responses = [io.BytesIO(json.dumps(metadata).encode()), io.BytesIO(checksums), io.BytesIO(b"corrupt archive")]
        globals_ = UPDATER["main"].__globals__
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name in ("Formula/umlgen.rb", "bucket/umlgen.json"):
                (root / name).parent.mkdir()
                (root / name).write_text("original", encoding="utf-8")
            with patch.dict(globals_, request=lambda *args, **kwargs: responses.pop(0)), patch(
                "sys.argv", ["update-package-managers.py", "--version", VERSION, "--output-dir", directory]
            ), self.assertRaises(SystemExit) as result:
                UPDATER["main"]()
            self.assertEqual(result.exception.code, 1)
            for name in ("Formula/umlgen.rb", "bucket/umlgen.json"):
                self.assertEqual((root / name).read_text(encoding="utf-8"), "original")

    def test_manifest_digest_is_verified_before_archive_download(self):
        metadata = release_metadata()
        metadata["assets"][-1]["digest"] = "sha256:" + "0" * 64
        responses = [io.BytesIO(json.dumps(metadata).encode()), io.BytesIO(manifest_text().encode())]
        with patch.dict(UPDATER["released_checksums"].__globals__, request=lambda *args, **kwargs: responses.pop(0)):
            with self.assertRaisesRegex(ValueError, "API digest mismatch"):
                UPDATER["released_checksums"](VERSION)
        self.assertEqual(responses, [])

    def test_workflow_pin_changes_only_the_default_cli_and_its_digest(self):
        pin = UPDATER["pinned_workflow"]
        workflow = (Path(__file__).resolve().parents[1] / UPDATER["WORKFLOW"]).read_text(encoding="utf-8")
        digest = "c" * 64
        updated = pin(workflow, "9.8.7", digest)
        before, after = workflow.splitlines(), updated.splitlines()
        self.assertEqual(len(before), len(after))
        self.assertEqual(
            [new.strip() for old, new in zip(before, after) if old != new],
            ["default: v9.8.7", "PINNED_UMLGEN_VERSION: v9.8.7", f"PINNED_UMLGEN_SHA256: {digest}"],
        )
        self.assertEqual(pin(updated, "9.8.7", digest), updated)
        for broken in (
            workflow.replace("PINNED_UMLGEN_SHA256", "OTHER_SHA256"),
            workflow.replace("      umlgen-version:", "      cli-version:"),
            workflow + "          PINNED_UMLGEN_VERSION: v0.0.0\n",
        ):
            with self.subTest(broken=broken[-60:]), self.assertRaises(ValueError):
                pin(broken, "9.8.7", digest)

    def test_verified_archives_decide_definitions_and_workflow_pin(self):
        archives = {name: f"bytes of {name}".encode() for name in ARCHIVES}
        hashes = {name: hashlib.sha256(data).hexdigest() for name, data in archives.items()}
        manifest = "".join(f"{hashes[name]}  {name}\n" for name in ARCHIVES).encode()
        linux = UPDATER["LINUX_ARCHIVE"]
        globals_ = UPDATER["main"].__globals__

        def run(directory, *flags, replace=None):
            responses = [io.BytesIO(json.dumps(release_metadata()).encode()), io.BytesIO(manifest)]
            responses += [io.BytesIO((replace or {}).get(name, archives[name])) for name in ARCHIVES]
            with patch.dict(globals_, request=lambda *args, **kwargs: responses.pop(0)), patch(
                "sys.argv", ["update-package-managers.py", "--version", VERSION, "--output-dir", directory, *flags]
            ), contextlib.redirect_stdout(io.StringIO()):
                try:
                    UPDATER["main"]()
                except SystemExit as result:
                    return result.code
            return 0

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            # Every archive, including the one the workflow downloads, is read before anything is written.
            self.assertEqual(run(directory, replace={linux: b"other bytes"}), 1)
            self.assertEqual(list(root.iterdir()), [])

            self.assertEqual(run(directory), 0)
            workflow = (root / UPDATER["WORKFLOW"]).read_text(encoding="utf-8")
            self.assertIn(f"        default: v{VERSION}\n", workflow)
            self.assertIn(f"PINNED_UMLGEN_VERSION: v{VERSION}\n", workflow)
            self.assertIn(f"PINNED_UMLGEN_SHA256: {hashes[linux]}\n", workflow)
            self.assertIn(hashes["umlgen-darwin-arm64.tar.gz"], (root / "Formula/umlgen.rb").read_text(encoding="utf-8"))
            self.assertIn(hashes["umlgen-windows-amd64.zip"], (root / "bucket/umlgen.json").read_text(encoding="utf-8"))
            self.assertEqual(run(directory, "--check"), 0)

            (root / UPDATER["WORKFLOW"]).write_text(workflow.replace(hashes[linux], "0" * 64), encoding="utf-8")
            self.assertEqual(run(directory, "--check"), 1)

    def test_descriptions_name_no_language_set(self):
        description = UPDATER["DESCRIPTION"]
        files = UPDATER["definitions"](VERSION, {name: "a" * 64 for name in ARCHIVES})
        self.assertIn(f'  desc "{description}"\n', files["Formula/umlgen.rb"])
        self.assertEqual(json.loads(files["bucket/umlgen.json"])["description"], description)
        for text in files.values():
            self.assertNotIn("Java and Go", text)


if __name__ == "__main__":
    unittest.main()
