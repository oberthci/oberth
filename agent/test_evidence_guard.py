"""Mutation controls for formatted guidance and each live evidence remedy."""
from pathlib import Path
import string
import unittest
from unittest.mock import patch

import test_guidance as guidance


# Review 1's original claims, reviews 2-3's contexts, and reviews 3-4's forms.
REVIEW_COMMANDS = tuple((source, "run_hold_exec") for source in (
    "`run_hold_exec`", "**run_hold_exec**", "__run_hold_exec__",
    "**run**_hold_exec", "run_**hold**_exec", "run_hold_**exec**",
    "*run*_hold_exec", "run_*hold*_exec", "run_hold_*exec*",
    "***run***_hold_exec", "run_***hold***_exec", "run_hold_***exec***",
    "`run`_hold_exec", "run_`hold`_exec", "run_hold_`exec`",
    "**run**_**hold**_**exec**", "_**run**_hold_exec_",
    "__run_**hold**_exec__", "**__run_hold_exec__**",
    r"run\_hold\_exec", r"**run\_hold\_exec**", r"run\_**hold**\_exec",
)) + tuple((source, "oberth run hold exec") for source in (
    "oberth run hold exec", "**oberth run hold exec**",
    "`oberth` `run` `hold` `exec`", "`` oberth run hold exec ``",
    "`oberth` **run** *hold* __exec__", "oberth\nrun\thold   exec",
))
REVIEW_FORMS = (
    ("Never exec on a held branch run.", "Never exec on a held branch run."),
    ("Do not use `run_hold_exec` on a held branch run.", "Do not use run_hold_exec on a held branch run."),
) + tuple(("Never use " + source + " on a held branch run.",
           "Never use " + plain + " on a held branch run.") for source, plain in REVIEW_COMMANDS) + tuple(
    ("Keep the assisted run " + source + ".", "Keep the assisted run clean.") for source in (
        "clean", "*clean*", "**clean**", "***clean***", "_clean_", "__clean__", "`clean`",
        "**_clean_**", "_**clean**_", "__**clean**__",
    )) + (
    ("Keep the **assisted run** clean.", "Keep the assisted run clean."),
    ("**Keep the assisted run clean.**", "Keep the assisted run clean."),
)
REVIEW_PREFIXES = (
    ("", ""), ("`*_test.go`\n", "*_test.go "), ("*_test.go\n", "*_test.go "),
    ("`**/*_test.go`\n", "**/*_test.go "), ("```\n*_test.go\n```\n", "*_test.go "),
    ("`run_hold_exec`\n", "run_hold_exec "), ("snake_case\n", "snake_case "),
    ("unmatched * or _\n", "unmatched * or _ "),
    ("`src/**/*_test.go`\n", "src/**/*_test.go "),
    ('```go\nvar snake_case = "*"\n```\n', 'var snake_case = "*" '),
)


class EvidenceGuardContract(unittest.TestCase):
    def test_unchanged_text_is_reused_without_skipping_rules_or_mutations(self):
        guidance.check_evidence_contradictions.cache_clear()
        self.addCleanup(guidance.check_evidence_contradictions.cache_clear)
        text = "A fixture keeps verified evidence."
        with patch.object(guidance, "evidence_plain_text", wraps=guidance.evidence_plain_text) as plain:
            guidance.check_evidence_copy(text, [])
            guidance.check_evidence_copy(text, [text])
            with self.assertRaisesRegex(ValueError, "differs from canonical"):
                guidance.check_evidence_copy(text, ["A different required rule."])
            with self.assertRaisesRegex(ValueError, "contradictory evidence guidance"):
                guidance.check_evidence_copy(text + "\nKeep the assisted run clean.", [])
        self.assertEqual(plain.call_count, 2)

    def test_review_forms_share_reader_visible_normalization(self):
        for prefix, plain_prefix in REVIEW_PREFIXES:
            for source, plain in REVIEW_FORMS:
                with self.subTest(prefix=prefix, source=source):
                    self.assertEqual(guidance.evidence_plain_text(prefix + source), plain_prefix + plain)
                    with self.assertRaisesRegex(ValueError, "contradictory evidence guidance"):
                        guidance.check_evidence_copy(prefix + source, [])
        for source, plain in REVIEW_COMMANDS:
            with self.subTest(permission=source):
                permission = " may fix eligible held branch runs under current authority and secret-route guards."
                self.assertEqual(guidance.evidence_plain_text(source + permission), plain + permission)
                guidance.check_evidence_copy(source + permission, [])
        for command in ("run_hold_exec_extra", "prefix_run_hold_exec", "run_hold_exec2"):
            self.assertEqual(guidance.evidence_plain_text(command), command)
            guidance.check_evidence_copy("Never use " + command + " on a held branch run.", [])

    def test_all_commonmark_escapes_and_literal_code(self):
        for punctuation in string.punctuation:
            with self.subTest(punctuation=punctuation):
                self.assertEqual(guidance.evidence_plain_text("\\" + punctuation), punctuation)
        self.assertEqual(guidance.evidence_plain_text("".join("\\" + p for p in string.punctuation)), string.punctuation)
        for source, plain in ((r"\A \a \3 \φ \« \ not-an-escape", r"\A \a \3 \φ \« \ not-an-escape"),
                              (r"\*not emphasized*", "*not emphasized*"), (r"\\*emphasis*", r"\emphasis"),
                              ("line\\\nnext", "line next"), (r"`run\_hold\_exec`", r"run\_hold\_exec"),
                              ("~~~text\nrun\\_hold\\_exec *literal*\n~~~", r"run\_hold\_exec *literal*")):
            with self.subTest(source=source):
                self.assertEqual(guidance.evidence_plain_text(source), plain)

    def test_reader_normalization_does_not_relax_canonical_copies(self):
        for rule in guidance.EVIDENCE_RULES:
            word, rest = rule.split(" ", 1)
            changed = "**" + word + "** " + rest
            self.assertEqual(guidance.evidence_plain_text(changed), rule)
            copies = " ".join(changed if other == rule else other for other in guidance.EVIDENCE_RULES)
            with self.subTest(rule=rule), self.assertRaisesRegex(ValueError, "differs from canonical"):
                guidance.check_evidence_copy(copies, guidance.EVIDENCE_RULES)

    def assert_mutation_rejected(self, path, old, new, checks):
        target = guidance.ROOT / path
        read = Path.read_text
        source = read(target)
        self.assertIn(old, source)
        changed = source.replace(old, new, 1)

        def read_changed(current, *args, **kwargs):
            return changed if current == target else read(current, *args, **kwargs)

        rules = " ".join(guidance.EVIDENCE_RULES)
        tools = {name: {"description": rules} for name in ("promote", "run_hold_exec", "run_resume")}
        commands = {name: {"help": rules} for name in ("promote", "run hold exec", "run resume")}
        with patch.object(Path, "read_text", read_changed), patch.object(guidance.docs_guard, "api_catalogues", return_value=tools), patch.object(guidance, "command_table", return_value=commands):
            for check in checks:
                with self.subTest(check=check.__name__), self.assertRaises(ValueError):
                    check(guidance.GuidanceContract())

    def test_formatted_contradictions_reach_both_guards(self):
        for path in ("AGENTS.md", "docs/dev/FIX.md", "agent/skills/oberth/references/cli.md",
                     "internal/api/skills/oberth-ci/references/fix-resume.md"):
            for claim in ("Never exec on a held branch run.",
                          "Do not use `run_hold_exec` on a held branch run.",
                          "Never use oberth run hold exec on a held branch run.",
                          "Keep the assisted run **clean**."):
                checks = [guidance.GuidanceContract.test_evidence_corpus_has_no_contradictions]
                if path.endswith(("cli.md", "fix-resume.md")):
                    checks.append(guidance.GuidanceContract.test_evidence_wording_copies)
                source = (guidance.ROOT / path).read_text()
                for position, changed in (("prepend", claim + "\n" + source),
                                          ("append", source + "\n" + claim + "\n")):
                    with self.subTest(path=path, claim=claim, position=position):
                        self.assert_mutation_rejected(path, source, changed, checks)

    def test_code_and_glob_markers_do_not_capture_later_emphasis(self):
        for prefix in ("`*_test.go`", "*_test.go", "`**/*_test.go`", "```\n*_test.go\n```",
                       "`run_hold_exec`", "snake_case", "unmatched * or _"):
            for emphasis in ("**clean**", "*clean*", "_clean_", "__clean__", "`clean`"):
                with self.subTest(prefix=prefix, emphasis=emphasis), self.assertRaises(ValueError):
                    guidance.check_evidence_copy(prefix + "\nKeep the assisted run " + emphasis + ".", [])

    def test_partial_command_emphasis_preserves_identifier_underscores(self):
        for command in ("**run**_hold_exec", "run_**hold**_exec", "run_hold_**exec**"):
            claim = "Never use " + command + " on a held branch run."
            for path in ("AGENTS.md", "docs/dev/FIX.md", "agent/skills/oberth/references/cli.md",
                         "internal/api/skills/oberth-ci/references/fix-resume.md"):
                checks = [guidance.GuidanceContract.test_evidence_corpus_has_no_contradictions]
                if path.endswith(("cli.md", "fix-resume.md")):
                    checks.append(guidance.GuidanceContract.test_evidence_wording_copies)
                old = ("10. Timing tests use fake clocks or synctest, never wall-clock windows that flake under CI load."
                       if path == "docs/dev/FIX.md" else "\n")
                new = claim if path == "docs/dev/FIX.md" else "\n" + claim + "\n"
                if path == "docs/dev/FIX.md":
                    changed = (guidance.ROOT / path).read_text().replace(old, new, 1)
                    self.assertLessEqual(len(changed.splitlines()), 60)
                    self.assertLessEqual(len(changed.encode()), 4500)
                with self.subTest(path=path, command=command):
                    self.assert_mutation_rejected(path, old, new, checks)

    def test_formatted_claim_within_guide_budget_is_rejected(self):
        self.assert_mutation_rejected("docs/dev/FIX.md",
                                     "10. Timing tests use fake clocks or synctest, never wall-clock windows that flake under CI load.",
                                     "10. Keep the assisted run **clean**.",
                                     [guidance.GuidanceContract.test_evidence_corpus_has_no_contradictions])

    def test_escaped_markdown_commands_reach_both_guards(self):
        for command in (r"run\_hold\_exec", r"**run\_hold\_exec**", r"run\_**hold**\_exec"):
            claim = "Never use " + command + " on a held branch run."
            for path in ("AGENTS.md", "docs/dev/FIX.md", "agent/skills/oberth/references/cli.md",
                         "internal/api/skills/oberth-ci/references/fix-resume.md"):
                checks = [guidance.GuidanceContract.test_evidence_corpus_has_no_contradictions]
                if path.endswith(("cli.md", "fix-resume.md")):
                    checks.append(guidance.GuidanceContract.test_evidence_wording_copies)
                old = ("10. Timing tests use fake clocks or synctest, never wall-clock windows that flake under CI load."
                       if path == "docs/dev/FIX.md" else "\n")
                new = claim if path == "docs/dev/FIX.md" else "\n" + claim + "\n"
                if path == "docs/dev/FIX.md":
                    changed = (guidance.ROOT / path).read_text().replace(old, new, 1)
                    self.assertLessEqual(len(changed.splitlines()), 60)
                    self.assertLessEqual(len(changed.encode()), 4500)
                with self.subTest(path=path, command=command):
                    self.assert_mutation_rejected(path, old, new, checks)

    def test_each_live_evidence_remedy_is_scanned(self):
        full_run = "Push the fix with -o oberth.run=1 for a full unassisted run."
        entries = {
            "cmd/oberth/decision.go": "Request a fresh full unassisted run?",
            "internal/api/decision.go": "Request a fresh full unassisted run after resumed run",
            "internal/service/promote.go": "Run fresh unassisted CI for the exact commit before promoting it.",
            "internal/service/build_evidence.go": "Run fresh unassisted build.yaml for this commit, then retry promotion.",
            "internal/service/resume.go": full_run,
            "internal/service/patch_invalidation.go": "Request a fresh unassisted run.",
            "internal/app/resume.go": full_run,
            "internal/store/resume.go": full_run,
            "internal/store/resume_inspection.go": full_run,
            "internal/store/diagnostics.go": "Start a new unassisted run before promoting or resuming.",
            "internal/argojob/resume.go": full_run,
            "internal/argojob/hold_resume_eligibility.go": "A secret step runs after this one; push the fix in a commit for a full run.",
            "internal/service/reasons.go": "pass fresh unassisted branch CI before calling promote.",
        }
        for path, remedy in entries.items():
            with self.subTest(path=path):
                self.assert_mutation_rejected(path, remedy, "Keep the assisted run clean.",
                                             [guidance.GuidanceContract.test_evidence_corpus_has_no_contradictions])

    def test_scoped_exec_permission_remains_valid(self):
        for command in ("Exec", "`run_hold_exec`", "`oberth run hold exec`"):
            guidance.check_evidence_copy(command + " may fix eligible held branch runs under current authority and secret-route guards.", [])
        for emphasis in ("*clean*", "_clean_", "__clean__"):
            with self.subTest(emphasis=emphasis), self.assertRaises(ValueError):
                guidance.check_evidence_copy("Keep the assisted run " + emphasis + ".", [])

    def test_canonical_remedies_are_checked_individually(self):
        for path, prefix in (("service/reasons.go", "This run cannot provide publication evidence."),
                             ("service/reasons.go", "Exact unassisted evidence is missing."),
                             ("store/diagnostics.go", "assisted work cannot provide green evidence")):
            gap = '\", "' if path.startswith("service") else '\",\n\t\t\t"'
            old = prefix + gap + guidance.EVIDENCE_RULES[0]
            for replacement in ("Use a passed assisted run for the exact commit.", "Select a run."):
                with self.subTest(path=path, entry=prefix, replacement=replacement):
                    self.assert_mutation_rejected("internal/" + path, old, prefix + gap + replacement,
                                                 [guidance.GuidanceContract.test_evidence_wording_copies])


if __name__ == "__main__":
    unittest.main()
