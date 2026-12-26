"""Check first-run commands, server loop authority and evidence wording for drift."""
import copy
import json
import functools
import importlib.util
import os
import subprocess
import tempfile
from pathlib import Path
import re
import shlex
import unittest
from evidence_text import evidence_plain_text


ROOT = Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("docs_guard", ROOT / "hack/test_docs.py")
docs_guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(docs_guard)


@functools.lru_cache(maxsize=1)
def command_table():
    executable = os.environ.get("OBERTH_CLI")
    if executable:
        return read_command_table(executable)
    with tempfile.TemporaryDirectory(prefix="oberth-guidance-") as directory:
        executable = str(Path(directory) / "oberth")
        docs_guard.run(["go", "build", "-p=1", "-o", executable, "./cmd/oberth"])
        return read_command_table(executable)

def read_command_table(executable):
    rows = json.loads(docs_guard.run([executable, "help", "-o", "json"]))["commands"]
    for name in ("promote", "run hold exec", "run resume"):
        rows[name]["help"] = docs_guard.run([executable, "help", *name.split()])
    return rows

def server_instructions():
    base = ROOT / "internal/api/skills/oberth-ci"
    return "\n".join(p.read_text() for p in (base / "SKILL.md", *sorted((base / "references").glob("*.md")))).replace("{{server-version}}", "test-build")

def installed_instructions():
    base = ROOT / "agent/skills/oberth"
    return "\n".join(p.read_text() for p in (base / "SKILL.md", *sorted((base / "references").glob("*.md"))))


def check_command(command, commands):
    names = [name for name in commands if command == name or command.startswith(name + " ")]
    if not names:
        raise ValueError("unknown command: " + command)
    name = max(names, key=len)
    row = commands[name]
    args = shlex.split(command[len(name):])
    positionals = 0
    while args:
        token = args.pop(0)
        if token == "<":
            break
        if token.startswith("--"):
            flag, equal, _ = token.partition("=")
            if flag not in row["flags"]:
                raise ValueError("unknown flag for " + name + ": " + flag)
            if row["flags"][flag] and not equal:
                if not args or args.pop(0).startswith("--"):
                    raise ValueError("flag value missing: " + flag)
        else:
            positionals += 1
    if not row["args"][0] <= positionals <= row["args"][1]:
        raise ValueError("invalid argument count for " + name)


def check_commands(text, commands):
    reference = r"(?<![\w/-])oberth[ \t]+([a-z][a-z-]*(?:[ \t]+[a-z][a-z-]*)?)"
    for code in re.findall(r"`([^`]+)`", text):
        if code.startswith("git "):
            check_git_example(code)
            text = text.replace(f"`{code}`", "")
        match = re.search(reference, code)
        if match:
            check_command(code[match.start() + len("oberth "):], commands)
    prose = re.sub(r"`[^`]+`", "", text)
    for match in re.finditer(reference, prose):
        remainder = prose[match.start():].split("\n", 1)[0]
        if "<" in remainder and ">" in remainder:
            check_command(remainder[len("oberth "):remainder.rfind(">") + 1], commands)
        words = match.group(1).split()
        if words[0] not in commands and not any(name.startswith(words[0] + " ") and words == name.split() for name in commands):
            raise ValueError("unknown command in prose: " + match.group(0))
    for line in text.splitlines():
        # Commands own their inline flags; prose must identify that command too.
        prose_line = re.sub(r"`[^`]*\boberth\b[^`]*`|`sh [^`]*fetch-oberth[^`]*`", "", line)
        flags = re.findall(r"--[a-z][a-z-]*", prose_line)
        if not flags:
            continue
        context = re.search(r"(?:on|to|for) (install|repo add)\b", prose_line)
        if not context or any(flag not in commands[context.group(1)]["flags"] for flag in flags):
            raise ValueError("unknown or unattributed prose flag")


@functools.lru_cache(maxsize=16)
def check_git_example(command):
    words = shlex.split(command.replace("<new-branch>", "skill-check"))
    push = words[:3] == ["git", "push", "oberth"]
    if not push and words != ["git", "branch", "--list"]:
        raise ValueError("unknown Git command: " + command)
    with tempfile.TemporaryDirectory(prefix="oberth-skill-git-") as directory:
        source, remote = Path(directory) / "source", Path(directory) / "remote"
        # Keep the examples in the temporary repository, including actual pushes.
        env = {**{k: v for k, v in os.environ.items() if not k.startswith("GIT_")}, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
               "GIT_TERMINAL_PROMPT": "0"}
        setup = [["init", "--quiet", "--initial-branch=main", str(source)]]
        if push:
            setup.extend([
                ["init", "--quiet", "--bare", str(remote)],
                ["-C", str(remote), "config", "receive.advertisePushOptions", "true"],
                ["-C", str(source), "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "commit", "--quiet", "--allow-empty", "-m", "Skill push fixture"],
                ["-C", str(source), "remote", "add", "oberth", str(remote)],
            ])
        for args in setup:
            docs_guard.run(["git", *args], env=env, timeout=30)
        # A dry run with push options can die of SIGPIPE inside Git; the remote is ours.
        result = subprocess.run(["git", "-C", str(source), *words[1:]],
                                env=env, capture_output=True, text=True, timeout=30)
        if result.returncode:
            raise ValueError("invalid Git example:\nstdout:\n" + result.stdout + "\nstderr:\n" + result.stderr)


REGISTRATION_RULES = (
    "absolute executable path printed by fetch-oberth",
    "Reject a checkout executable or a relative path.",
    "register exactly its absolute executable path",
)


def check_registration(skill):
    if any(rule not in skill for rule in REGISTRATION_RULES):
        raise ValueError("registration must use the verified absolute executable")


def check_invocations(text, tools):
    # Argument schemas are exercised by the Go guard through the live registry.
    code = r"`[^`\n]+`"
    for span in re.findall(code, text):
        match = re.fullmatch(r"([a-z][a-z0-9_]*)\s+(.+)", span[1:-1])
        if not match and not re.search(r"[{}]", span):
            continue
        if match and match[1] in ("git", "oberth", "sh", "command", "claude", "codex", "agy"):
            continue
        if not match or match[1] not in tools:
            raise ValueError("unchecked skill invocation: " + span)
        if not isinstance(json.loads(match[2]), dict):
            raise ValueError("skill arguments must be an object")
    if re.search(r"[{}]", re.sub(code, "", text)):
        raise ValueError("unchecked skill invocation outside inline code")


def check_guidance(skill, instructions, commands=None):
    check_registration(skill)
    commands = command_table() if commands is None else commands
    tools = docs_guard.api_catalogues()
    events, enums = docs_guard.enum_catalogues()
    declarations = (ROOT / "internal/stepmodel/enums.go").read_text()
    actions = set(re.findall(r'Retry\w+\s+RetryAction\s+=\s+"([a-z_]+)"', declarations))
    for text in (skill, instructions):
        check_evidence_copy(text, [])
        check_commands(text, commands)
        check_invocations(text, tools)
        errors = docs_guard.corpus_checks(text, commands, tools, events, enums)
        if errors:
            raise ValueError("; ".join(errors))
        # The host's prescribed Task-handle reads replace model timer loops.
        workflow = text.replace("Never poll or sleep.", "")
        if re.search(r"\bsleep\b|\bpoll(?:ing)?\b|every\s+(?:\d+\s*s\b|minute\b)|until (?:it passes|green)", workflow, re.I):
            raise ValueError("timer or repeated snapshot guidance")
    if "events_wait" not in instructions or any(action not in instructions for action in actions):
        raise ValueError("missing event wait or retry action")
    if "once per code change" not in instructions or "then stop and tell the person" not in instructions:
        raise ValueError("missing rerun bound")
    if any(tool in skill for tool in ("events_wait", "run_rerun", "run_hold_list")):
        raise ValueError("duplicated server loop")

# Canonical evidence wording, checked on each surface by this existing guard.
EVIDENCE_RULES = (
    "Use a passed unassisted run for the exact commit.",
    "An assisted run is never promotion evidence.",
    "Fix live in the held step for workspace repairs, resume to verify, then commit the fix and push unassisted.",
    "Exec may fix eligible held branch runs under current authority and secret-route guards.",
    "Assist opt-in with all steps passing and no interventions stays ordinary evidence.",
)

def check_evidence_copy(text, rules):
    canonical = " ".join(text.split())
    if any(rule not in canonical for rule in rules):
        raise ValueError("evidence wording differs from canonical rules")
    check_evidence_contradictions(text)


@functools.lru_cache(maxsize=2048)
def check_evidence_contradictions(text):
    text = evidence_plain_text(text)
    text = re.sub(r"\boberth run hold exec\b", "run_hold_exec", text, flags=re.I)
    contradictions = (
        r"(?:assisted run[^.;]*\b(?:must|should|needs? to)[^.;]*\b(?:stay|remain|keep)[^.;]*\bclean\b|\bkeep\s+(?:the\s+|an?\s+)?assisted\s+runs?\s+clean\b)",
        r"(?:never|do not|must not|cannot|can't|forbid\w*)\s+(?:use\s+)?(?:exec|run_hold_exec)\b[^.;]*\bheld\b[^.;]*\bbranch\b",
        r"held branch run[^.;]*\b(?:exec|run_hold_exec)[^.;]*\b(?:forbidden|prohibited|not allowed)\b",
        r"(?:exec|run_hold_exec)[^.;]*\b(?:forbidden|prohibited|not allowed)\b[^.;]*\bheld\b[^.;]*\bbranch\b",
    )
    if any(re.search(pattern, text, re.I) for pattern in contradictions):
        raise ValueError("contradictory evidence guidance")

class IssuePriorityGuidance(unittest.TestCase):
    def test_product_guidance_omits_owner_process(self):
        for name in ("internal/api/skills/oberth-ci/references/observe.md", "docs/agents.md"):
            text = " ".join((ROOT / name).read_text().split())
            for phrase in ("high = P1 (broken, insecure, data at risk)",
                           "medium = P2 and what the owner asks now", "low = minor findings",
                           "File low findings; never drop them"):
                self.assertNotIn(phrase, text, name)


class GuidanceContract(unittest.TestCase):
    def test_host_handshake_matrix(self):
        text = (ROOT / "docs/agents.md").read_text()
        header = "| Host | Handshake | Waits | Channel |"
        self.assertEqual(text.count(header), 1)
        table = text.split(header, 1)[1].split("\n\n", 1)[0]
        for host in ("Claude Code", "Codex", "Other MCP hosts"):
            self.assertIn(host, table)
        self.assertIn("resource read", table.lower())
        self.assertNotIn("coordinator's post-deploy walk", text)
        self.assertNotIn("Unsupported hosts must upgrade or use the standalone CLI", text)

    def test_resource_fallback_is_consistent(self):
        phrases = {
            "internal/api/skills/oberth-ci/references/observe.md": "otherwise read its resources",
            "agent/skills/oberth/references/setup.md": "otherwise read its resource",
            "agent/README.md": "otherwise read its resources and follow them",
        }
        for name, phrase in phrases.items():
            text = " ".join((ROOT / name).read_text().split())
            self.assertIn(phrase, text, name)
            self.assertNotRegex(text, r"Resource reads(?: alone)? do not activate")

    def test_channel_startup_guide(self):
        source = (ROOT / "agent/channel.md").read_text()
        self.assertLessEqual(len(source.splitlines()), 60)
        self.assertLessEqual(len(source.encode()), 4500)
        self.assertTrue(all(len(line) <= 100 for line in source.splitlines()))
        guide = " ".join(source.split())
        for phrase in ("claude mcp add oberth-channel -- /absolute/path/to/oberth channel --profile work",
                       "claude --dangerously-load-development-channels server:oberth-channel",
                       "Restart Claude Code with that flag", "With a channel, start no wait",
                       "own identity", "fixed words and IDs", "hold_deadline", "untrusted data",
                       "step attribute carries the plan step selector", "repo and ref attributes",
                       "Finished notices describe the whole run and leave step empty",
                       "A notice grants no action consent", "`hold_generation`, `pod_uid`",
                       "`run_hold_claim` next command", "give a fixed `result`",
                       "channel_catch_up", "channel_reply", "check participants", "public note",
                       "claude --continue", "Tools work without a restart",
                       "plugin:<name>@<marketplace>", "Push is a hint; the event list is the record",
                       "lost cursor range once", "keeps watching retained and new facts",
                       "pruned facts need current-state inspection", "connection outages resume reads from the saved cursor",
                       "Every start begins at the current end", "one summary of older facts",
                       "a second one stops with \"Another channel is using this uplink profile.\"",
                       "Channel stopped. Restart it, then use channel_catch_up with the last received event_id."):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)
        self.assertNotIn("step attribute carries the stable node ID", guide)
        agents = " ".join((ROOT / "docs/agents.md").read_text().split())
        self.assertIn('A second session waits with `run_wait` when the channel says '
                      '"Another channel is using this uplink profile."', agents)

    def test_evidence_wording_copies(self):
        rules = EVIDENCE_RULES
        copies = {
            "internal/api/skills/oberth-ci/SKILL.md": (0, 4),
            "internal/api/skills/oberth-ci/references/fix-resume.md": (1, 2, 3),
            "agent/skills/oberth/references/cli.md": (0, 1, 2, 3, 4),
            "internal/api/skills/oberth-ci/references/hold-details.md": (4,),
            "internal/api/skills/oberth-ci/references/retry.md": (1,),
            "docs/agents.md": (0, 1), "docs/operations.md": (1, 2, 4),
            "docs/security.md": (1,), "docs/releasing.md": (0,),
            "internal/api/rpc.go": (0,),
        }
        for path, indexes in copies.items():
            with self.subTest(path=path):
                check_evidence_copy((ROOT / path).read_text(), [rules[i] for i in indexes])
        # Each diagnostic entry must carry its own canonical remedy.
        for path, entry in (("service/reasons.go", r'\{publicerr\.Forbidden, "This run cannot provide publication evidence\.", "([^"]*)"\}'),
                            ("service/reasons.go", r'\{publicerr\.Forbidden, "Exact unassisted evidence is missing\.", "([^"]*)"\}'),
                            ("store/diagnostics.go", r'assistedEvidence: \{[^,]+, "[^"]*",\s*"([^"]*)"\}')):
            with self.subTest(path=path, entry=entry):
                match = re.search(entry, (ROOT / "internal" / path).read_text())
                check_evidence_copy(match[1] if match else "", [rules[0]])
        for tool, command, indexes in (("promote", "promote", (0,)),
                                        ("run_hold_exec", "run hold exec", (1, 3)),
                                        ("run_resume", "run resume", (1, 2))):
            for surface, text in (("MCP", docs_guard.api_catalogues()[tool]["description"]),
                                  ("CLI", command_table()[command]["help"])):
                with self.subTest(surface=surface, tool=tool):
                    check_evidence_copy(text, [rules[i] for i in indexes])

    def test_evidence_corpus_has_no_contradictions(self):
        paths = {ROOT / "AGENTS.md", ROOT / "README.md"}
        # Include scoped runtime remedies outside the central catalogues.
        paths.update(p for directory in ("internal", "cmd/oberth")
                     for p in (ROOT / directory).rglob("*.go") if not p.name.endswith("_test.go"))
        for directory in ("agent/skills", "internal/api/skills", "docs", "hack/train"):
            paths.update((ROOT / directory).rglob("*.md"))
        for path in sorted(paths):
            with self.subTest(path=path.relative_to(ROOT)):
                check_evidence_copy(path.read_text(), [])
        for name, tool in docs_guard.api_catalogues().items():
            with self.subTest(tool=name):
                check_evidence_copy(tool["description"], [])

    def test_evidence_contradictions_are_rejected(self):
        rules = EVIDENCE_RULES
        for rule in rules:
            with self.subTest(missing=rule), self.assertRaises(ValueError):
                check_evidence_copy(" ".join(other for other in rules if other != rule), rules)
        for contradiction in ("Keep the assisted run clean.", "An assisted run must stay clean.",
                              "An assisted run should remain clean for promotion.",
                              "Never exec on a held branch run.", "Do not use run_hold_exec on a held branch run.",
                              "On a held branch run, exec is forbidden.", "Exec is forbidden on held branch runs."):
            with self.subTest(contradiction=contradiction), self.assertRaises(ValueError):
                check_evidence_copy(" ".join(rules) + " " + contradiction, rules)

    def test_release_delegation_documents_exact_repository_scope(self):
        text = " ".join((ROOT / "docs/operations.md").read_text().split())
        self.assertIn("Only exact repositories are supported; upstream-scoped delegations are unavailable.", text)

    def test_patch_guidance_matches_inline_delivery(self):
        for path, phrase in (("internal/api/skills/oberth-ci/references/patch.md", "patch is inline source"),
                             ("agent/skills/oberth/references/cli.md", "complete combined patch inline")):
            with self.subTest(path=path):
                text = (ROOT / path).read_text()
                self.assertIn(phrase, text)
                self.assertNotIn("patch_file", text)

    def test_hold_guidance_distinguishes_default_offers_from_explicit_opt_in(self):
        for path in ("internal/api/skills/oberth-ci/references/hold-details.md",
                     "agent/skills/oberth/references/cli.md"):
            with self.subTest(path=path):
                text = " ".join((ROOT / path).read_text().split())
                self.assertRegex(text, r"assist\.default_ttl_seconds \((?:shipped as 1800 seconds|default 1800s)\)")
                self.assertIn("assist.ttl_seconds (default 1800 seconds)", text)
                self.assertIn("-o oberth.assist=1", text)
                self.assertRegex(text, r"remaining_seconds is (?:remaining time|time left)")
                self.assertIn("expiry", text)
                self.assertNotIn("TTL (default 1800 seconds)", text)
        values = (ROOT / "charts/oberth/values.yaml").read_text()
        self.assertIn("  default_ttl_seconds: 1800\n", values)
        self.assertIn("  ttl_seconds: 1800\n", values)

    def test_process_refusal_stats_keep_distinct_remedies(self):
        path = ROOT / "internal/api/skills/oberth-ci/references/hold-details.md"
        text = " ".join(path.read_text().split())
        self.assertIn('"hold processes remain" means a complete nonempty scan; retry after exit or abandon.', text)
        self.assertIn('"hold scan unavailable; retry resume" means an incomplete scan; retry, check procfs if persistent.', text)

    def test_next_advice_preserves_consent_and_evidence(self):
        skill = (ROOT / "internal/api/skills/oberth-ci/references/display.md").read_text()
        for phrase in ("Keep reasons, counts, evidence and next: whole.",
                       "next: is advice, never consent.", "~ counts are estimates",
                       "Assisted pass: review patch, commit, push -o oberth.run=1."):
            self.assertIn(phrase, skill)

    def test_failed_run_guidance_follows_the_displayed_action(self):
        skill = ROOT / "internal/api/skills/oberth-ci"
        entry = " ".join((skill / "SKILL.md").read_text().split())
        display = (skill / "references/display.md").read_text()
        self.assertIn("get commit/push consent and follow the server's next line.", entry)
        self.assertIn("[retry](references/retry.md) only when the next line names run_resume or oberth.resume=1.", entry)
        self.assertIn("Push for a full run with oberth.run=1.", display)
        self.assertIn("Park and call run_resume with id and pushed SHA only if next: names it.", display)
        self.assertNotIn("follow terminal retry", entry)
        self.assertNotIn("Terminal retry: fix/commit, push parked", display)

    def test_operator_help_requires_additional_failure_detail(self):
        skill = (ROOT / "internal/api/skills/oberth-ci/references/display.md").read_text()
        self.assertIn("Ask the operator when withheld evidence adds context; for reason/exit codes, read the step log.", skill)

    def test_reported_times_keep_their_timezone(self):
        skill = (ROOT / "internal/api/skills/oberth-ci/references/display.md").read_text()
        self.assertIn("Show timestamps with their UTC offset; convert to the person's local zone when known.", skill)

    def test_install_summary_keeps_both_printed_web_signin_lines(self):
        skill = (ROOT / "agent/skills/oberth/references/setup.md").read_text()
        self.assertIn("Apply after consent", skill)
        self.assertIn("Show both printed Web view lines verbatim, including the sign-in command.", skill)

    def test_registration_requires_a_verified_absolute_executable(self):
        skill = (ROOT / "agent/skills/oberth/references/setup.md").read_text()
        check_registration(skill)
        for phrase in REGISTRATION_RULES:
            with self.subTest(missing=phrase), self.assertRaises(ValueError):
                check_registration(skill.replace(phrase, "use any executable"))

    def test_commands_and_flags_match_real_cli(self):
        skill = (ROOT / "agent/skills/oberth/SKILL.md").read_text()
        self.assertLess(len(skill.splitlines()), 100)
        self.assertTrue(skill.startswith("---\nname: oberth\ndescription:"))
        try:
            check_guidance(installed_instructions(), server_instructions())
        except ValueError as error:
            self.fail(str(error))

    def test_installed_skill_has_connection_and_cli_fallback(self):
        skill = " ".join(installed_instructions().split())
        for phrase in ("claude mcp add oberth --", "codex mcp add oberth --",
                       "Plugins supply this skill, not an MCP server entry.",
                       "Observation Tasks are required.", "oberth run wait <run>",
                       "oberth run hold list <run>", "--hold-generation <generation>",
                       "oberth run hold release <run>", "sibling temporary file",
                       "uplinks_may_promote: true", "no interventions", "TTL expiry"):
            self.assertIn(phrase, skill)

    def test_resume_refusals_without_dispatch_do_not_count(self):
        # Each transport keeps the rule once, in its repair procedure, not its entry point.
        for path in ("agent/skills/oberth/references/cli.md",
                     "internal/api/skills/oberth-ci/references/hold-details.md", "docs/operations.md"):
            text = " ".join((ROOT / path).read_text().lower().split())
            with self.subTest(path=path):
                self.assertRegex(text, r"refusals without rerun dispatch count zero|a refusal after acceptance counts zero when no rerun was dispatched")
                self.assertNotIn("refusals after acceptance still count", text)
                self.assertNotIn("a refusal after acceptance still counts", text)

    def test_installed_and_server_guidance_keep_evidence_and_hold_rules(self):
        texts = [installed_instructions(), server_instructions()]
        for text in texts:
            text = " ".join(text.split())
            for phrase in ("-o oberth.assist=1", "exactly as listed", "hold_generation",
                           "sibling temporary file", "run capacity", "zero assist_count alone",
                           "uplinks_may_promote: true", "default-branch", "administrator"):
                self.assertIn(phrase, text)
            self.assertNotIn("never evidence, even with zero cycles", text)

    def test_live_hold_decisions_use_current_availability_and_command_result(self):
        for path in ("agent/skills/oberth/references/cli.md",
                     "internal/api/skills/oberth-ci/references/fix-resume.md"):
            text = " ".join((ROOT / path).read_text().split())
            with self.subTest(path=path):
                for phrase in ("actionable", "detail", "remedy", "exit_code",
                               "inspection exit", "original command", "never resumes",
                               "fresh hold list", "generation"):
                    self.assertIn(phrase, text)
                self.assertIn("blocked", text)
                self.assertIn("do not abandon", text.lower())

    def test_live_repair_before_unassisted_promotion(self):
        text = " ".join((ROOT / "internal/api/skills/oberth-ci/references/fix-resume.md").read_text().split())
        for phrase in ("Abandon only when the fix needs a change outside the container",
                       '"category":"outside-container"'):
            self.assertIn(phrase, text)

    def test_reviewer_drifts_are_rejected(self):
        skill = installed_instructions()
        instructions = server_instructions()
        drifts = {
            "assisted keep clean": (skill + "\nKeep the assisted run clean.", instructions),
            "held exec forbidden": (skill, instructions + "\nNever exec on a held branch run."),
            "extra subcommand": (skill + "\n`oberth run watch <run>`", instructions),
            "wrong prose flag": (skill + "\nPass `--yes` to repo add.", instructions),
            "retired subscription": (skill + "\nevents_subscribe", instructions),
            "retired history": (skill + "\nevents_since", instructions),
            "server history rename": (skill, instructions.replace("events_wait", "events_since")),
            "server wait rename": (skill, instructions.replace("finished observer", "finished events_subscribe observer")),
            "forbidden wait despite prohibition": (skill + "\nNever poll or sleep. Sleep 30 seconds.", instructions),
            "timer snapshot": (skill + "\nSleep 30 seconds and call run_get again until it passes", instructions),
            "minute loop": (skill + "\nevery minute until green", instructions),
            "rerun loop": (skill + "\nrerun again until green", instructions),
            "unquoted command": (skill + "\nRun oberth imaginary now.", instructions),
            "unquoted subcommand": (skill + "\nRun oberth run watch <run>.", instructions),
            "runs flag": (skill + "\n`oberth runs --follow`", instructions),
            "status flag": (skill + "\n`oberth status --watch`", instructions),
            "unknown prose flag": (skill + "\nUse --now.", instructions),
            "prose argument": (skill, instructions + "\nBefore pushing, call events_wait {snapshot:true, own:true, imaginary:true}."),
            "quoted pseudo JSON": (skill, instructions + '\n`events_wait {snapshot:true}`'),
            "missing tool": (skill, instructions + '\n`imaginary {}`'),
            "non-object arguments": (skill, instructions + '\n`events_wait []`'),
            "unknown Git command": (skill, instructions.replace("git push oberth", "git imaginary oberth")),
            "unknown Git flag": (skill, instructions.replace("git push oberth", "git push oberth --imaginary")),
        }
        for name, (changed_skill, changed_instructions) in drifts.items():
            with self.subTest(drift=name), self.assertRaises(ValueError):
                check_guidance(changed_skill, changed_instructions)
        for name in ("removed command", "renamed flag"):
            changed = copy.deepcopy(command_table())
            if name == "removed command":
                del changed["join"]
            else:
                changed["install"]["flags"]["--cluster"] = changed["install"]["flags"].pop("--context")
            with self.subTest(drift=name), self.assertRaises(ValueError):
                check_guidance(skill, instructions, changed)

    def test_server_owns_wait_retry_and_assistance_rules(self):
        text = " ".join(server_instructions().split())
        for phrase in ("next_after_id", "snapshot_needed", "holds_drained", "after_task", "finished observer", "retry_hint", "current availability", "run_hold_exec", "run_patch", "last hold before final resume", "release with run_hold_release", "Never replay an exec", "unassisted", "verbatim", "unknown hint", "run_next"):
            self.assertIn(phrase, text)
        for removed in ("run_continue", "run_hold_patch", "abandon_at"):
            self.assertNotIn(removed, text)
        for field in ("kinds", "own", "after_id", "timeout_s"):
            self.assertIn('json:"' + field, (ROOT / "internal/apicontract/observation_args.go").read_text())

    def test_skill_names_the_shipped_resume_mode(self):
        text = server_instructions()
        implementation = (ROOT / "internal/app/resume.go").read_text()
        binding = (ROOT / "internal/nativebinding/resume.go").read_text()
        self.assertIn('func (p ResumePlan) Mode() string { return "retry" }', binding)
        self.assertIn("Mode: plan.Mode()", implementation)
        self.assertNotIn("plan.InPod", implementation)
        self.assertIn("const AssistEnabled = true", (ROOT / "internal/admissioncontract/plan.go").read_text())
        self.assertIn("const assistEnabled = admissioncontract.AssistEnabled", (ROOT / "internal/app/messages.go").read_text())
        self.assertEqual(set(re.findall(r'mode:"([^"]+)"', text)), {"retry"})
        self.assertIn("Held-step assistance is enabled for eligible branch runs by default", text)
        self.assertIn("assist and secret-route guards", text)
        self.assertNotIn("committed parked F ->", text)
        self.assertNotIn('mode:"in-pod"', text)

    def test_current_guidance_removes_live_checkout_handoff(self):
        paths = [ROOT / "agent/skills/oberth/SKILL.md", ROOT / "README.md",
                 *sorted((ROOT / "docs").glob("*.md")),
                 *sorted((ROOT / "docs/plans").glob("c*-*.md")),
                 *sorted((ROOT / "internal/api/skills/oberth-ci").rglob("*.md"))]
        old = ("push the authored fix and release", "push the fix, then release",
               "push an authored fix, then use `run hold release`",
               "no in-place retry or file-patch tool", "listing or releasing preserves evidence",
               "committed parked F ->", 'mode:"in-pod"', "retry/in-pod mode",
               "Tracked files and Git metadata reset to F", "Tracked checkout resets to F",
               "R1 is final at handoff", "R1 freezes at handoff",
               "In-pod acceptance atomically finishes", "In-pod handoff leaves R1 final")
        for path in paths:
            text = " ".join(path.read_text().split())
            for phrase in old:
                with self.subTest(path=path.relative_to(ROOT), old=phrase):
                    self.assertNotIn(phrase.lower(), text.lower())

    def test_references_are_conditional_and_reused(self):
        installed = (ROOT / "agent/skills/oberth/SKILL.md").read_text()
        server = (ROOT / "internal/api/skills/oberth-ci/SKILL.md").read_text()
        for phrase in ("only to fetch", "only when MCP is unavailable"):
            self.assertIn(phrase, installed)
        for phrase in ("once before reporting the first run fact", "only before handling a held notice",
                       "only for gaps", "no reference needs rereading"):
            self.assertIn(phrase, server)
        for entry in (installed, server):
            self.assertNotIn("complete combined patch", entry)
            self.assertNotIn("sibling temporary file", entry)
        # One owner per transport: loading a reference must not repeat its summary.
        for instructions in (installed_instructions(), server_instructions()):
            self.assertEqual(instructions.lower().count("complete combined patch"), 1)
            self.assertEqual(instructions.lower().count("push without a run"), 1)

    def test_one_rule_for_loading_the_skill(self):
        rule = "Load the skill once per session and again when the server version changes"
        for path in ("agent/skills/oberth/SKILL.md", "agent/README.md", "docs/agents.md",
                     "internal/api/skills/oberth-ci/references/observe.md", "docs/plans/c12-agent-client.md"):
            with self.subTest(path=path):
                self.assertEqual(" ".join((ROOT / path).read_text().split()).count(rule), 1)
        paths = [ROOT / "agent/README.md", *(ROOT / "agent/skills").rglob("*.md"), *(ROOT / "docs").glob("*.md"),
                 *(ROOT / "docs/plans").glob("c*-*.md"), *(ROOT / "internal/api/skills").rglob("*.md")]
        for path in paths:
            text = " ".join(path.read_text().split())
            with self.subTest(path=path.relative_to(ROOT)):
                self.assertNotRegex(text, r"(?i)do not reload|reload the (?:skill|originating)|versioned (?:skill|manifest|resource|SKILL)")
                # A host keeps the address for a whole session, so no text may show one with a version.
                self.assertNotRegex(text, r"skill://oberth/(?!oberth-ci/)")

    def test_one_rule_for_waits_with_a_channel(self):
        for path in ("agent/skills/oberth/SKILL.md", "internal/api/skills/oberth-ci/SKILL.md",
                     "agent/channel.md", "docs/plans/c12-agent-client.md"):
            with self.subTest(path=path):
                text = " ".join((ROOT / path).read_text().split())
                self.assertEqual(text.count("With a channel, start no wait"), 1)
                self.assertNotRegex(text, r"no events_wait|second background")

    def test_not_found_troubleshooting_names_both_connections(self):
        phrase = "MCP and CLI disagree? Compare `oberth system status` with the MCP server identity."
        for text in (installed_instructions(), server_instructions()):
            self.assertIn(phrase, text)

    def test_skill_line_widths(self):
        skills = [*sorted((ROOT / "agent/skills/oberth").rglob("*.md")),
                  *sorted((ROOT / "internal/api/skills/oberth-ci").rglob("*.md"))]
        for path in skills:
            for number, line in enumerate(path.read_text().splitlines(), 1):
                with self.subTest(path=path.relative_to(ROOT), line=number):
                    self.assertLessEqual(len(line), 100)

    def test_release_origin_snapshot_matches_canonical_constant(self):
        result = subprocess.run(["python3", str(ROOT / "hack/release-origin.py"), "--check"], cwd=ROOT, text=True, capture_output=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_origin_generator_rejects_duplicate_assignments_and_missing_constant(self):
        script = (ROOT / "agent/skills/oberth/fetch-oberth").read_text()
        for suffix in ("\norigin=other\n", "\n  origin=other\n", "\n\torigin=${RELEASE_ORIGIN}\n", "\nversion_pattern=other\n", None):
            with self.subTest(suffix=suffix), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                for name in ("hack/release-origin.py", "internal/releaseverify/origin.go", "internal/workflowpolicy/release-version.pattern"):
                    target = root / name
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_text((ROOT / name).read_text())
                target = root / "agent/skills/oberth/fetch-oberth"
                target.parent.mkdir(parents=True)
                target.write_text(script + (suffix or ""))
                if suffix is None:
                    (root / "internal/releaseverify/origin.go").unlink()
                result = subprocess.run(["python3", str(root / "hack/release-origin.py"), "--check"], text=True, capture_output=True, timeout=30)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("Traceback", result.stderr)
                self.assertLessEqual(len(result.stderr.strip()), 80)

    def test_message_catalogue_is_complete_and_short(self):
        script = (ROOT / "agent/skills/oberth/fetch-oberth").read_text()
        pairs = re.findall(r"fail '([^']*)' '([^']*)'", script)
        self.assertGreater(len(pairs), 15)
        self.assertEqual(script.count("fail '"), len(pairs))
        for reason in re.findall(r"lock_failed '([^']*)'", script):
            pairs.append((reason, "Check ~/.local/bin/.oberth-fetch-lock; retry after its owner exits."))
        for tool in ("openssl", "awk", "uname"):
            pairs.append(("Missing " + tool + ".", "Install it, then retry."))
        for reason, remedy in pairs:
            self.assertLessEqual(len(reason), 80)
            self.assertLessEqual(len(remedy), 120)
            self.assertFalse(reason.endswith(("...", "…")))
            self.assertFalse(remedy.endswith(("...", "…")))


if __name__ == "__main__":
    unittest.main()
