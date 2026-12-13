"""Exercise the browser task's written shell with private, explicit tool fixtures."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


class BrowserExecutor(unittest.TestCase):
    def fixture(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        checkout, tools, scratch = root / 'source', root / 'bin', root / 'scratch'
        (checkout / 'hack/base-image').mkdir(parents=True)
        tools.mkdir()
        scratch.mkdir()
        source = Path(__file__).resolve().parent
        for name in ('browser-ci.sh', 'ci-inputs.sh', 'gate-tools.sh', 'gate-pins', 'check-group.sh'):
            shutil.copyfile(source / name, checkout / 'hack' / name)
        (checkout / 'hack/base-image/check.sh').write_text('#!/bin/bash\nexit 0\n')
        (checkout / 'hack/browser-fonts.sh').write_text('#!/bin/bash\n[[ ${BROKEN:-} != fonts ]] || exit 29\nprintf \"%s/fonts.conf\\n\" \"$1\"\n')
        (checkout / 'hack/ui-check.sh').write_text('#!/bin/bash\nprintf "ui %s %s\\n" "$OBERTH_UI_ARTIFACTS" "$*" >> "$RECEIPTS"\n[[ ,${BROKEN:-}, != *,ui,* ]] || exit 31\n')
        for name in ('bash', 'dirname', 'mkdir', 'chmod', 'mktemp', 'find'):
            (tools / name).symlink_to(shutil.which(name))
        for name, body in {
            'node': 'exit 0',
            'google-chrome-stable': 'exit 0',
            'go': '''if [[ $* == 'env GOVERSION' ]]; then echo go1.26.10; exit; fi
printf 'build %s\n' "$OBERTH_CLI" >> "$RECEIPTS"
[[ ,${BROKEN:-}, != *,compile,* ]] || exit 19
printf 'fresh product' > "$OBERTH_CLI"''',
            'python3': '''printf 'python %s\n' "$*" >> "$RECEIPTS"
case "$*" in
 *check_go.py*) [[ ,${BROKEN:-}, != *,tests,* ]] || exit 23 ;;
 *) [[ ,${BROKEN:-}, != *,units,* ]] || exit 37 ;;
esac''',
        }.items():
            executable = tools / name
            executable.write_text('#!/bin/bash\n' + body + '\n')
            executable.chmod(0o700)
        env = dict(os.environ, PATH=str(tools), GOTMPDIR=str(scratch), RECEIPTS=str(root / 'receipts'), RELEASE_BASE=str(root / 'base'))
        return root, checkout, tools, scratch, env

    def run_task(self, checkout, env, part='go'):
        return subprocess.run(['/bin/bash', 'hack/browser-ci.sh'], cwd=checkout, env=env | {'BROWSER_PART': part}, capture_output=True, text=True, timeout=30)

    def test_missing_tool_and_failed_compile_or_test_never_pass(self):
        for broken, code in (('node', 1), ('google-chrome-stable', 1), ('compile', 19), ('tests', 23), ('fonts', 29), ('units', 37), ('ui', 31)):
            with self.subTest(broken=broken):
                root, checkout, tools, scratch, env = self.fixture()
                if broken in ('node', 'google-chrome-stable'):
                    (tools / broken).unlink()
                else:
                    env['BROKEN'] = broken
                result = self.run_task(checkout, env, 'ui-0' if broken == 'ui' else 'go')
                self.assertEqual(code, result.returncode, result.stdout + result.stderr)
                self.assertFalse(list(scratch.glob('browser-tests.*')))

    def test_independent_checks_all_run_and_report_all_failures(self):
        root, checkout, tools, scratch, env = self.fixture()
        env['BROKEN'] = 'compile,tests,units'
        result = self.run_task(checkout, env)
        self.assertEqual(19, result.returncode, result.stdout + result.stderr)
        for failure in ('product(19)', 'browser-go(23)', 'browser-units(37)'):
            self.assertIn(failure, result.stderr)
        rows = (root / 'receipts').read_text().splitlines()
        self.assertTrue(any(row.startswith('build ') for row in rows), rows)
        self.assertIn('python -I hack/check_go.py --ci-shard browser', rows)
        self.assertIn('python -I -m unittest discover -s hack -p test_ui.py', rows)
        self.assertFalse(any(row.startswith('ui ') for row in rows), rows)

    def test_invocations_build_privately_and_both_ui_halves_have_distinct_artifacts(self):
        root, checkout, tools, scratch, env = self.fixture()
        for part in ('go', 'go', 'ui-0', 'ui-1'):
            result = self.run_task(checkout, env, part)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        rows = (root / 'receipts').read_text().splitlines()
        builds = [row for row in rows if row.startswith('build ')]
        self.assertEqual(4, len(set(builds)), rows)
        self.assertEqual(2, rows.count('python -I hack/check_go.py --ci-shard browser'), rows)
        self.assertEqual(2, rows.count('python -I -m unittest discover -s hack -p test_ui.py'), rows)
        ui = [row for row in rows if row.startswith('ui ')]
        self.assertEqual(2, len(ui), rows)
        self.assertTrue(ui[0].endswith(' --shard=0'), rows)
        self.assertTrue(ui[1].endswith(' --shard=1'), rows)
        self.assertNotEqual(ui[0].split()[1], ui[1].split()[1], 'UI half artifacts must be isolated')
        self.assertFalse(list(scratch.glob('browser-tests.*')))

    def test_failed_ui_half_keeps_product_and_browser_failure_statuses(self):
        root, checkout, tools, scratch, env = self.fixture()
        env['BROKEN'] = 'compile,ui'
        result = self.run_task(checkout, env, 'ui-1')
        self.assertEqual(19, result.returncode)
        for failure in ('product(19)', 'browser-ui(31)'):
            self.assertIn(failure, result.stderr)

class BrowserFonts(unittest.TestCase):
    def fixture(self):
        import hashlib
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        checkout, tools = root / 'source', root / 'bin'
        (checkout / 'hack').mkdir(parents=True)
        tools.mkdir()
        for name in ('browser-fonts.sh', 'browser-fonts.py'):
            shutil.copyfile(Path(__file__).with_name(name), checkout / 'hack' / name)
        payload = root / 'fixture.deb'
        payload.write_bytes(b'checksum-pinned font archive\n')
        import io
        import tarfile
        data = root / 'data.tar'
        with tarfile.open(data, 'w') as archive:
            member = tarfile.TarInfo('./usr/share/fonts/NimbusSans-Regular.otf')
            member.size = 4
            archive.addfile(member, io.BytesIO(b'font'))
            link = tarfile.TarInfo('./usr/share/fonts/NimbusSans-Escape.otf')
            link.type = tarfile.SYMTYPE
            link.linkname = '/outside/font'
            archive.addfile(link)
            target = tarfile.TarInfo('/outside/font')
            target.size = 4
            archive.addfile(target, io.BytesIO(b'link'))
        data.write_bytes(data.read_bytes() + b"\0" * (2 * 1024 * 1024))
        digest = hashlib.sha256(payload.read_bytes()).hexdigest()
        (checkout / 'hack/browser-fonts.lock').write_text(digest + ' https://fonts.example/fixture.deb\n')
        for name in ('bash', 'dirname', 'mkdir', 'cat'):
            (tools / name).symlink_to(shutil.which(name))
        (tools / 'python3').symlink_to(sys.executable)
        for name, body in {
            'curl': '''while [[ $# != 0 ]]; do
if [[ $1 == --output ]]; then cat "$FONT_FIXTURE" > "$2"; exit; fi
shift
done
exit 3''',
            'dpkg-deb': '''[[ $1 == --fsys-tarfile ]] || exit 4
printf extracted > "$EXTRACTION"
cat "$FONT_TAR"''',
        }.items():
            executable = tools / name
            executable.write_text('#!/bin/bash\n' + body + '\n')
            executable.chmod(0o700)
        env = dict(os.environ, PATH=str(tools), FONT_FIXTURE=str(payload), FONT_TAR=str(data), EXTRACTION=str(root / 'extracted'))
        return root, checkout, payload, env

    def test_checksum_is_required_before_any_font_extraction(self):
        for corrupt in (False, True):
            with self.subTest(corrupt=corrupt):
                root, checkout, payload, env = self.fixture()
                if corrupt:
                    payload.write_bytes(b'unreviewed font archive\n')
                result = subprocess.run(['/bin/bash', 'hack/browser-fonts.sh', str(root / 'fonts')], cwd=checkout, env=env, text=True, capture_output=True, timeout=30)
                self.assertEqual(1 if corrupt else 0, result.returncode, result.stdout + result.stderr)
                self.assertEqual(not corrupt, (root / 'extracted').exists())
                if corrupt:
                    self.assertIn('Font archive checksum differs.', result.stderr)
                else:
                    config = Path(result.stdout.strip())
                    self.assertEqual(root / 'fonts/fonts.conf', config)
                    self.assertIn(str(root / 'fonts/data'), config.read_text())
                    self.assertIn(str(root / 'fonts/cache'), config.read_text())
                    self.assertEqual(b'font', (root / 'fonts/data/NimbusSans-Regular.otf').read_bytes())
                    self.assertFalse((root / 'fonts/data/NimbusSans-Escape.otf').exists())
