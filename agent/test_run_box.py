"""Bind the run box's executable, profile default, CLI calls and JSON projection to public contracts."""
import json
from pathlib import Path
import re
import unittest

from test_guidance import check_command, command_table


ROOT = Path(__file__).resolve().parent.parent
AGENT = ROOT / "agent"


def struct_fields(file, name):
    text = (ROOT / file).read_text().split("type " + name + " struct {", 1)[1].split("\n}", 1)[0]
    return set(re.findall(r'json:"([^",]+)', text))


def check_calls(client, commands):
    calls = re.findall(r"json\(\$, connection, \[([^\]]+)\]\)", client)
    if len(calls) != 1:
        raise ValueError("expected the sole list JSON call")
    for call in calls:
        call = call.replace("String(count)", "'3'")
        call = re.sub(r"\bid\b", "'cad7d9ec'", call)
        args = re.findall(r"'([^']+)'", call)
        check_command(" ".join(args + ["--json"]), commands)
    flags = set(re.findall(r"'(--[a-z-]+)'", re.sub(r"const BINDING = \[[^\]]+\]", "", client)))
    if flags != {"--limit", "--json"}:
        raise ValueError("unchecked CLI flags")
    envelopes = re.findall(r"as \{ ([^}]+) \}", client)
    if len(envelopes) != 1:
        raise ValueError("expected the list envelope")
    for body, result in zip(envelopes, ("RunPage",)):
        envelope = set(re.findall(r"(\w+)\?:", body))
        if not envelope or envelope - struct_fields("internal/apicontract/results.go", result):
            raise ValueError("unknown " + result + " JSON field")
    if (client.count("$.process.run(") != 2 or "[connection.executable, ...args, '--json']" not in client
            or "const executable = await checkedExecutable($, options)" not in client
            or "return names.map(profile => ({ executable, profile }))" not in client):
        raise ValueError("all execution must use the configured absolute executable")
    check_defaults(client)


def check_defaults(client):
    """The unset executable and profile are the fetcher's install and the bridge's checkout binding."""
    if "$.process.run(BINDING, " not in client:
        raise ValueError("the only other process is the checkout binding read")
    binding = re.search(r"const BINDING = \[([^\]]+)\]", client).group(1)
    key = re.findall(r"'([^']+)'", binding)
    if key[:4] != ["git", "config", "--local", "--get"] or len(key) != 5:
        raise ValueError("the binding read must be one local git config key")
    for source in ("cmd/oberth/join_checkout.go", "cmd/oberth/mcp_profile.go"):
        if '"' + key[4] + '"' not in (ROOT / source).read_text():
            raise ValueError("binding key differs from the one join writes and the bridge reads")
    installed = re.search(r"const INSTALLED = '([^']+)'", client).group(1)
    fetcher = (AGENT / "skills/oberth/fetch-oberth").read_text()
    directory, name = installed.rsplit("/", 1)
    if "bin=$HOME" + directory + "\n" not in fetcher or 'at %s/' + name + ' (signature verified)' not in fetcher:
        raise ValueError("default executable differs from the fetcher's install")


def projection_fields(contract, name):
    body = contract.split("export type " + name + " = {", 1)[1].split("\n}", 1)[0]
    return body, set(re.findall(r"^  (\w+)\??:", body, re.M))


def check_projection(contract):
    body, fields = projection_fields(contract, "Run")
    public = struct_fields("internal/stepmodel/run.go", "RunSummary")
    public |= struct_fields("internal/stepmodel/step.go", "LogicalStepCounts")
    public |= struct_fields("internal/apicontract/results.go", "RunRecord")
    if fields - public:
        raise ValueError("unknown run JSON field: " + str(fields - public))
    _, failure = projection_fields(contract, "Failure")
    if failure != {"failed_step", "failed_step_name"} or failure - struct_fields("internal/stepmodel/step.go", "FailureRecord"):
        raise ValueError("unknown failed plan step JSON field")
    status = re.search(r"status: (.+)", body).group(1)
    enums = (ROOT / "internal/stepmodel/enums.go").read_text()
    if set(re.findall(r"'([^']+)'", status)) != set(re.findall(r'Run\w+\s+RunStatus\s+=\s+"([^"]+)"', enums)):
        raise ValueError("run status contract drift")
    if "runs" not in struct_fields("internal/apicontract/results.go", "RunPage"):
        raise ValueError("missing run list envelope")
    results = (ROOT / "internal/apicontract/results.go").read_text()
    record = results.split("type RunRecord struct {", 1)[1].split("\n}", 1)[0]
    page = results.split("type RunPage struct {", 1)[1].split("\n}", 1)[0]
    if not re.search(r"^\tstepmodel\.RunSummary$", record, re.M) or not re.search(r"^\tRuns\s+\[\]RunRecord\s", page, re.M):
        raise ValueError("run record no longer carries the run projection fields")
    catalogue = (ROOT / "internal/apicontract/tools_runs.go").read_text()
    wait = results.split("type WaitResult struct {", 1)[1].split("\n}", 1)[0]
    if not re.search(r"^\tRun\s+\*stepmodel\.RunSummary\s", wait, re.M):
        raise ValueError("run wait no longer carries the run projection fields")
    for tool, result in (("run_get", "RunRecord"), ("run_list", "RunPage"), ("run_wait", "WaitResult")):
        if not re.search(re.escape(result) + r'[^\n]+?tool:"' + tool + r'"', catalogue):
            raise ValueError("CLI command result contract drift")


def check_commands_only(module):
    """The plugin's tools would be MCP server "oberth", the joined bridge's name: it registers none."""
    if re.search(r"\$\.tool\.register|['\"]tool\.(?:call|run)['\"]|mcp__", module):
        raise ValueError("the plugin registers or serves model tools")
    if set(re.findall(r"\$\.command\.register\(\{ name: '([a-z-]+)'", module)) != {"oberth-runs"}:
        raise ValueError("the person's command is /oberth-runs")


def check_paths(source):
    if re.search(r"token|ca.file|/home/|/Users/|~[/\\]|[A-Za-z]:\\Users\\|\.config/|process\.env|mcp.*call|run_list|run_get", source, re.I):
        raise ValueError("agent module must not name credentials, home paths or private routes")


class RunBoxContract(unittest.TestCase):
    def test_not_evidence_reasons_are_the_server_reasons(self):
        model = (AGENT / "hooks/model.ts").read_text()
        server = (ROOT / "internal/service/reasons.go").read_text()
        for shown, constant in (("RESUMED_REASON", "reasonResumed"), ("ASSISTED_REASON", "reasonAssistedRun")):
            words = re.search(r"export const " + shown + r" = '([^']+)'", model).group(1)
            self.assertEqual(re.search(r'\b' + constant + r'\s+= "([^"]+)"', server).group(1), words)
            self.assertLessEqual(len(words), 22)
            # The footer and the web page draw the same passes amber with the same words.
            self.assertIn('"' + words + '"', (ROOT / "internal/client/bridge_statusline.go").read_text())
            self.assertIn('"' + words + '"', (ROOT / "internal/api/ui/app.js").read_text())

    def test_patch_reason_matches_every_reader(self):
        contract = (ROOT / "internal/apicontract/guidance.go").read_text()
        reason = re.search(r'PatchUncheckedReason = "([^"]+)"', contract).group(1)
        self.assertLessEqual(len(reason), 40)
        self.assertIn("export const PATCH_REASON = '" + reason + "'", (AGENT / "hooks/model.ts").read_text())
        self.assertIn('const reasonPassedBeforePatch = "' + reason + '"', (ROOT / "internal/service/patch_invalidation.go").read_text())
        self.assertIn("apicontract.PatchUncheckedReason", (ROOT / "internal/client/bridge_statusline.go").read_text())
        for path in ("internal/api/ui/app.js", "internal/api/ui/run.js"):
            self.assertIn('"' + reason + '"', (ROOT / path).read_text())

    def test_one_profile_option_for_single_and_merged_views(self):
        manifest = json.loads((AGENT / ".claude-plugin/plugin.json").read_text())
        self.assertEqual(set(manifest["userConfig"]), {"executable", "profile", "runs"})
        self.assertEqual(manifest["userConfig"]["profile"]["type"], "string")

    def test_commands_flags_and_output_contracts(self):
        client = (AGENT / "hooks/client.ts").read_text()
        contract = (AGENT / "types/index.d.ts").read_text()
        check_calls(client, command_table())
        check_projection(contract)

    def test_renamed_commands_flags_and_fields_are_refused(self):
        client = (AGENT / "hooks/client.ts").read_text()
        for old, new in (("'list'", "'missing'"), ("'--limit'", "'--missing'"), ("'--json'", "'--missing'")):
            with self.subTest(old=old), self.assertRaises(ValueError):
                check_calls(client.replace(old, new), command_table())
        with self.assertRaises(ValueError):
            check_calls(client.replace("runs", "missing"), command_table())
        with self.assertRaises(ValueError):
            check_calls(client.replace("server_time", "server_clock"), command_table())
        for old, new in (("'oberth.uplinkProfile'", "'oberth.profileName'"), ("'--local', ", ""),
                         ("'/.local/bin/oberth'", "'/bin/oberth'"), ("$.process.run(BINDING, ", "$.process.run(['git'], ")):
            with self.subTest(old=old), self.assertRaises(ValueError):
                check_calls(client.replace(old, new), command_table())
        contract = (AGENT / "types/index.d.ts").read_text()
        with self.assertRaises(ValueError):
            check_projection(contract.replace("failure?:", "missing_field?:"))
        for field in ("step_count", "steps_planned_exact", "finished_at", "status", "failed_step", "failed_step_name"):
            with self.subTest(field=field), self.assertRaises((ValueError, AttributeError)):
                check_projection(contract.replace(field + ":", "missing_field:"))

    def test_commands_and_no_model_tools(self):
        module = (AGENT / "hooks/register.tsx").read_text()
        check_commands_only(module)
        tool = "\n  await $.tool.register({ name: 'runs' })"
        for changed in (module + tool, module + "\n  on('tool.call', { tool: 'mcp__oberth__runs' }, f)",
                        module.replace("name: 'oberth-runs'", "name: 'oberth-pin'")):
            with self.assertRaises(ValueError):
                check_commands_only(changed)

    def test_no_credentials_home_paths_or_old_routes(self):
        sources = [p for p in (AGENT / "hooks").glob("*.ts*") if ".test." not in p.name]
        sources += [AGENT / "types/index.d.ts", AGENT / ".claude-plugin/plugin.json"]
        for path in sources:
            check_paths(path.read_text())
        for forbidden in ("--token-file", "--ca-file", "/home/person", "~/config", "mcp call run_get"):
            with self.subTest(forbidden=forbidden), self.assertRaises(ValueError):
                check_paths(forbidden)

    def test_background_wait_and_statusline(self):
        skill = (AGENT / "skills/oberth/SKILL.md").read_text()
        cli = (AGENT / "skills/oberth/references/cli.md").read_text()
        setup = (AGENT / "skills/oberth/references/setup.md").read_text()
        self.assertIn("no Tasks or channel", skill)
        self.assertIn("background", skill)
        self.assertIn("next hold or run end", cli)
        self.assertIn("pushes completion", cli)
        self.assertIn("Never poll or sleep", cli)
        self.assertIn("immediately", cli)
        self.assertIn("inside its window", cli)
        commands = command_table()
        for command in re.findall(r"`oberth ([^`]+)`", cli):
            check_command(command, commands)
        self.assertIn("oberth run hold claim <run> <step>", cli)
        self.assertIn("oberth run wait <run> --until held --after-holds '[]'", cli)
        line = "agy mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>"
        self.assertIn(line, setup)
        self.assertIn("`statusLine.type` to `command`, `statusLine.command` to", setup)
        command = re.search(r"`(OBERTH_PROFILE=<uplink> <absolute-oberth-path> statusline [^`]+)`", setup).group(1)
        command = command.removeprefix("OBERTH_PROFILE=<uplink> ").replace("<absolute-oberth-path>", "oberth")
        self.assertEqual(command, "oberth statusline --limit 3")
        check_command(command.removeprefix("oberth "), commands)

    def test_agy_manifest_supplies_only_the_shared_skill(self):
        manifest = json.loads((AGENT / ".antigravity-plugin/plugin.json").read_text())
        self.assertEqual(manifest["$schema"],
                         "https://agent-plugins.org/schemas/1.1.0/plugin.schema.json")
        self.assertEqual(set(manifest), {"$schema", "name", "version", "description", "skills"})
        self.assertEqual(manifest["skills"], "./skills/")
        skill = AGENT / manifest["skills"] / "oberth/SKILL.md"
        self.assertTrue(skill.is_file())
        self.assertIn("All three plugin manifests are versioned together", (AGENT / "README.md").read_text())

    def test_shared_skill_and_install_line(self):
        marketplace = json.loads((ROOT / ".claude-plugin/marketplace.json").read_text())
        self.assertEqual(marketplace["name"], "oberthci")
        self.assertEqual(marketplace["plugins"][0]["source"], "./agent")
        versions = set()
        for host in (".claude-plugin", ".codex-plugin", ".antigravity-plugin"):
            manifest = json.loads((AGENT / host / "plugin.json").read_text())
            self.assertEqual(manifest["name"], "oberth")
            versions.add(manifest["version"])
        # One package version for all hosts: an update delivers the shared skill to each.
        self.assertEqual(versions, {"0.30.83"})
        manifest = json.loads((AGENT / ".codex-plugin/plugin.json").read_text())
        self.assertEqual(manifest["skills"], "./skills/")
        self.assertEqual(manifest["hooks"], [])
        skill = AGENT / manifest["skills"] / "oberth/SKILL.md"
        self.assertTrue(skill.is_file())
        self.assertIn("references/cli.md", skill.read_text())
        for reference in re.findall(r"\[[^]]+\]\(([^)]+)\)", skill.read_text()):
            self.assertTrue((skill.parent / reference).is_file())
        # A joined absolute executable/profile cannot be known at plugin installation.
        for name in (".mcp.json", "mcp.json", "mcp_config.json"):
            self.assertFalse((AGENT / name).exists())
        for host in (".claude-plugin", ".codex-plugin", ".antigravity-plugin"):
            self.assertNotIn("mcpServers", json.loads((AGENT / host / "plugin.json").read_text()))


if __name__ == "__main__":
    unittest.main()
