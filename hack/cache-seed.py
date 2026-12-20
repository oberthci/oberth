"""Merge recent cache entries, preserving metadata and complete files."""
import fcntl
import filecmp
import os
from pathlib import Path
import shutil
import sys
import tempfile
import time


def last_used(directory, directory_info, entry_info):
    # Go marks executable use on the enclosing -d directory, not its file.
    return directory_info.st_mtime if directory.name.endswith("-d") else entry_info.st_mtime


def newest_use(root, now):
    newest = float("-inf")
    for folder, _, files in os.walk(root):
        if not files:
            continue
        directory = Path(folder)
        directory_info = directory.stat()
        for name in files:
            if directory == root and name in ("README", "trim.txt"):
                continue  # Go housekeeping is not evidence of artifact reuse.
            used = last_used(directory, directory_info, (directory / name).stat())
            if used <= now:  # One time ahead of the clock must not make every real use look old.
                newest = max(newest, used)
    return newest


started = time.monotonic()
verify = '--verify' in sys.argv[1:]
build = '--build' in sys.argv[1:]
source, destination = map(Path, (arg for arg in sys.argv[1:] if arg not in ('--verify', '--build')))
# Shared readers and an exclusive writer keep pruning from racing other copies.
source_lock = os.open(source, os.O_RDONLY)
destination_lock = os.open(destination, os.O_RDONLY)
fcntl.flock(source_lock, fcntl.LOCK_SH)
fcntl.flock(destination_lock, fcntl.LOCK_EX)
if build:
    # Allow for Go's one-hour touch interval and the 90-minute own-build deadline.
    # Consider both trees so an older concurrent run cannot roll back the seed.
    now = time.time()
    cutoff = max(newest_use(source, now), newest_use(destination, now)) - 3 * 60 * 60
else:
    cutoff = time.time() - 48 * 60 * 60
copied = skipped = copied_bytes = omitted_bytes = 0
with tempfile.TemporaryDirectory(prefix=".cache-seed-", dir=destination.parent) as staging:
    temporary = Path(staging) / "entry"
    for directory, _, files in os.walk(source, topdown=False):
        directory = Path(directory)
        directory_info = directory.stat()
        target = destination / directory.relative_to(source)
        target_info = target.stat() if target.exists() else directory_info
        target.mkdir(parents=True, exist_ok=True)
        for name in files:
            original, entry = directory / name, target / name
            info = original.stat()
            used = last_used(directory, directory_info, info)
            if used < cutoff:
                skipped += 1
                omitted_bytes += info.st_size
                continue
            try:
                existing = entry.stat()
            except FileNotFoundError:
                existing = None
            if (existing is not None and existing.st_size == info.st_size
                    and (not verify or filecmp.cmp(original, entry, shallow=False))):
                if info.st_mtime_ns > existing.st_mtime_ns:
                    shutil.copystat(original, entry)
                skipped += 1
                continue
            shutil.copy2(original, temporary)
            os.replace(temporary, entry)
            copied += 1
            copied_bytes += info.st_size
        shutil.copystat(directory, target)
        if target_info.st_mtime_ns > directory_info.st_mtime_ns:
            os.utime(target, ns=(target_info.st_atime_ns, target_info.st_mtime_ns))
    # Merge first so a build's newer last-use time protects an existing seed entry.
    for directory, directories, files in os.walk(destination, topdown=False):
        directory = Path(directory)
        directory_info = directory.stat()
        for name in files:
            entry = directory / name
            used = last_used(directory, directory_info, entry.stat())
            if used < cutoff:
                entry.unlink()
        for name in directories:
            entry = directory / name
            if not any(entry.iterdir()):
                entry.rmdir()
omitted = f", MiB left out: {omitted_bytes / (1024 * 1024):.3f}" if build else ""
print(f"files copied: {copied}, files skipped: {skipped}, "
      f"MiB: {copied_bytes / (1024 * 1024):.3f}, seconds: {time.monotonic() - started:.3f}{omitted}")
