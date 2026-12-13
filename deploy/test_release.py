import contextlib
import hashlib
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import release


def sample():
    return {
        "water": b"\x7fELF\x02\x01" + bytes(12) + b"\xb7\x00",
        "assets/products/island.jpg": b"\xff\xd8\xffone",
        "assets/covers/island.jpg": b"\xff\xd8\xfftwo",
    }


def archive(files):
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w", zipfile.ZIP_DEFLATED) as bundle:
        for path, body in files.items():
            bundle.writestr(path, body)
    raw = data.getvalue()
    return raw, hashlib.sha256(raw).hexdigest()


class TestRelease(unittest.TestCase):
    def test_only_approved_files(self):
        data, digest = archive(sample())
        self.assertEqual(release.unpack(data, digest), sample())
        with self.assertRaises(ValueError):
            release.unpack(data, "0" * 64)
        for name in ("../config.yaml", "assets/products/link.png", ".env", "/water", "assets/admin.jpg"):
            with self.subTest(name=name), self.assertRaises(ValueError):
                release.unpack(*archive({**sample(), name: b"\xff\xd8\xff"}))
        with self.assertRaises(ValueError):
            release.unpack(*archive({**sample(), "water": b"not an executable"}))

    def test_only_release_command(self):
        sha = "b" * 40
        digest = "9" * 64
        self.assertTrue(release.COMMAND.fullmatch(f"publish {sha} {digest}"))
        for command in ("", "shell", f"publish {sha} {digest} extra", "publish ../ 00"):
            self.assertIsNone(release.COMMAND.fullmatch(command))

    def test_versions_and_rollback(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(release, "ROOT", Path(tmp)), \
                patch.object(release, "restart") as restart, contextlib.redirect_stdout(io.StringIO()), \
                contextlib.redirect_stderr(io.StringIO()):
            for folder in ("releases", "assets"):
                (Path(tmp) / folder).mkdir()
            current = Path(tmp) / "current"
            for n in range(7):
                release.deploy(str(n) * 40, sample())
            self.assertEqual(len(list((Path(tmp) / "releases").iterdir())), 5)
            self.assertEqual(len(list((Path(tmp) / "assets").iterdir())), 1)
            prior = current.resolve()
            self.assertTrue((current / "water").is_file())
            changed = {**sample(), "assets/covers/island.jpg": b"\xff\xd8\xffnew"}
            restart.side_effect = [RuntimeError("unhealthy"), None]
            with self.assertRaises(RuntimeError):
                release.deploy("f" * 40, changed)
            self.assertEqual(current.resolve(), prior)
            restart.assert_called_with("6" * 40, release.asset_version(sample()))
            self.assertNotEqual(release.asset_version(changed), release.asset_version(sample()))


if __name__ == "__main__":
    unittest.main()
