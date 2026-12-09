"""Run every browser-independent UI unit file, including newly added files."""
from pathlib import Path
import subprocess
import sys


def main():
    files = sorted(Path(__file__).parent.glob('*unit.mjs'))
    if not files:
        raise SystemExit('webui-unit: no unit files found')
    failed = False
    for path in files:
        print('RUN [webui-unit] ' + path.name, flush=True)
        failed |= subprocess.run(['node', '--test', str(path)], check=False).returncode != 0
    return int(failed)


if __name__ == '__main__':
    sys.exit(main())
