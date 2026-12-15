"""Bind run-local compiled checks to their complete source and build context."""
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import stat
import subprocess
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))

HANDOFF_ENV = ('CI_PREPARED', 'CI_PRODUCT', 'CI_INPUT_ROOT', 'CI_NATIVE_INVENTORY', 'CI_EXECUTOR')


def file_digest(path):
    digest = hashlib.sha256()
    with Path(path).open('rb') as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b''):
            digest.update(block)
    return digest.hexdigest()


def source(root):
    root = Path(root)
    digest = hashlib.sha256()
    for directory, folders, files in os.walk(root):
        folders[:] = sorted(name for name in folders if name != '.git')
        if any((Path(directory) / name).is_symlink() for name in folders + files if name != '.git'):
            raise ValueError('CI compilation source must not contain symbolic links')
        for name in sorted(files):
            path = Path(directory) / name
            if name == '.git':
                continue
            if not path.is_file():
                raise ValueError('CI compilation source must contain regular files')
            value = [str(path.relative_to(root)), bool(path.stat().st_mode & stat.S_IXUSR), file_digest(path)]
            digest.update(json.dumps(value, ensure_ascii=True).encode() + b'\n')
    head = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=root, text=True, timeout=30).strip()
    return {'commit': head, 'sha256': digest.hexdigest()}


def context(root, env):
    raw = subprocess.check_output(['go', 'env', '-json', 'GOVERSION', 'GOOS', 'GOARCH', 'CGO_ENABLED', 'CC', 'CXX', 'CGO_CFLAGS', 'CGO_CPPFLAGS', 'CGO_CXXFLAGS', 'CGO_LDFLAGS', 'GOEXPERIMENT', 'GOAMD64', 'GOARM64', 'GOWORK'], cwd=root, env=env, timeout=30)
    # check.sh adds its parallelism and buildvcs flags. Parallelism changes no
    # executable input; preserve the effective buildvcs value and every other flag.
    flags = shlex.split(env.get('GOFLAGS', ''))
    vcs = [flag for flag in flags if flag.startswith('-buildvcs=')]
    flags = [flag for flag in flags if not re.fullmatch(r'-p=[1-9][0-9]*', flag) and not flag.startswith('-buildvcs=')]
    flags += vcs[-1:]
    module = json.loads(subprocess.check_output(['go', 'mod', 'edit', '-json'], cwd=root, env=dict(env, GOFLAGS='', GOWORK='off'), timeout=30))
    external = any(not row['New'].get('Version') and not (Path(root) / row['New']['Path']).resolve().is_relative_to(Path(root).resolve())
                   for row in module.get('Replace') or [])
    return {'root': str(Path(root).resolve()), 'source': source(root), 'go': json.loads(raw), 'flags': flags,
            'executor': env.get('CI_EXECUTOR', ''), 'external_replacements': external}


def external_inputs(value):
    return value['external_replacements'] or any(flag.startswith(('-overlay', '-modfile')) for flag in value['flags']) or value['go']['GOWORK'] not in ('', 'off')


def publish(directory, root, env, before, rows, controller=None):
    directory = Path(directory)
    if directory.resolve().is_relative_to(Path(root).resolve()):
        raise ValueError('CI compilation artifacts must be outside the source')
    if external_inputs(before) or before != context(root, env):
        raise ValueError('CI compilation inputs changed; compile the current source again')
    files = {}
    for path in sorted(directory.rglob('*')):
        if path.is_file():
            path.chmod(0o555 if path.stat().st_mode & stat.S_IXUSR else 0o444)
            files[str(path.relative_to(directory))] = file_digest(path)
    value = {'version': 1, 'context': before, 'packages': rows, 'files': files, 'controller': controller}
    temporary = directory / 'manifest.tmp'
    temporary.write_text(json.dumps(value, indent=2) + '\n')
    temporary.chmod(0o444)
    temporary.replace(directory / 'manifest.json')


def load(directory, root, env):
    directory = Path(directory)
    value = json.loads((directory / 'manifest.json').read_text())
    if type(value['version']) is not int or value['version'] != 1:
        raise ValueError('unknown CI compilation manifest')
    if value['context']['root'] != str(Path(root).resolve()):
        return None
    # Live source/overlay edits use the existing fresh compiler path. Corrupt or
    # incomplete handed-off artifacts never turn into an implicit cache miss.
    current = context(root, env)
    if external_inputs(current) or value['context'] != current:
        return None
    return value


def test_environment(env, cwd=None):
    result = {key: value for key, value in env.items() if key not in HANDOFF_ENV}
    if cwd is None:
        return result  # go test supplies its own PWD and PATH.
    # Match cmd/go's test process environment, including nested tool selection.
    goroot = subprocess.check_output(['go', 'env', 'GOROOT'], cwd=cwd, env=result, text=True, timeout=30).strip()
    result['PWD'] = str(cwd)
    result['PATH'] = str(Path(goroot) / 'bin') + os.pathsep + result.get('PATH', '')
    return result


def copy_file(directory, value, relative, destination):
    directory, relative = Path(directory), Path(relative)
    if relative.is_absolute() or '..' in relative.parts or relative.as_posix() not in value['files']:
        raise ValueError('unbound CI compiled artifact: ' + str(relative))
    original = directory / relative
    if original.is_symlink() or not original.resolve().is_relative_to(directory.resolve()) or not original.is_file():
        raise ValueError('CI compiled artifact must be a regular file')
    destination = Path(destination)
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(original, destination)
    if file_digest(destination) != value['files'][relative.as_posix()]:
        destination.unlink()
        raise ValueError('CI compiled artifact digest differs: ' + str(relative))
    destination.chmod(0o555)
    return destination


def copy_tools(directory, value, destination):
    for name in ('oberth', 'git'):
        copy_file(directory, value, name, Path(destination) / name)
    copy_git_fixtures(directory, value, destination)


def copy_git_fixtures(directory, value, destination):
    import git_fixtures
    for relative in git_fixtures.paths():
        name = 'git-fixtures/' + relative
        copy_file(directory, value, name, Path(destination) / name)


if __name__ == '__main__':
    root = Path(__file__).resolve().parents[1]
    if sys.argv[1] == '--record':
        (Path(sys.argv[2]) / 'context.json').write_text(json.dumps(context(root, dict(os.environ))) + '\n')
        sys.exit(0)
    prepared = load(sys.argv[1], root, dict(os.environ))
    if prepared is None:
        # Native fixture pins are independent of live Go/source edits. Their
        # own builder identity is checked before tests; never fetch replacements.
        value = json.loads((Path(sys.argv[1]) / 'manifest.json').read_text())
        copy_git_fixtures(sys.argv[1], value, sys.argv[2])
        print('CI source or build inputs changed; compile this invocation privately.')
        sys.exit(3)
    copy_tools(sys.argv[1], prepared, sys.argv[2])
