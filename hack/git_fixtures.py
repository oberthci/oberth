"""Prepare pinned native Git fixtures before tests; verify/consume them offline."""
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import struct
import subprocess
import sys
import tempfile
import urllib.request

VERSIONS = {
    '2.51.0': '3d531799d2cf2cac8e294ec6e3229e07bfca60dc6c783fe69e7712738bef7283',
    '2.56.0': '826817fd3671b8565586d6d49f688298de8354ab11db829c02720e5c74b9b39f',
}
ZLIB = '9a93b2b7dfdac77ceba5a558a580e74667dd6fede4585b91eefb60f03b72df23'
ALIASES = ('git', 'git-upload-pack', 'git-receive-pack', 'git-upload-archive')
TEMPLATES = ('description', 'info/exclude', *('hooks/' + name + '.sample' for name in (
    'applypatch-msg', 'commit-msg', 'fsmonitor-watchman', 'post-update', 'pre-applypatch',
    'pre-commit', 'pre-merge-commit', 'pre-push', 'pre-rebase', 'pre-receive',
    'prepare-commit-msg', 'push-to-checkout', 'sendemail-validate', 'update')))


def digest(path):
    with Path(path).open('rb') as stream:
        value = hashlib.sha256()
        for block in iter(lambda: stream.read(1024 * 1024), b''):
            value.update(block)
    return value.hexdigest()


def identity():
    return {'git': VERSIONS, 'zlib': ZLIB, 'builder': digest(__file__),
            'system': platform.system(), 'machine': platform.machine()}


def paths():
    return ['manifest.json', *(version + '/' + name for version in VERSIONS for name in (
        *('bin/' + alias for alias in ALIASES),
        *('share/git-core/templates/' + template for template in TEMPLATES)))]


def location(value=None):
    if value or os.environ.get('OBERTH_TEST_GIT_FIXTURES'):
        return Path(value or os.environ['OBERTH_TEST_GIT_FIXTURES']).resolve()
    cache = os.environ.get('CHECK_CACHE_DIR')
    if not cache:
        cache = str(Path(subprocess.check_output(['go', 'env', 'GOCACHE'], text=True).strip()) / 'oberth-check')
    key = hashlib.sha256(json.dumps(identity(), sort_keys=True).encode()).hexdigest()[:20]
    return Path(cache).resolve() / 'git-fixtures' / key


def dynamic(path):
    data = Path(path).read_bytes()
    if len(data) < 64 or data[:4] != b'\x7fELF' or data[4] not in (1, 2) or data[5] not in (1, 2):
        return False
    endian = '<' if data[5] == 1 else '>'
    wide = data[4] == 2
    offset = struct.unpack_from(endian + ('Q' if wide else 'I'), data, 32 if wide else 28)[0]
    size, count = struct.unpack_from(endian + 'HH', data, 54 if wide else 42)
    return any(struct.unpack_from(endian + 'I', data, offset + index * size)[0] == 3 for index in range(count))


def check(directory):
    root = Path(directory).resolve()
    if not (root / 'manifest.json').is_file():
        raise ValueError('Prepared Git fixtures missing; run make prepare-git-tests before testing.')
    manifest = json.loads((root / 'manifest.json').read_text())
    expected = set(paths()) - {'manifest.json'}
    if manifest['identity'] != identity() or set(manifest['files']) != expected:
        raise ValueError('Prepared Git fixture inputs differ; run make prepare-git-tests with a fresh output.')
    for relative, wanted in manifest['files'].items():
        path = root / relative
        if path.is_symlink() or path.resolve() != path or not path.is_file() or digest(path) != wanted:
            raise ValueError('Prepared Git fixture digest differs: ' + relative)
    env = {key: value for key, value in os.environ.items() if not key.startswith('GIT_')}
    env.update(GIT_CONFIG_GLOBAL='/dev/null', GIT_CONFIG_NOSYSTEM='1', HOME='/nonexistent')
    for version in VERSIONS:
        binary = root / version / 'bin/git'
        if not dynamic(binary):
            raise ValueError('Native fault controls require a dynamic Git: ' + version)
        actual = subprocess.check_output([str(binary), '--version'], env=env, text=True).strip()
        execute = subprocess.check_output([str(binary), '--exec-path'], env=env, text=True).strip()
        if actual != 'git version ' + version or Path(execute) != binary.parent:
            raise ValueError('Prepared Git version or relocated helper path differs: ' + version)
    return root


def download(url, output, wanted):
    with urllib.request.urlopen(url, timeout=120) as response, Path(output).open('wb') as stream:
        shutil.copyfileobj(response, stream)
    if digest(output) != wanted:
        raise ValueError('Git fixture source checksum differs: ' + Path(output).name)


def run(args, cwd=None):
    subprocess.run(args, cwd=cwd, check=True, stdout=sys.stderr)


def prepare(directory):
    output = Path(directory).resolve()
    if output.exists():
        return check(output)
    if platform.system() != 'Linux':
        raise ValueError('Native Git fixtures require Linux.')
    before = identity()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='.prepare-git-', dir=output.parent) as temporary:
        work = Path(temporary)
        bundle = work / 'bundle'
        bundle.mkdir()
        archive = work / 'zlib.tar.gz'
        download('https://zlib.net/fossils/zlib-1.3.1.tar.gz', archive, ZLIB)
        run(['tar', '-xzf', str(archive), '-C', str(work)])
        library = work / 'zlib'
        run(['./configure', '--static', '--prefix=' + str(library)], work / 'zlib-1.3.1')
        run(['make', '-s', '-j2', 'install'], work / 'zlib-1.3.1')
        for version, wanted in VERSIONS.items():
            archive = work / ('git-' + version + '.tar.gz')
            download('https://www.kernel.org/pub/software/scm/git/' + archive.name, archive, wanted)
            run(['tar', '-xzf', str(archive), '-C', str(work)])
            source = work / ('git-' + version)
            run(['make', '-s', '-j2', 'git', 'prefix=/oberth-test-git',
                 'gitexecdir=bin', 'RUNTIME_PREFIX=YesPlease',
                 'ZLIB_PATH=' + str(library), 'CFLAGS=-O2', 'LDFLAGS=',
                 *[name + '=YesPlease' for name in ('NO_OPENSSL', 'NO_PERL', 'NO_PYTHON',
                    'NO_TCLTK', 'NO_GETTEXT', 'NO_CURL', 'NO_EXPAT', 'NO_LIBPCRE2', 'NO_RUST')]], source)
            run(['make', '-s', '-C', 'templates', 'NO_GETTEXT=YesPlease'], source)
            shutil.copytree(source / 'templates/blt', bundle / version / 'share/git-core/templates')
            binary = bundle / version / 'bin/git'
            binary.parent.mkdir(parents=True)
            shutil.copyfile(source / 'git', binary)
            binary.chmod(0o555)
            for name in ALIASES[1:]:
                os.link(binary, binary.parent / name)
        files = {relative: digest(bundle / relative) for relative in paths() if relative != 'manifest.json'}
        if before != identity():
            raise ValueError('Git fixture builder changed during preparation; prepare again.')
        (bundle / 'manifest.json').write_text(json.dumps({'identity': before, 'files': files}, indent=2) + '\n')
        check(bundle)
        bundle.rename(output)
    return check(output)


if __name__ == '__main__':
    try:
        directory = location(sys.argv[2] if len(sys.argv) > 2 else None)
        if sys.argv[1] == 'prepare':
            print(prepare(directory))
        elif sys.argv[1] == 'check':
            print(check(directory))
        else:
            raise ValueError('Use prepare or check for Git fixtures.')
    except (OSError, ValueError, KeyError, struct.error, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
