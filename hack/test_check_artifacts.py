"""Exercise source-bound compilation handoffs with real Go test binaries."""
from concurrent.futures import ThreadPoolExecutor
import contextlib
import io
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import unittest
from unittest.mock import patch

import check_go
import ci_artifacts
import git_fixtures


class CompiledChecks(unittest.TestCase):
    def setUp(self):
        temporary = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.root, self.output, self.logs = (temporary / name for name in ('source', 'compiled', 'logs'))
        for path in (self.root, self.output, self.logs):
            path.mkdir()
        (self.root / 'internal/example').mkdir(parents=True)
        (self.root / 'hack').mkdir()
        (self.root / 'go.mod').write_text('module github.com/oberthci/oberth\n\ngo 1.26.10\n')
        (self.root / 'hack/ci-shards.json').write_text(json.dumps({'support': {'packages': ['internal/example'], 'test_shards': 2}}))
        (self.root / 'hack/ci-test-weights.json').write_text('{}')
        (self.root / 'internal/example/value.go').write_text('package example\nfunc Value() int { return 1 }\n')
        (self.root / 'internal/example/value_test.go').write_text('package example\nimport ("os";"testing")\nfunc TestValue(t *testing.T){if os.Getenv("CI_PREPARED")!="" {t.Fatal("outer CI inputs leaked")};if Value()!=1 {t.Fatal("CHANGED_SOURCE_EXECUTED")}}\nfunc TestOther(t *testing.T){}\n')
        (self.output / 'oberth').write_text('#!/bin/sh\nexit 0\n')
        (self.output / 'oberth').chmod(0o555)
        for relative in git_fixtures.paths():
            target = self.output / 'git-fixtures' / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(b'opaque prepared fixture')
        for args in (['init', '-q'], ['add', '.'], ['-c', 'user.name=owner', '-c', 'user.email=owner@oberth.ci', 'commit', '-qm', 'Fixture source']):
            subprocess.run(['git', *args], cwd=self.root, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        scratch = temporary / 'tmp'
        scratch.mkdir()
        self.base = dict(os.environ, GOTMPDIR=str(scratch), TMPDIR=str(scratch), CI_PREPARED=str(self.output), CHECK_PARALLEL='2')
        root = self.root
        class FixtureRunner(check_go.Runner):
            def run(self, name, args, env, cwd=None, capture=False):
                return super().run(name, args, env, cwd or root, capture)
        self.runner = FixtureRunner(self.logs)
        self.enterContext(patch.object(check_go, 'ROOT', self.root))

    def prepare(self):
        (self.output / 'context.json').write_text(json.dumps(ci_artifacts.context(self.root, self.base)))
        with contextlib.redirect_stdout(io.StringIO()) as output:
            status = check_go.prepare_ci(self.runner, self.base)
        self.assertEqual(0, status, output.getvalue())
        return json.loads((self.output / 'manifest.json').read_text())

    def check(self, stages):
        """Run the given stages as one check; return its status and output."""
        with patch.object(check_go, 'run_stages', lambda _: stages()), patch.dict(os.environ, CHECK_ARTIFACTS=str(self.runner.artifacts)), \
                contextlib.redirect_stdout(io.StringIO()) as output, contextlib.redirect_stderr(output):
            return check_go.main(), output.getvalue()

    def corrupt(self, binary):
        # Linux can refuse writes to a program for a moment after it exits.
        raw = binary.read_bytes()
        binary.unlink()
        binary.write_bytes(raw + b'changed')

    def python(self, name, program, cwd=None, capture=False):
        return self.runner.run(name, [check_go.sys.executable, '-I', '-c', program], self.base, cwd, capture)[0]

    def test_check_refuses_source_tree_litter_even_after_failed_tests(self):
        source = self.root / 'internal/example/value_test.go'
        source.write_text('package example\nimport ("os";"testing")\nfunc TestLitter(t *testing.T){os.WriteFile("result.json", []byte("receipt"), 0600)}\n')
        for args in (['add', '.'], ['-c', 'user.name=owner', '-c', 'user.email=owner@oberth.ci', 'commit', '-qm', 'Litter fixture']):
            subprocess.run(['git', *args], cwd=self.root, check=True, capture_output=True)
        # A pre-existing caller file is neither ours to remove nor new test litter.
        (source.parent / 'existing.txt').write_text('caller data')
        status, output = self.check(lambda: self.runner.run('litter', ['go', 'test', '-count=1', '.'], self.base, source.parent)[0])
        self.assertEqual(1, status, output)
        self.assertIn('internal/example/result.json', output)
        self.assertNotIn('existing.txt', output)
        (source.parent / 'result.json').unlink()
        status, output = self.check(lambda: self.python('failed-litter',
            "from pathlib import Path; Path('result.json').write_text('receipt'); raise SystemExit(7)", source.parent))
        self.assertEqual(7, status)
        self.assertIn('internal/example/result.json', output)

    def test_check_allows_its_in_tree_artifacts_but_not_source_receipts(self):
        self.runner.artifacts = self.root / 'check-output/run.fixture'
        self.runner.artifacts.mkdir(parents=True)
        (self.root / '.gitignore').write_text('.cache/\n')
        for capture in (False, True):
            with self.subTest(capture=capture):
                # Another lane may create output under the same artifact root.
                status, output = self.check(lambda: self.python('clean-' + str(capture),
                    "from pathlib import Path; Path('check-output/run.fixture/other.log').write_text('log')", capture=capture))
                self.assertEqual(0, status, output)
        status, output = self.check(lambda: self.python('receipt', "from pathlib import Path; Path('result.json').write_text('receipt')"))
        self.assertEqual(1, status, output)
        self.assertIn('result.json', output)

    def test_overlapping_stages_do_not_blame_each_other_but_litter_stays_visible(self):
        """A stage spans the moment at which another one writes its file."""
        connect = """import socket
from pathlib import Path
"""
        for litter in (False, True):
            with self.subTest(litter=litter), socket.create_server(('127.0.0.1', 0)) as ready:
                address = ready.getsockname()
                ready.settimeout(60)
                connect_probe = connect + f"peer = socket.create_connection({address!r}, timeout=60)\n"
                owner = connect_probe + f"""peer.sendall(b'o')
assert peer.recv(1) == b'+'
Path('transient.json').write_text('in use')
peer.sendall(b'+')
assert peer.recv(1) == b'+'
{'' if litter else "Path('transient.json').unlink()"}
"""
                neighbour = connect_probe + "peer.sendall(b'n')\nassert peer.recv(1) == b'+'\n"
                def stages():
                    with ThreadPoolExecutor(max_workers=2) as pool, contextlib.ExitStack() as peers:
                        first = pool.submit(self.python, 'owner', owner)
                        second = pool.submit(self.python, 'neighbour', neighbour)
                        connections = {}
                        for _ in range(2):
                            peer = peers.enter_context(ready.accept()[0])
                            peer.settimeout(60)
                            connections[peer.recv(1)] = peer
                        connections[b'o'].sendall(b'+')
                        self.assertEqual(b'+', connections[b'o'].recv(1))
                        connections[b'n'].sendall(b'+')
                        status = second.result()
                        connections[b'o'].sendall(b'+')
                        return first.result() or status
                status, output = self.check(stages)
                self.assertEqual(int(litter), status, output)
                self.assertEqual(litter, "untracked source files: ['transient.json']" in output, output)

    def test_compiled_tests_keep_default_interrupts(self):
        probe = self.output.parent / 'interrupts'
        probe.write_text("#!/bin/sh\ntrap 'echo interrupted' INT\nkill -INT $$\n")
        probe.chmod(0o755)
        env = dict(self.base)
        result = subprocess.run(check_go.test_events('example', probe, env), cwd=self.root, env=env, capture_output=True, text=True, timeout=30)
        self.assertIn('interrupted', result.stdout, result)

    def test_compiled_tests_match_go_test_environment(self):
        probe = self.root / 'internal/example/launch_test.go'
        probe.write_text('''package example
import ("os"; "os/exec"; "path/filepath"; "runtime"; "testing")
func TestLaunchEnvironment(t *testing.T) {
    cwd, err := os.Getwd(); if err != nil { t.Fatal(err) }
    if os.Getenv("PWD") != cwd { t.Error("stale PWD", os.Getenv("PWD"), cwd) }
    tool, err := exec.LookPath("go"); if err != nil { t.Fatal(err) }
    if tool != filepath.Join(runtime.GOROOT(), "bin", "go") { t.Error("wrong nested Go tool", tool) }
}
''')
        self.prepare()
        # A wrapper on PATH selects the pinned Go tool; go test puts that
        # toolchain's bin directory ahead of the wrapper for its test process.
        tools = self.logs / 'tools'
        tools.mkdir()
        real_go = subprocess.check_output(['go', 'env', 'GOROOT'], text=True).strip() + '/bin/go'
        wrapper = tools / 'go'
        wrapper.write_text('#!' + check_go.sys.executable + '\nimport os, sys\nos.execv(' + repr(real_go) + ', [' + repr(real_go) + ', *sys.argv[1:]])\n')
        wrapper.chmod(0o755)
        env = dict(self.base, PATH=str(tools) + os.pathsep + os.environ['PATH'], PWD=str(self.logs))
        plain = dict(env)
        for key in ci_artifacts.HANDOFF_ENV:
            plain.pop(key, None)
        result = subprocess.run(['go', 'test', '-race', '-count=1', '-run=^TestLaunchEnvironment$', '.'],
                                cwd=probe.parent, env=plain, capture_output=True, text=True, timeout=60)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        with contextlib.redirect_stdout(io.StringIO()) as output:
            statuses = [check_go.run_ci_shard(self.runner, env, 'support-' + str(i)) for i in range(2)]
        self.assertEqual([0, 0], statuses, output.getvalue())

    def test_compiled_tests_keep_go_test_exit_zero_panic(self):
        (self.root / 'internal/example/exit_test.go').write_text('''package example
import ("os"; "testing")
func TestExitZero(t *testing.T) {
    defer func() { if recover() == nil { t.Fatal("os.Exit(0) did not panic") } }()
    os.Exit(0)
}
''')
        self.prepare()
        with contextlib.redirect_stdout(io.StringIO()) as output:
            statuses = [check_go.run_ci_shard(self.runner, self.base, 'support-' + str(i)) for i in range(2)]
        self.assertEqual([0, 0], statuses, output.getvalue())
        self.assertIn('--- PASS: TestExitZero', output.getvalue())

    def test_test_process_keeps_original_environment(self):
        goroot = subprocess.check_output(['go', 'env', 'GOROOT'], text=True).strip()
        self.base.update(CC='', GOROOT=goroot + os.sep, GIT_TERMINAL_PROMPT='', GCM_INTERACTIVE='')
        self.base.pop('GOHOSTOS', None)
        self.base.pop('_OBERTH_TEST_ENV', None)
        self.base['OBERTH_EXPECT_TEST_PATH'] = str(Path(goroot) / 'bin') + os.pathsep + self.base['PATH']
        (self.root / 'internal/example/environment_test.go').write_text('''package example
import ("os"; "strings"; "testing")
func TestOriginalEnvironment(t *testing.T) {
    for _, key := range []string{"GOHOSTOS", "_OBERTH_TEST_ENV"} {
        if _, found := os.LookupEnv(key); found { t.Error("extra environment variable", key) }
    }
    for _, key := range []string{"CC", "GIT_TERMINAL_PROMPT", "GCM_INTERACTIVE"} {
        if value, found := os.LookupEnv(key); !found || value != "" { t.Error("changed empty environment", key) }
    }
    if !strings.HasSuffix(os.Getenv("GOROOT"), string(os.PathSeparator)) { t.Error("normalized caller GOROOT") }
    if os.Getenv("PATH") != os.Getenv("OBERTH_EXPECT_TEST_PATH") { t.Error("changed test PATH") }
}
''')
        plain = dict(self.base)
        for key in ci_artifacts.HANDOFF_ENV:
            plain.pop(key, None)
        result = subprocess.run(['go', 'test', '-race', '-count=1', '-run=^TestOriginalEnvironment$', '.'],
                                cwd=self.root / 'internal/example', env=plain, capture_output=True, text=True, timeout=60)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.prepare()
        for prepared in (True, False):
            with self.subTest(prepared=prepared):
                env = dict(self.base)
                if not prepared:
                    env.pop('CI_PREPARED')
                with contextlib.redirect_stdout(io.StringIO()) as output:
                    statuses = [check_go.run_ci_shard(self.runner, env, 'support-' + str(i)) for i in range(2)]
                self.assertEqual([0, 0], statuses, output.getvalue())

    def test_test_events_preserves_large_environment_without_carrier(self):
        probe = self.output.parent / 'environment-probe'
        probe.write_text('#!' + check_go.sys.executable + '\nimport os\nassert all(len(os.environ[key]) == 48000 for key in ("TEST_ENV_FIRST", "TEST_ENV_SECOND", "TEST_ENV_THIRD"))\nprint("environment intact")\n')
        probe.chmod(0o755)
        env = dict(self.base, TEST_ENV_FIRST='a' * 48000, TEST_ENV_SECOND='b' * 48000, TEST_ENV_THIRD='c' * 48000)
        before = dict(env)
        command = check_go.test_events('example', probe, env)
        result = subprocess.run(command, cwd=self.root, env=env, capture_output=True, text=True, timeout=30)
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertIn('environment intact', result.stdout)
        self.assertTrue(env == before, 'command construction changed caller environment')
        self.assertTrue(all(value not in ' '.join(command) for key, value in env.items() if key.startswith('TEST_ENV_')))

    def test_consumers_use_one_binary_and_cover_each_test_once(self):
        prepared = self.prepare()
        before = {name: ci_artifacts.file_digest(self.output / name) for name in prepared['files']}
        selected = []
        calls = []
        original = self.runner.run
        def observed(name, args, env, cwd=None, capture=False):
            calls.append(args)
            return original(name, args, env, cwd, capture)
        with patch.object(self.runner, 'run', observed), contextlib.redirect_stdout(io.StringIO()) as output:
            for index in range(2):
                # The written check.sh adds these flags via steps.sh.
                consumer = dict(self.base, GOFLAGS=self.base.get('GOFLAGS', '') + ' -p=1 -buildvcs=false')
                self.assertEqual(0, check_go.run_ci_shard(self.runner, consumer, 'support-' + str(index)), output.getvalue())
                selected.extend(json.loads((self.logs / 'ci-inventory.json').read_text())['selected'])
        self.assertEqual(2, len(selected))
        self.assertEqual(2, len(set(selected)))
        self.assertFalse(any(args[:2] in (['go', 'test'], ['go', 'run'], ['go', 'build'], ['go', 'list']) for args in calls), calls)
        self.assertEqual(before, {name: ci_artifacts.file_digest(self.output / name) for name in before})

    def test_source_change_with_the_same_head_executes_current_source(self):
        self.prepare()
        (self.root / 'internal/example/value.go').write_text('package example\nfunc Value() int { return 2 }\n')
        with contextlib.redirect_stdout(io.StringIO()) as output:
            statuses = [check_go.run_ci_shard(self.runner, self.base, 'support-' + str(i)) for i in range(2)]
        self.assertIn(1, statuses, output.getvalue())
        self.assertIn('CHANGED_SOURCE_EXECUTED', output.getvalue())

    def shared_program_fixture(self):
        packages = ['internal/example', 'internal/store', 'internal/argojob']
        for name in ('store', 'argojob'):
            directory = self.root / 'internal' / name
            directory.mkdir()
            (directory / 'child_test.go').write_text('package ' + name + '\nimport "testing"\nfunc TestChild(t *testing.T){}\n')
        cli = self.root / 'cmd/oberth'
        cli.mkdir(parents=True)
        (cli / 'shared_test.go').write_text('''package main
import ("os"; "os/exec"; "testing")
func TestSharedPrograms(t *testing.T) {
    for _, key := range []string{"OBERTH_STORE_TEST", "OBERTH_ARGOJOB_TEST"} {
        binary := os.Getenv(key)
        if binary == "" { t.Fatal("shared program missing", key) }
        if raw, err := exec.Command(binary, "-test.run=^TestChild$").CombinedOutput(); err != nil { t.Fatalf("shared child: %v %s", err, raw) }
    }
}
''')
        fixture = self.root / 'hack/checkfixture'
        fixture.mkdir()
        (fixture / 'main.go').write_text('''//go:build ignore
package main
import ("encoding/json"; "os"; "os/exec"; "path/filepath")
func main() {
    binary := filepath.Join(os.Args[1], "fixture.test")
    command := exec.Command("go", "test", "-c", "-race", "-o", binary, ".")
    command.Stderr = os.Stderr
    if err := command.Run(); err != nil { panic(err) }
    json.NewEncoder(os.Stdout).Encode(map[string]string{"binary": binary, "GOFLAGS": os.Getenv("GOFLAGS")})
}
''')
        (self.root / 'hack/ci-shards.json').write_text(json.dumps({
            'cli': {'packages': ['cmd/oberth'], 'test_shards': 1},
            'support': {'packages': packages, 'test_shards': 1}}))
        return self.prepare()

    def test_cli_receives_verified_private_sibling_programs_without_compilation(self):
        prepared = self.shared_program_fixture()
        with contextlib.redirect_stdout(io.StringIO()) as output, patch.object(self.runner, 'run', wraps=self.runner.run) as called:
            self.assertEqual(0, check_go.run_ci_shard(self.runner, self.base, 'cli-0'), output.getvalue())
        commands = [call.args[1] for call in called.call_args_list]
        self.assertFalse(any(args[:2] in (['go', 'test'], ['go', 'run'], ['go', 'list']) for args in commands), commands)
        calls = [call for call in called.call_args_list if call.args[0].startswith('ci-')]
        self.assertEqual(1, len(calls))
        for name in ('store', 'argojob'):
            binary = Path(calls[0].args[2]['OBERTH_' + name.upper() + '_TEST'])
            original = self.output / prepared['packages'][check_go.CLI.removesuffix('cmd/oberth') + 'internal/' + name]['binary']
            self.assertFalse(binary.samefile(original))
            self.assertEqual(ci_artifacts.file_digest(original), ci_artifacts.file_digest(binary))

    def test_cli_refuses_corrupt_or_missing_sibling_program_before_execution(self):
        prepared = self.shared_program_fixture()
        for name in ('store', 'argojob'):
            with self.subTest(package=name):
                binary = self.output / prepared['packages'][check_go.CLI.removesuffix('cmd/oberth') + 'internal/' + name]['binary']
                raw = binary.read_bytes()
                for corrupt in (True, False):
                    if corrupt:
                        self.corrupt(binary)
                    else:
                        binary.unlink()
                    env = dict(self.base, GOTMPDIR=str(self.logs / (name + '-' + str(corrupt))))
                    Path(env['GOTMPDIR']).mkdir()
                    with contextlib.redirect_stdout(io.StringIO()), patch.object(self.runner, 'run', wraps=self.runner.run) as called:
                        with self.assertRaises((ValueError, FileNotFoundError)):
                            check_go.run_ci_shard(self.runner, env, 'cli-0')
                    self.assertFalse(any(call.args[0].startswith('ci-') for call in called.call_args_list))
                binary.write_bytes(raw)
                binary.chmod(0o555)

    def test_cli_discards_sibling_programs_when_source_changes(self):
        self.shared_program_fixture()
        (self.root / 'cmd/oberth/shared_test.go').write_text('''package main
import ("os"; "testing")
func TestSharedPrograms(t *testing.T) {
    for _, key := range []string{"OBERTH_STORE_TEST", "OBERTH_ARGOJOB_TEST"} {
        if os.Getenv(key) != "" { t.Fatal("stale shared program", key) }
    }
}
''')
        env = dict(self.base, OBERTH_STORE_TEST='/caller/stale-store', OBERTH_ARGOJOB_TEST='/caller/stale-argojob')
        with contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(0, check_go.run_ci_shard(self.runner, env, 'cli-0'), output.getvalue())
        self.assertIn('--- PASS: TestSharedPrograms', output.getvalue())

    def controller_fixture(self, prepare=True):
        directory = self.root / 'internal/argojob'
        directory.mkdir()
        package = directory / 'value_test.go'
        package.write_text('''package argojob
import ("os"; "os/exec"; "testing")
func TestController(t *testing.T) {
    binary := os.Getenv("OBERTH_CONTROLLER_TEST")
    if binary == "" { t.Fatal("controller program missing") }
    if raw, err := exec.Command(binary, "-test.run=^TestOracle$").CombinedOutput(); err != nil { t.Fatalf("controller: %v %s", err, raw) }
}
''')
        controller = self.root / 'pkg/argoworkflow/controllertest'
        controller.mkdir(parents=True)
        (controller / 'compiler.go').write_text('package controllertest\n')
        oracle = self.root / 'oracle'
        oracle.mkdir()
        (oracle / 'oracle_test.go').write_text('package oracle\nimport "testing"\nfunc TestOracle(t *testing.T){}\n')
        helper = self.root / 'hack/checkfixture'
        helper.mkdir()
        (helper / 'main.go').write_text('''//go:build ignore
package main
import ("encoding/json"; "os"; "os/exec"; "path/filepath")
func main() {
    target, pkg := filepath.Join(os.Args[1], "fixture.test"), "."
    if os.Args[1] == "--controller" { target, pkg = filepath.Join(os.Args[2], "controller.test"), "./oracle" }
    binary := target
    command := exec.Command("go", "test", "-c", "-race", "-o", binary, pkg)
    command.Stderr = os.Stderr
    if err := command.Run(); err != nil { panic(err) }
    json.NewEncoder(os.Stdout).Encode(map[string]string{"binary": binary, "GOFLAGS": os.Getenv("GOFLAGS")})
}
''')
        (self.root / 'hack/ci-shards.json').write_text(json.dumps({'support': {'packages': ['internal/example', 'internal/argojob', 'pkg/argoworkflow/controllertest', 'oracle'], 'test_shards': 1}}))
        if prepare:
            with patch.object(self.runner, 'run', wraps=self.runner.run) as called:
                prepared = self.prepare()
            self.assertEqual(1, sum(call.args[0] == 'prepare-controller' for call in called.call_args_list))
            return prepared

    def test_controller_overlaps_links_with_two_compilers_and_publishes_last(self):
        self.controller_fixture(prepare=False)
        controller_started, link_started = threading.Event(), threading.Event()
        lock = threading.Lock()
        active, peak = 0, 0
        original = self.runner.run
        def run(name, args, env, cwd=None, capture=False):
            nonlocal active, peak
            compiling = name == 'prepare-controller' or name.endswith('-compile')
            if not compiling:
                return original(name, args, env, cwd, capture)
            with lock:
                active += 1
                peak = max(peak, active)
            try:
                self.assertFalse((self.output / 'manifest.json').exists())
                if name == 'prepare-controller':
                    controller_started.set()
                    self.assertTrue(link_started.wait(30), 'controller started after every link')
                else:
                    link_started.set()
                    self.assertTrue(controller_started.wait(30), 'links started before controller submission')
                return original(name, args, env, cwd, capture)
            finally:
                with lock:
                    active -= 1
        with patch.object(self.runner, 'run', side_effect=run):
            prepared = self.prepare()
        self.assertEqual(2, peak)
        self.assertIsNotNone(prepared['controller'])

    def test_native_prepare_batches_links_and_lists_without_race_exit_sleep(self):
        self.controller_fixture(prepare=False)
        with patch.object(self.runner, 'run', wraps=self.runner.run) as called:
            self.prepare()
        builds = [call.args[1] for call in called.call_args_list if call.args[1][:4] == ['go', 'test', '-race', '-c']]
        self.assertTrue(any(len(command[command.index('-o') + 2:]) > 1 for command in builds), builds)
        self.assertTrue(all('-ldflags=-w' in command for command in builds), builds)
        listings = [call.args for call in called.call_args_list if '-test.list=.' in call.args[1]]
        self.assertTrue(listings)
        for _, _, env, *_ in listings:
            self.assertTrue(env.get('GORACE', '').endswith('atexit_sleep_ms=0'))

    def test_controller_compile_failure_does_not_publish_manifest(self):
        self.controller_fixture(prepare=False)
        original = self.runner.run
        def run(name, args, env, cwd=None, capture=False):
            if name == 'prepare-controller':
                return 17, [], ''
            return original(name, args, env, cwd, capture)
        (self.output / 'context.json').write_text(json.dumps(ci_artifacts.context(self.root, self.base)))
        with patch.object(self.runner, 'run', side_effect=run), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(17, check_go.prepare_ci(self.runner, self.base))
        self.assertFalse((self.output / 'manifest.json').exists())

    def test_controller_is_prepared_once_and_handed_off_privately(self):
        prepared = self.controller_fixture()
        with contextlib.redirect_stdout(io.StringIO()) as output, patch.object(self.runner, 'run', wraps=self.runner.run) as called:
            self.assertEqual(0, check_go.run_ci_shard(self.runner, self.base, 'support-0'), output.getvalue())
        calls = [call for call in called.call_args_list if call.args[0].startswith('ci-') and call.args[0].endswith('internal_argojob')]
        self.assertEqual(1, len(calls))
        for call in calls:
            binary = Path(call.args[2]['OBERTH_CONTROLLER_TEST'])
            original = self.output / prepared['controller']
            self.assertFalse(binary.samefile(original))
            self.assertEqual(ci_artifacts.file_digest(original), ci_artifacts.file_digest(binary))
        self.assertFalse(any(call.args[1][:2] in (['go', 'test'], ['go', 'run'], ['go', 'list']) for call in called.call_args_list))

    def test_controller_corruption_fails_before_test_execution(self):
        prepared = self.controller_fixture()
        binary = self.output / prepared['controller']
        raw = binary.read_bytes()
        for damaged in ('digest', 'missing', 'symlink'):
            with self.subTest(damaged=damaged):
                binary.chmod(0o755)
                if damaged == 'digest':
                    binary.write_bytes(raw + b'changed')
                else:
                    binary.unlink()
                    if damaged == 'symlink':
                        binary.symlink_to(self.output / 'oberth')
                with contextlib.redirect_stdout(io.StringIO()), patch.object(self.runner, 'run', wraps=self.runner.run) as called:
                    with self.assertRaises((ValueError, FileNotFoundError)):
                        check_go.run_ci_shard(self.runner, self.base, 'support-0')
                self.assertFalse(any(call.args[0].startswith('ci-') for call in called.call_args_list))
                if binary.is_symlink():
                    binary.unlink()
                binary.write_bytes(raw)
                binary.chmod(0o555)

    def test_controller_falls_back_after_source_flags_or_toolchain_changes(self):
        self.controller_fixture()
        for env in (dict(self.base, GOFLAGS='-trimpath'), dict(self.base, GOAMD64='v2')):
            self.assertIsNone(ci_artifacts.load(self.output, self.root, env))
        context = ci_artifacts.context(self.root, self.base)
        context['go']['GOVERSION'] = 'go1.99.0'
        with patch.object(ci_artifacts, 'context', return_value=context):
            self.assertIsNone(ci_artifacts.load(self.output, self.root, self.base))
        compiler = self.root / 'pkg/argoworkflow/controllertest/compiler.go'
        compiler.write_text(compiler.read_text() + '// changed compiler flags\n')
        self.assertIsNone(ci_artifacts.load(self.output, self.root, self.base))
        (self.root / 'internal/argojob/value_test.go').write_text('''package argojob
import ("os"; "testing")
func TestFallback(t *testing.T) { if os.Getenv("OBERTH_CONTROLLER_TEST") == "" || os.Getenv("OBERTH_CONTROLLER_TEST") == "/stale" { t.Fatal("fresh controller missing") } }
''')
        with contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(0, check_go.run_ci_shard(self.runner, dict(self.base, OBERTH_CONTROLLER_TEST='/stale'), 'support-0'), output.getvalue())
        self.assertIn('--- PASS: TestFallback', output.getvalue())

    def test_repaired_controller_is_compiled_before_test_clock_starts(self):
        self.controller_fixture()
        oracle = self.root / 'oracle/oracle_test.go'
        oracle.write_text(oracle.read_text().replace('func TestOracle(t *testing.T){}',
            'func TestOracle(t *testing.T){ t.Log("REPAIRED_ORACLE") }'))
        source = self.root / 'internal/argojob/value_test.go'
        source.write_text(source.read_text().replace('"-test.run=^TestOracle$"', '"-test.run=^TestOracle$", "-test.v"')
            .replace('import ("os";', 'import ("strings"; "os";')
            .replace('err != nil { t.Fatalf("controller: %v %s", err, raw) }',
                'err != nil || !strings.Contains(string(raw), "REPAIRED_ORACLE") { t.Fatalf("controller: %v %s", err, raw) }'))
        env = dict(self.base, OBERTH_CONTROLLER_TEST='/caller/stale-controller')
        with contextlib.redirect_stdout(io.StringIO()) as output, patch.object(self.runner, 'run', wraps=self.runner.run) as called:
            self.assertEqual(0, check_go.run_ci_shard(self.runner, env, 'support-0'), output.getvalue())
        names = [call.args[0] for call in called.call_args_list]
        self.assertEqual(1, names.count('prepare-controller'))
        self.assertLess(names.index('prepare-controller'), names.index('ci-github.com_oberthci_oberth_internal_argojob'))
        self.assertIn('--- PASS: TestController', output.getvalue())

    def test_repaired_cli_receives_controller_before_shard_execution(self):
        self.controller_fixture()
        cli = self.root / 'cmd/oberth'
        cli.mkdir(parents=True)
        source = (self.root / 'internal/argojob/value_test.go').read_text().replace('package argojob', 'package main')
        (cli / 'controller_test.go').write_text(source)
        weights = json.loads((self.root / 'hack/ci-shards.json').read_text())
        weights['cli'] = {'packages': ['cmd/oberth'], 'test_shards': 1}
        (self.root / 'hack/ci-shards.json').write_text(json.dumps(weights))
        with contextlib.redirect_stdout(io.StringIO()) as output, patch.object(self.runner, 'run', wraps=self.runner.run) as called:
            self.assertEqual(0, check_go.run_ci_shard(self.runner, self.base, 'cli-0'), output.getvalue())
        names = [call.args[0] for call in called.call_args_list]
        self.assertEqual(1, names.count('prepare-controller'))
        self.assertLess(names.index('prepare-controller'), names.index('cli-shard-0'))
        self.assertIn('--- PASS: TestController', output.getvalue())

    def test_repaired_controller_compile_failure_stops_before_tests(self):
        self.controller_fixture()
        compiler = self.root / 'pkg/argoworkflow/controllertest/compiler.go'
        compiler.write_text(compiler.read_text() + '// repair\n')
        original = self.runner.run
        def run(name, args, env, cwd=None, capture=False):
            if name == 'prepare-controller':
                return 17, [], ''
            self.assertFalse(name.startswith('ci-'), 'test started before controller compilation succeeded')
            return original(name, args, env, cwd, capture)
        with patch.object(self.runner, 'run', side_effect=run), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(17, check_go.run_ci_shard(self.runner, self.base, 'support-0'))

    def test_changed_commit_invalidates_identical_source_bytes(self):
        prepared = self.prepare()
        subprocess.run(['git', '-c', 'user.name=owner', '-c', 'user.email=owner@oberth.ci', 'commit', '--allow-empty', '-qm', 'Changed identity'], cwd=self.root, check=True)
        self.assertEqual(prepared['context']['source']['sha256'], ci_artifacts.source(self.root)['sha256'])
        self.assertIsNone(ci_artifacts.load(self.output, self.root, self.base))

    def test_git_ignored_go_source_is_compiled_after_preparation(self):
        (self.root / '.gitignore').write_text('ignored.go\n')
        subprocess.run(['git', 'add', '.gitignore'], cwd=self.root, check=True)
        subprocess.run(['git', '-c', 'user.name=owner', '-c', 'user.email=owner@oberth.ci', 'commit', '-qm', 'Ignored compiler input'], cwd=self.root, check=True)
        prepared = self.prepare()
        ignored = self.root / 'internal/example/ignored.go'
        ignored.write_text('package example\nfunc init(){panic("IGNORED_SOURCE_EXECUTED")}\n')
        subprocess.run(['git', 'check-ignore', '-q', str(ignored)], cwd=self.root, check=True)
        self.assertEqual(prepared['context']['source']['commit'], ci_artifacts.source(self.root)['commit'])
        self.assertIsNone(ci_artifacts.load(self.output, self.root, self.base))
        with contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertNotEqual(0, check_go.run_ci_shard(self.runner, self.base, 'support-0'))
        self.assertIn('IGNORED_SOURCE_EXECUTED', output.getvalue())

    def test_corrupt_binary_fails_before_execution(self):
        prepared = self.prepare()
        relative = next(row['binary'] for row in prepared['packages'].values())
        self.corrupt(self.output / relative)
        with contextlib.redirect_stdout(io.StringIO()), self.assertRaisesRegex(ValueError, 'artifact digest differs'):
            for i in range(2):
                check_go.run_ci_shard(self.runner, self.base, 'support-' + str(i))

    def test_failed_compilation_publishes_no_manifest(self):
        (self.root / 'internal/example/value.go').write_text('package example\nfunc Value() int { return "wrong type" }\n')
        (self.output / 'context.json').write_text(json.dumps(ci_artifacts.context(self.root, self.base)))
        with contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertNotEqual(0, check_go.prepare_ci(self.runner, self.base), output.getvalue())
        self.assertFalse((self.output / 'manifest.json').exists())
        with self.assertRaises(FileNotFoundError):
            ci_artifacts.load(self.output, self.root, self.base)

    def test_build_context_and_overlay_changes_require_fresh_compilation(self):
        self.prepare()
        self.assertIsNone(ci_artifacts.load(self.output, self.root, dict(self.base, GOFLAGS=self.base.get('GOFLAGS', '') + ' -trimpath')))
        self.assertIsNone(ci_artifacts.load(self.output, self.root, dict(self.base, GOFLAGS='-overlay=/new.json')))
        self.assertIsNone(ci_artifacts.load(self.output, self.root, dict(self.base, GOFLAGS='-modfile=/new.mod')))
        self.assertIsNone(ci_artifacts.load(self.output, self.root, dict(self.base, CI_EXECUTOR='other-image')))

    def test_product_and_git_are_verified_private_copies(self):
        prepared = self.prepare()
        private = self.logs / 'private'
        ci_artifacts.copy_tools(self.output, prepared, private)
        for name in ('oberth', 'git-fixtures/2.56.0/bin/git'):
            self.assertEqual(ci_artifacts.file_digest(self.output / name), ci_artifacts.file_digest(private / name))
            (private / name).chmod(0o755)
            (private / name).write_text('private edit')
            self.assertNotEqual(ci_artifacts.file_digest(self.output / name), ci_artifacts.file_digest(private / name))
        (self.output / 'oberth').chmod(0o755)
        (self.output / 'oberth').write_text('another product')
        with self.assertRaisesRegex(ValueError, 'artifact digest differs'):
            ci_artifacts.copy_tools(self.output, prepared, private)

    def test_added_test_is_discovered_and_executed_after_preparation(self):
        self.prepare()
        (self.root / 'internal/example/added_test.go').write_text('package example\nimport "testing"\nfunc TestAdded(t *testing.T){t.Fatal("NEW_TEST_EXECUTED")}\n')
        with contextlib.redirect_stdout(io.StringIO()) as output:
            statuses = [check_go.run_ci_shard(self.runner, self.base, 'support-' + str(i)) for i in range(2)]
        self.assertIn(1, statuses, output.getvalue())
        self.assertIn('NEW_TEST_EXECUTED', output.getvalue())

    def test_caller_overlay_executes_changed_source_instead_of_cached_binary(self):
        self.prepare()
        replacement = self.logs / 'replacement.go'
        replacement.write_text('package example\nfunc Value() int { return 2 }\n')
        overlay = self.logs / 'overlay.json'
        overlay.write_text(json.dumps({'Replace': {str(self.root / 'internal/example/value.go'): str(replacement)}}))
        env = dict(self.base, GOFLAGS=self.base.get('GOFLAGS', '') + ' -overlay=' + str(overlay))
        with contextlib.redirect_stdout(io.StringIO()) as output:
            statuses = [check_go.run_ci_shard(self.runner, env, 'support-' + str(i)) for i in range(2)]
        self.assertIn(1, statuses, output.getvalue())
        self.assertIn('CHANGED_SOURCE_EXECUTED', output.getvalue())

    def test_browser_handoff_executes_only_excluded_tests_without_compiling_again(self):
        (self.root / 'internal/example/browser_test.go').write_text('//go:build !ci_go\n\npackage example\nimport "testing"\nfunc TestBrowser(t *testing.T){}\n')
        self.prepare()
        browser = self.logs / 'browser-compiled'
        browser.mkdir()
        env = dict(self.base, CI_PREPARED=str(browser), CI_NATIVE_INVENTORY=str(self.output),
                   CI_EXECUTOR='browser', CI_TEST_BINARIES=str(self.logs / 'private-browser'))
        (browser / 'context.json').write_text(json.dumps(ci_artifacts.context(self.root, env)))
        package = check_go.CLI.removesuffix('cmd/oberth') + 'internal/example'
        with patch.object(check_go, 'BROWSER_PACKAGES', (('example', package),)), contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(0, check_go.prepare_browser_ci(self.runner, env), output.getvalue())
            with patch.object(self.runner, 'run', wraps=self.runner.run) as called:
                self.assertEqual(0, check_go.run_browser(self.runner, env), output.getvalue())
            commands = [call.args[1] for call in called.call_args_list]
        self.assertFalse(any(args[:2] in (['go', 'test'], ['go', 'run'], ['go', 'list']) for args in commands), commands)
        self.assertIn('browser tests run: 1/1 (exact-once=true)', output.getvalue())

    def test_symlink_inputs_cannot_receive_a_source_seal(self):
        (self.root / 'external').symlink_to(self.logs, target_is_directory=True)
        with self.assertRaisesRegex(ValueError, 'symbolic links'):
            ci_artifacts.context(self.root, self.base)

    def test_external_module_source_cannot_receive_a_source_seal(self):
        with (self.root / 'go.mod').open('a') as stream:
            stream.write('\nreplace example.test/outside => ' + str(self.logs) + '\n')
        before = ci_artifacts.context(self.root, self.base)
        with self.assertRaisesRegex(ValueError, 'inputs changed'):
            ci_artifacts.publish(self.output, self.root, self.base, before, {})
        self.assertFalse((self.output / 'manifest.json').exists())

    def test_output_changes_during_compilation_cannot_be_sealed(self):
        before = ci_artifacts.context(self.root, self.base)
        (self.root / 'new-input').write_text('changed')
        with self.assertRaisesRegex(ValueError, 'inputs changed'):
            ci_artifacts.publish(self.output, self.root, self.base, before, {})
        self.assertFalse((self.output / 'manifest.json').exists())
