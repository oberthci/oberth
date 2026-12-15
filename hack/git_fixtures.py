"""Prepare pinned native Git fixtures before tests; verify/consume them offline."""
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import shlex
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
ZLIB_VERSION = '1.3.1'
ZLIB_FLAGS = ('--static',)
GIT_FLAGS = ('prefix=/oberth-test-git', 'gitexecdir=bin', 'RUNTIME_PREFIX=YesPlease',
             'CFLAGS=-O2', 'LDFLAGS=', *[name + '=YesPlease' for name in (
                 'NO_OPENSSL', 'NO_PERL', 'NO_PYTHON', 'NO_TCLTK', 'NO_GETTEXT',
                 'NO_CURL', 'NO_EXPAT', 'NO_LIBPCRE2', 'NO_RUST')])
TOOLS = {'CC': 'cc', 'AR': 'ar', 'RANLIB': 'ranlib', 'LD': 'ld', 'AS': 'as', 'MAKE': 'make'}
BUILD_ENV = (*TOOLS, 'CFLAGS', 'CPPFLAGS', 'LDFLAGS',
             'MAKEFLAGS', 'MFLAGS', 'CROSS_COMPILE', 'CPATH', 'C_INCLUDE_PATH',
             'LIBRARY_PATH', 'LD_LIBRARY_PATH', 'COMPILER_PATH', 'GCC_EXEC_PREFIX')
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
            'system': platform.system(), 'machine': platform.machine(),
            'zlib_version': ZLIB_VERSION, 'zlib_flags': list(ZLIB_FLAGS), 'git_flags': list(GIT_FLAGS)}


def build_environment():
    # Limit implicit Make/configure inputs to the flags recorded in the key.
    env = {name: os.environ[name] for name in BUILD_ENV if name in os.environ}
    env.update(PATH=os.environ['PATH'], LC_ALL='C')
    for name, default in TOOLS.items():
        env[name] = env.get(name) or default
    return env


def build_identity():
    tools = {}
    env = build_environment()
    for name in TOOLS:
        command = shlex.split(env[name])
        tools[name] = {'command': command,
                       'version': subprocess.check_output([*command, '--version'], text=True, env=env),
                       'executables': {word: digest(path) for word in command
                                       if (path := shutil.which(word))}}
    return {'inputs': identity(), 'tools': tools, 'libc': list(platform.libc_ver()),
            'environment': {name: os.environ.get(name) for name in BUILD_ENV}}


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
    key = hashlib.sha256(json.dumps(build_identity(), sort_keys=True).encode()).hexdigest()[:20]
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


def check(directory, expected_build=None):
    root = Path(directory).resolve()
    if not (root / 'manifest.json').is_file():
        raise ValueError('Prepared Git fixtures missing; run make prepare-git-tests before testing.')
    manifest = json.loads((root / 'manifest.json').read_text())
    expected = set(paths()) - {'manifest.json'}
    if (not isinstance(manifest, dict) or manifest.get('identity') != identity()
            or not isinstance(manifest.get('files'), dict) or set(manifest['files']) != expected
            or (expected_build is not None and manifest.get('build') != expected_build)):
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
    subprocess.run(args, cwd=cwd, check=True, stdout=sys.stderr, env=build_environment())


def prepare(directory, force=False):
    output = Path(directory).resolve()
    if output.exists():
        if not force:
            try:
                check(output, build_identity())
                for relative in paths():
                    os.utime(output / relative, None)
                print('Git fixtures: cache hit; checked manifest ' + digest(output / 'manifest.json'), file=sys.stderr)
                return output
            except (OSError, ValueError, KeyError, TypeError, struct.error, subprocess.CalledProcessError):
                print('Git fixtures: invalid cache; rebuilding', file=sys.stderr)
        shutil.rmtree(output)
    print('Git fixtures: ' + ('cold build' if force else 'cache miss') + '; building', file=sys.stderr)
    return build(output)


def stage(directory, cold=False):
    prepared = prepare(location(), force=cold)
    output = Path(directory).resolve()
    shutil.copytree(prepared, output)
    return check(output)


def build(output):
    if platform.system() != 'Linux':
        raise ValueError('Native Git fixtures require Linux.')
    before = build_identity()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='.prepare-git-', dir=output.parent) as temporary:
        work = Path(temporary)
        bundle = work / 'bundle'
        bundle.mkdir()
        archive = work / 'zlib.tar.gz'
        download('https://zlib.net/fossils/zlib-' + ZLIB_VERSION + '.tar.gz', archive, ZLIB)
        run(['tar', '-xzf', str(archive), '-C', str(work)])
        library = work / 'zlib'
        run(['./configure', *ZLIB_FLAGS, '--prefix=' + str(library)], work / ('zlib-' + ZLIB_VERSION))
        make = shlex.split(build_environment()['MAKE'])
        tool_flags = [name + '=' + build_environment()[name] for name in ('CC', 'AR', 'RANLIB', 'LD', 'AS')]
        run([*make, '-s', '-j2', 'install'], work / ('zlib-' + ZLIB_VERSION))
        for version, wanted in VERSIONS.items():
            archive = work / ('git-' + version + '.tar.gz')
            download('https://www.kernel.org/pub/software/scm/git/' + archive.name, archive, wanted)
            run(['tar', '-xzf', str(archive), '-C', str(work)])
            source = work / ('git-' + version)
            run([*make, '-s', '-j2', 'git', *tool_flags, *GIT_FLAGS, 'ZLIB_PATH=' + str(library)], source)
            run([*make, '-s', '-C', 'templates', 'NO_GETTEXT=YesPlease'], source)
            shutil.copytree(source / 'templates/blt', bundle / version / 'share/git-core/templates')
            binary = bundle / version / 'bin/git'
            binary.parent.mkdir(parents=True)
            shutil.copyfile(source / 'git', binary)
            binary.chmod(0o555)
            for name in ALIASES[1:]:
                os.link(binary, binary.parent / name)
        files = {relative: digest(bundle / relative) for relative in paths() if relative != 'manifest.json'}
        if before != build_identity():
            raise ValueError('Git fixture builder changed during preparation; prepare again.')
        (bundle / 'manifest.json').write_text(json.dumps({'identity': before['inputs'], 'build': before, 'files': files}, indent=2) + '\n')
        check(bundle)
        bundle.rename(output)
    return check(output)


if __name__ == '__main__':
    try:
        directory = location(sys.argv[2] if len(sys.argv) > 2 else None)
        if sys.argv[1] == 'prepare':
            print(prepare(directory))
        elif sys.argv[1] == 'stage':
            print(stage(directory, cold='--cold' in sys.argv[3:]))
        elif sys.argv[1] == 'check':
            print(check(directory))
        else:
            raise ValueError('Use prepare, stage or check for Git fixtures.')
    except (OSError, ValueError, KeyError, struct.error, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
