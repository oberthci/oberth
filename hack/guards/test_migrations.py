"""Migration execution belongs to the store test lane, once per build."""
import subprocess
from unittest.mock import patch

from test_run import GUARDS, RepositoryFixture


class MigrationGuards(RepositoryFixture):
    def test_guards_do_not_repeat_store_lane_migration_coverage(self):
        self.write(".golangci.yml", "godox: {keywords: [UNFINISHED]}\n")
        with patch.object(GUARDS, "command", side_effect=lambda args: subprocess.CompletedProcess(args, 0, stdout="")) as tool, \
                patch.object(GUARDS, "analysis", return_value=("module", {})), \
                patch.object(GUARDS, "pins", return_value=[]), \
                patch.object(GUARDS, "vocabulary", return_value=[]), \
                patch.object(GUARDS, "names", return_value=[]), \
                patch.object(GUARDS, "hits", return_value=[]), \
                patch.object(GUARDS, "text_paths", return_value=[]), \
                patch.object(GUARDS, "deadcode", return_value=[]):
            rows = GUARDS.checks()
        calls = [call.args[0] for call in tool.call_args_list if "^TestMigrationReleaseCoverage$" in call.args[0]]
        self.assertEqual([], calls)
        self.assertEqual([], rows)
