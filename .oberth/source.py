"""Give tests ordinary checkout modes without changing delivered snapshot inodes."""
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile


def writable(path):
    try:
        info = path.lstat()
    except FileNotFoundError:
        return
    if not stat.S_ISREG(info.st_mode) or info.st_mode & stat.S_IWUSR:
        return
    descriptor, temporary = tempfile.mkstemp(prefix=".checkout-", dir=path.parent)
    os.close(descriptor)
    try:
        shutil.copyfile(path, temporary)
        os.chmod(temporary, stat.S_IMODE(info.st_mode) | stat.S_IWUSR)
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def main():
    for name in subprocess.check_output(["git", "ls-files", "-z"]).split(b"\0"):
        if name:
            writable(Path(os.fsdecode(name)))


if __name__ == "__main__":
    main()
