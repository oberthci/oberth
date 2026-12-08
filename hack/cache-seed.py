"""Publish public Go cache files without exposing partially copied entries."""
import os
from pathlib import Path
import shutil
import sys

source, destination, temporary = map(Path, sys.argv[1:])
try:
    for directory, _, files in os.walk(source):
        target = destination / Path(directory).relative_to(source)
        target.mkdir(parents=True, exist_ok=True)
        for name in files:
            shutil.copyfile(Path(directory) / name, temporary)
            os.replace(temporary, target / name)
finally:
    temporary.unlink(missing_ok=True)
