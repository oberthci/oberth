"""Exercise the UI shell's sealed API/service binaries and fresh-source path."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

import ci_artifacts


class UIHandoff(unittest.TestCase):
    def fixture(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        source, compiled, tools = (root / name for name in ('source', 'compiled', 'tools'))
        for path in (source / 'hack/webui', compiled, tools, root / 'tmp'):
            path.mkdir(parents=True)
        origin = Path(__file__).resolve().parent
        for name in ('ui-check.sh', 'ci_artifacts.py', 'webui/suite-budget.sh'):
            shutil.copyfile(origin / name, source / 'hack' / name)
        (source / 'hack/gate-tools.sh').write_text('gate_tools() { return 0; }\n')
        (source / 'go.mod').write_text('module example.test/ui\n\ngo 1.26.10\n')
        (source / 'product.go').write_text('package ui\nconst Value = 1\n')
        server = '#!/bin/sh\nprintf "server %s\\n" "$0" >> "$RECEIPTS"\n'
        (compiled / 'api.test').write_text(server)
        (compiled / 'api.test').chmod(0o555)
        (compiled / 'service.test').write_text(server.replace('server ', 'fixture '))
        (compiled / 'service.test').chmod(0o555)
        go = shutil.which('go')
        programs = {
            'go': f'''import os, pathlib, sys
if sys.argv[1:3] == ['test', '-c']:
    with open(os.environ['RECEIPTS'], 'a') as log: log.write('compile\\n')
    target = pathlib.Path(sys.argv[sys.argv.index('-o')+1])
    target.write_text({server!r}); target.chmod(0o555)
else:
    os.execv({go!r}, [{go!r}, *sys.argv[1:]])
''',
            'node': '''import os, subprocess, sys
if sys.argv[1:2] == ['-p']: print(22)
else:
    subprocess.run([os.environ['OBERTH_UI_BINARY']], check=True)
    if os.environ.get('OBERTH_UI_SERVICE_BINARY'):
        subprocess.run([os.environ['OBERTH_UI_SERVICE_BINARY']], check=True)
''',
            'chromium': 'pass\n',
        }
        for name, program in programs.items():
            executable = tools / name
            executable.write_text('#!' + sys.executable + '\n' + program)
            executable.chmod(0o755)
        for args in (['init', '-q'], ['add', '.'], ['-c', 'user.name=owner', '-c', 'user.email=owner@oberth.ci', 'commit', '-qm', 'UI fixture']):
            subprocess.run(['git', *args], cwd=source, check=True, capture_output=True)
        env = dict(os.environ, PATH=str(tools) + os.pathsep + os.environ['PATH'],
                   CI_PREPARED=str(compiled), GOTMPDIR=str(root / 'tmp'),
                   RECEIPTS=str(root / 'receipts'))
        env.pop('CI_INPUT_ROOT', None)
        env.pop('CI_NATIVE_INVENTORY', None)
        before = ci_artifacts.context(source, env)
        row = {'binary': 'api.test'}
        ci_artifacts.publish(compiled, source, env, before, {'github.com/oberthci/oberth/internal/api': row,
                                                          'github.com/oberthci/oberth/internal/service': {'binary': 'service.test'}})
        return root, source, compiled, env

    def run_ui(self, root, source, env, name):
        artifacts = root / name
        result = subprocess.run(['bash', 'hack/ui-check.sh'], cwd=source,
                                env=dict(env, OBERTH_UI_ARTIFACTS=str(artifacts)),
                                capture_output=True, text=True, timeout=30)
        return result, artifacts / 'api.test'

    def test_both_ui_steps_copy_verified_private_api_binary_without_compiling(self):
        root, source, compiled, env = self.fixture()
        for name in ('ui-0', 'ui-1'):
            result, binary = self.run_ui(root, source, env, name)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
            self.assertEqual((compiled / 'api.test').read_bytes(), binary.read_bytes())
            self.assertNotEqual((compiled / 'api.test').stat().st_ino, binary.stat().st_ino)
            service = binary.parent / 'service.test'
            self.assertTrue(service.exists(), 'vendor fixture must reuse the prepared service binary')
            self.assertEqual((compiled / 'service.test').read_bytes(), service.read_bytes())
            self.assertNotEqual((compiled / 'service.test').stat().st_ino, service.stat().st_ino)
        rows = (root / 'receipts').read_text().splitlines()
        self.assertEqual(4, len(rows), rows)
        self.assertEqual(2, sum(row.startswith('server ') for row in rows), rows)
        self.assertEqual(2, sum(row.startswith('fixture ') for row in rows), rows)

    def test_changed_source_compiles_fresh_and_corrupt_binary_fails_closed(self):
        for changed in ('source', 'binary', 'service'):
            with self.subTest(changed=changed):
                root, source, compiled, env = self.fixture()
                if changed == 'source':
                    (source / 'product.go').write_text('package ui\nconst Value = 2\n')
                else:
                    corrupt = compiled / ('service.test' if changed == 'service' else 'api.test')
                    corrupt.chmod(0o755)
                    corrupt.write_text('#!/bin/sh\nexit 0\n')
                result, binary = self.run_ui(root, source, env, 'ui')
                if changed == 'source':
                    self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                    self.assertEqual('compile', (root / 'receipts').read_text().splitlines()[0])
                else:
                    self.assertNotEqual(0, result.returncode)
                    self.assertIn('artifact digest differs', result.stderr)
                    self.assertFalse((binary.parent / 'service.test' if changed == 'service' else binary).exists())
                    self.assertFalse((root / 'receipts').exists())
