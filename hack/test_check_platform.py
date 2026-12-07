"""Pin native-helper skips and retain portable whole-package coverage."""
import json
import os
from pathlib import Path
import subprocess
import sys
import unittest


ROOT = Path(__file__).resolve().parents[1]


class NativeHelperPlatforms(unittest.TestCase):
    def test_linux_files_selected_only_on_linux(self):
        for platform in ("darwin", "linux"):
            with self.subTest(platform=platform):
                env = dict(os.environ, GOOS=platform, CGO_ENABLED="0",
                           GOTOOLCHAIN="local", GOFLAGS="-p=2 -buildvcs=false")
                result = subprocess.run(["go", "list", "-json", "./internal/argojob"],
                                        cwd=ROOT, env=env, text=True, capture_output=True,
                                        timeout=60, check=True)
                package = json.loads(result.stdout)
                tests = package["TestGoFiles"]
                self.assertIn("helper_boundary_test.go", tests)
                native = ("helper_namespace_linux_test.go", "helper_socket_linux_test.go")
                for name in native:
                    self.assertIn(name, tests if platform == "linux" else package["IgnoredGoFiles"])
                if platform == "darwin":
                    self.assertFalse(any(name.endswith("_linux_test.go") for name in tests))

    @unittest.skipUnless(sys.platform in ("darwin", "linux"), "macOS/Linux gate policy")
    def test_native_fixture_skips_on_macos_and_runs_on_linux(self):
        native = ("TestBFramingPreservesArbitraryOutputBytes", "TestAssistResumeDispatchOnce")
        portable = "TestCancelUsesLiveNodeProgress"
        pattern = "^Test(BFramingPreservesArbitraryOutputBytes|AssistResumeDispatchOnce|CancelUsesLiveNodeProgress)$"
        env = dict(os.environ, GOTOOLCHAIN="local", GOOS=sys.platform,
                   GOFLAGS="-p=2 -buildvcs=false")
        result = subprocess.run(["go", "test", "-json", "-count=1", "-timeout=120s",
                                 "./internal/argojob", "-run", pattern], cwd=ROOT, env=env,
                                text=True, capture_output=True, timeout=300)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        outcomes = {event["Test"]: event["Action"] for line in result.stdout.splitlines()
                    if (event := json.loads(line)).get("Test") and
                    event["Action"] in ("pass", "skip", "fail")}
        self.assertEqual("pass", outcomes[portable])
        for name in native:
            self.assertEqual("skip" if sys.platform == "darwin" else "pass", outcomes[name])
