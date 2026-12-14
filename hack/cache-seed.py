"""Mirror native Go cache entries, preserving metadata and complete files."""
import fcntl
import os
from pathlib import Path
import shutil
import sys
import tempfile

source, destination = map(Path, sys.argv[1:])
# Shared readers and an exclusive writer keep pruning from racing other copies.
source_lock = os.open(source, os.O_RDONLY)
destination_lock = os.open(destination, os.O_RDONLY)
fcntl.flock(source_lock, fcntl.LOCK_SH)
fcntl.flock(destination_lock, fcntl.LOCK_EX)
for stale in destination.parent.glob(".cache-seed-*"):
    if stale.is_dir() and not stale.is_symlink():
        shutil.rmtree(stale)
with tempfile.TemporaryDirectory(prefix=".cache-seed-", dir=destination.parent) as staging:
    temporary = Path(staging) / "entry"
    for directory, directories, files in os.walk(destination, topdown=False):
        original = source / Path(directory).relative_to(destination)
        for name in files:
            if not (original / name).exists():
                (Path(directory) / name).unlink()
        for name in directories:
            if not (original / name).exists():
                (Path(directory) / name).rmdir()
    for directory, _, files in os.walk(source, topdown=False):
        target = destination / Path(directory).relative_to(source)
        target.mkdir(parents=True, exist_ok=True)
        for name in files:
            shutil.copy2(Path(directory) / name, temporary)
            os.replace(temporary, target / name)
        # Go uses the directory mtime to expire cached tool executables.
        shutil.copystat(directory, target)
