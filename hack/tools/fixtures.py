"""Writable temporary fixtures copied from an immutable source checkout."""
from pathlib import Path
import shutil


def writable_copytree(source, target, **options):
    shutil.copytree(source, target, copy_function=shutil.copyfile, **options)
    root = Path(target)
    for path in [root, *(path for path in root.rglob("*") if path.is_dir())]:
        path.chmod(path.stat().st_mode | 0o700)
