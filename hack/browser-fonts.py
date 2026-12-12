"""Copy only regular font data from a verified package's streamed data archive."""
from pathlib import Path
import hashlib
import shutil
import subprocess
import sys
import tarfile


def extract(package, directory, expected):
    digest = hashlib.sha256()
    with package.open("rb") as source:
        for block in iter(lambda: source.read(64 * 1024), b""):
            digest.update(block)
    if digest.hexdigest() != expected:
        raise ValueError("Font archive checksum differs.")
    directory.mkdir(parents=True, exist_ok=True)
    process = subprocess.Popen(['dpkg-deb', '--fsys-tarfile', str(package)], stdout=subprocess.PIPE)
    copied = 0
    try:
        with tarfile.open(fileobj=process.stdout, mode='r|') as archive:
            for member in archive:
                name = Path(member.name).name
                if not member.isfile() or not name.startswith(('NimbusSans-', 'NotoMono-', 'LiberationSans-', 'LiberationMono-')) or not name.endswith(('.ttf', '.otf')):
                    continue
                if not 0 < member.size <= 4 * 1024 * 1024 or copied >= 32:
                    raise ValueError('font data exceeds its fixture bound')
                with archive.extractfile(member) as source, (directory / name).open('xb') as target:
                    shutil.copyfileobj(source, target, 64 * 1024)
                copied += 1
        while process.stdout.read(64 * 1024):
            pass
    except BaseException:
        process.kill()
        raise
    finally:
        process.stdout.close()
        status = process.wait()
    if status or not copied:
        raise ValueError('verified package did not supply regular font data')


if __name__ == '__main__':
    extract(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3])
