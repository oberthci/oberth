"""Package selection follows imports even when test text does not match."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from rw_gate import packages


class PackageDependencies(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.write('go.mod', 'module example.test/gate\n\ngo 1.26.10\n')
        for args in (('init', '-q'), ('config', 'user.name', 'Fixture'),
                     ('config', 'user.email', 'fixture@example.test')):
            self.git(*args)

    def git(self, *args):
        return subprocess.check_output(['git', *args], cwd=self.root, text=True)

    def write(self, name, body):
        target = self.root / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(body)

    def commit(self):
        self.git('add', '.')
        self.git('commit', '-qm', 'Fixture')
        return self.git('rev-parse', 'HEAD').strip()

    def test_changed_message_selects_whole_transitive_test_consumer(self):
        self.write('source/message.go', 'package source\nfunc Message() string { return "old refusal" }\n')
        self.write('middle/message.go', 'package middle\nimport "example.test/gate/source"\nfunc Message() string { return source.Message() }\n')
        self.write('observer/message_test.go', '''package observer_test
import (
    "testing"
    "example.test/gate/middle"
)
func TestMessage(t *testing.T) {
    if middle.Message() != "old " + "refusal" { t.Fatal(middle.Message()) }
}
func TestUnrelated(t *testing.T) { t.Log("also runs") }
''')
        self.write('unrelated/a.go', 'package unrelated\n')
        base = self.commit()
        self.write('source/message.go', 'package source\nfunc Message() string { return "new refusal" }\n')
        self.commit()
        selected = packages(self.root, base)
        self.assertEqual(['./middle', './observer', './source'], selected)
        # The selected whole consumer package actually catches the changed message.
        result = subprocess.run(['go', 'test', '-v', '-count=1', './observer'], cwd=self.root,
                                env=dict(os.environ, GOTOOLCHAIN='local'), text=True,
                                capture_output=True, timeout=60)
        self.assertNotEqual(0, result.returncode)
        self.assertIn('--- FAIL: TestMessage', result.stdout)
        self.assertIn('--- PASS: TestUnrelated', result.stdout)

    def test_deleted_package_still_selects_its_importers(self):
        self.write('source/a.go', 'package source\nconst Value = 1\n')
        self.write('consumer/a.go', 'package consumer\nimport "example.test/gate/source"\nconst Value = source.Value\n')
        base = self.commit()
        self.git('rm', 'source/a.go')
        self.commit()
        self.assertEqual(['./consumer'], packages(self.root, base))

    def test_fixed_risk_packages_run_even_for_documentation(self):
        for name in ('argojob', 'service', 'store', 'api', 'app', 'stateport', 'stateport/fake', 'stateport/contracttest'):
            self.write(f'internal/{name}/a.go', 'package fixture\n')
        base = self.commit()
        self.write('README.md', 'documentation only\n')
        self.commit()
        self.assertEqual(['./internal/' + name for name in
                          ('api', 'app', 'argojob', 'service', 'stateport', 'stateport/contracttest', 'stateport/fake', 'store')],
                         packages(self.root, base))

    def test_editing_test_assertions_keeps_the_package_boundary(self):
        self.write('changed/a_test.go', 'package changed\n// "old assertion"\n')
        self.write('unrelated/a_test.go', 'package unrelated\n// "old assertion"\n')
        base = self.commit()
        self.write('changed/a_test.go', 'package changed\n// "new assertion"\n')
        self.commit()
        self.assertEqual(['./changed'], packages(self.root, base))

    def test_python_fixture_assertions_do_not_select_go_packages(self):
        self.write('hack/test_fixture.py', 'value = "old assertion"\n')
        self.write('unrelated/a_test.go', 'package unrelated\n// "old assertion"\n')
        base = self.commit()
        self.write('hack/test_fixture.py', 'value = "new assertion"\n')
        self.commit()
        self.assertEqual([], packages(self.root, base))

    def test_punctuation_message_uses_imports_without_matching_test_syntax(self):
        self.write('source/a.go', 'package source\nconst Message = ")"\n')
        self.write('observer/a_test.go', 'package observer\nimport "example.test/gate/source"\nvar _ = source.Message\n')
        self.write('unrelated/a_test.go', 'package unrelated\nfunc unused() {}\n')
        base = self.commit()
        self.write('source/a.go', 'package source\nconst Message = "("\n')
        self.commit()
        self.assertEqual(['./observer', './source'], packages(self.root, base))


if __name__ == '__main__':
    unittest.main()
