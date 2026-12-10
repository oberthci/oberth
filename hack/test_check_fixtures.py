"""Immutable CI inputs must yield writable fixtures under local umasks."""
import os
from pathlib import Path
import runpy
import tempfile
import unittest


writable_copytree = runpy.run_path(str(Path(__file__).with_name("tools") / "fixtures.py"))["writable_copytree"]


class WritableFixtureTests(unittest.TestCase):
    def test_read_only_source_copies_are_writable_without_changing_source(self):
        for mask in (0o002, 0o022, 0o077):
            with self.subTest(umask=oct(mask)), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                source, target = root / "source", root / "fixture"
                nested = source / "nested"
                nested.mkdir(parents=True)
                original = nested / "plan.json"
                original.write_text("reviewed input\n")
                original.chmod(0o444)
                for directory in (nested, source):
                    directory.chmod(0o555)
                previous = os.umask(mask)
                try:
                    writable_copytree(source, target)
                    self.assertEqual("reviewed input\n", (target / "nested/plan.json").read_text())
                    (target / "nested/plan.json").write_text("fixture edit\n")
                    (target / "new").mkdir()
                    (target / "nested/new").write_text("fixture addition\n")
                    self.assertEqual("reviewed input\n", original.read_text())
                    self.assertEqual(0o444, original.stat().st_mode & 0o777)
                    for directory in (nested, source):
                        self.assertEqual(0o555, directory.stat().st_mode & 0o777)
                    self.assertEqual({nested, original}, set(source.rglob("*")))
                finally:
                    os.umask(previous)
                    for directory in (source, nested):
                        directory.chmod(0o700)
