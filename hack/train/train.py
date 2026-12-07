#!/usr/bin/env python3
"""Client-owned merge trains; Oberth only runs and validates their exact tips."""
import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile


class TrainError(Exception):
    pass


def command(*args, cwd=None, check=True, text=True):
    result = subprocess.run(args, cwd=cwd, text=text, errors="surrogateescape" if text else None,
                            capture_output=True)
    if check and result.returncode:
        # Native diagnostics can contain credentials from Git's configured URL.
        raise TrainError(f"{Path(args[0]).name} command failed (exit {result.returncode}). "
                         "Inspect the command locally before resuming.")
    return result


def git(root, *args, **kwargs):
    return command("git", "-C", str(root), *args, **kwargs).stdout.strip()


def remote_identity(root, remote):
    addresses = [command("git", "-C", str(root), "remote", "get-url",
                         *options, "--all", remote, text=False).stdout.hex()
                 for options in ([], ["--push"])]
    return hashlib.sha256(json.dumps(addresses).encode()).hexdigest()


def saved_remote_identity(state):
    binding = state.get("remote_identity")
    if not isinstance(binding, str) or not re.fullmatch(r"[0-9a-f]{64}", binding):
        raise TrainError("Train state unsupported. Make an empty commit; submit its SHA. Keep this state.")
    return binding


def serial(path):
    parts = Path(path).parts
    return (path in ("docs/plans/PARITY.md", "docs/plans/dispositions.json")
            or "migrations" in parts or any(part.startswith("schema") for part in parts)
            or ".schema." in path)


def ancestor(root, older, newer):
    reply = command("git", "-C", str(root), "merge-base", "--is-ancestor", older, newer, check=False)
    if reply.returncode not in (0, 1):
        raise TrainError("Ancestry check failed. Inspect Git before starting a train.")
    return reply.returncode == 0


def ordered(root, base, heads):
    """Stable ancestor-first order; retain caller order for independent heads."""
    pending = list(heads)
    result = []
    while pending:
        head = next(item for item in pending if not any(
            other != item and ancestor(root, other, item)
            for other in pending))
        pending.remove(head)
        paths = command("git", "-C", str(root), "diff", "--name-only", "-z", "--no-renames",
                        base + "..." + head).stdout.split("\0")
        refs = git(root, "for-each-ref", "--points-at", head, "--format=%(refname)", "refs/heads")
        result.append({"sha": head, "branches": refs.splitlines(), "serial": any(map(serial, paths))})
    return result


def groups(heads):
    result, batch = [], []
    for head in heads:
        if head["serial"]:
            if batch:
                result.append(batch)
                batch = []
            result.append([head])
        else:
            batch.append(head)
    if batch:
        result.append(batch)
    return result


def save_json(path, value):
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as file:
        os.fchmod(file.fileno(), 0o600)
        json.dump(value, file, indent=2)
        file.write("\n")
        file.flush()
        os.fsync(file.fileno())
    os.replace(file.name, path)


class Train:
    def __init__(self, root, directory, state, path):
        self.root, self.directory, self.state, self.path = root, directory, state, path

    def save(self):
        save_json(self.path, self.state)

    def node(self, name, heads):
        if name not in self.state["nodes"]:
            self.state["nodes"][name] = {"name": name, "heads": heads}
            self.save()
        return self.state["nodes"][name]

    def build(self, node):
        ref = "refs/heads/train/" + node["name"]
        existing = git(self.root, "for-each-ref", "--format=%(objectname)", ref)
        if node.get("tip"):
            if existing and existing != node["tip"]:
                raise TrainError("Train branch moved. Restore its saved tip before resuming.")
            if not existing:
                git(self.root, "update-ref", ref, node["tip"], "")
            return
        if existing:
            raise TrainError("Train branch already exists. Choose a new train number.")
        work = self.directory / ("work-" + node["name"])
        # Only this invocation's private scratch worktree is ever discarded.
        if work.exists():
            git(self.root, "worktree", "remove", "--force", str(work))
        git(self.root, "worktree", "add", "--detach", str(work), self.state["base"])
        try:
            for head in node["heads"]:
                git(work, "-c", "merge.plan-witness.driver=python3 -I hack/plans/merge.py %O %A %B %P %S %X %Y",
                    "-c", "merge.plan-witness.recursive=binary", "merge", "--no-ff", "--no-edit", head["sha"])
            self.digest(work)
            node["tip"] = git(work, "rev-parse", "HEAD")
            self.save()
            git(self.root, "update-ref", ref, node["tip"], "")
        finally:
            git(self.root, "worktree", "remove", "--force", str(work))

    def digest(self, work):
        # The existing driver validates the current manifest and derives its header.
        with tempfile.TemporaryDirectory(dir=self.directory) as temporary:
            paths = [Path(temporary) / str(i) for i in range(3)]
            for name in ("docs/plans/dispositions.json", "docs/plans/PARITY.md"):
                target = work / name
                for path in paths:
                    path.write_bytes(target.read_bytes())
                command("python3", "-I", "hack/plans/merge.py", *map(str, paths),
                        name, "HEAD", "HEAD", "HEAD", cwd=work)
                target.write_bytes(paths[1].read_bytes())
        if git(work, "diff", "--name-only"):
            git(work, "add", "--", "docs/plans/PARITY.md", "docs/plans/dispositions.json")
            git(work, "commit", "--amend", "--no-edit")

    def cli(self, *args, check=True):
        return command("oberth", *args, cwd=self.root, check=check)

    def repo_args(self):
        return ["--repo", self.state["repo"]] if self.state["repo"] else []

    def push(self, node):
        ref = "refs/heads/train/" + node["name"]
        receipt = {"run_ids": [], "exit_code": None}
        path = self.directory / (node["name"] + ".push.json")
        save_json(path, receipt)
        pattern = re.compile(r"(?:remote:\s*)?" + re.escape(ref)
                             + r" ([A-Za-z0-9_-]+)(?: [^\r\n]+)?: run (?:started|accepted|submission failed)\.[ \t]*")
        # Only allowlisted receipt fields reach disk; never native output or URLs.
        with subprocess.Popen(["git", "push", "--force-with-lease=" + ref + ":",
                               "-o", "oberth.run=1", "-o", "oberth.assist=0",
                               "--", self.state["remote"], node["tip"] + ":" + ref],
                              cwd=self.root, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                              text=True, errors="replace") as process:
            for line in process.stdout:
                match = pattern.fullmatch(line.rstrip("\r\n"))
                if match and match[1] not in receipt["run_ids"]:
                    receipt["run_ids"].append(match[1])
                    save_json(path, receipt)
            receipt["exit_code"] = process.wait()
            save_json(path, receipt)
        return receipt["exit_code"]

    def receipt(self, node):
        path = self.directory / (node["name"] + ".push.json")
        return json.loads(path.read_text()) if path.exists() else {}

    def require_push_success(self, node):
        receipt = self.receipt(node)
        if "push_exit" not in node and type(receipt.get("exit_code")) is int:
            node["push_exit"] = receipt["exit_code"]
            self.save()
        if (type(node.get("push_exit")) is not int or node["push_exit"] != 0
                or (receipt and (type(receipt.get("exit_code")) is not int or receipt["exit_code"] != 0))):
            raise TrainError("Push failed or was interrupted. Inspect the receipt and remote before continuing.")

    def recover(self, node):
        runs = set(self.receipt(node).get("run_ids", []))
        if not runs:
            cursor = ""
            while True:
                page = json.loads(self.cli("run", "list", "--json", "--limit", "100", "--ref",
                                           "refs/heads/train/" + node["name"], *self.repo_args(),
                                           *(["--before", cursor] if cursor else [])).stdout)
                runs.update(run["id"] for run in page["runs"]
                            if run.get("commit_sha") == node["tip"]
                            and run.get("ref") == "refs/heads/train/" + node["name"])
                following = page.get("next_cursor")
                if not following:
                    break
                if following == cursor:
                    raise TrainError("Run cursor did not advance. Inspect the run list.")
                cursor = following
        if len(runs) != 1:
            raise TrainError("Push outcome is uncertain. Inspect the saved receipt and run list.")
        if not isinstance(next(iter(runs)), str) or not re.fullmatch(r"[A-Za-z0-9_-]+", next(iter(runs))):
            raise TrainError("Invalid run receipt. Inspect the run list before continuing.")
        node["run"] = runs.pop()
        self.save()

    def check_remote(self):
        if saved_remote_identity(self.state) != remote_identity(self.root, self.state["remote"]):
            raise TrainError("Train remote changed. Start a new train for this remote.")

    def identity(self, node, run):
        self.check_remote()
        if (not isinstance(run, dict) or run.get("id") != node["run"] or run.get("commit_sha") != node["tip"]
                or run.get("ref") != "refs/heads/train/" + node["name"]
                or type(run.get("assist_count")) is not int or run["assist_count"] != 0):
            raise TrainError("Run evidence differs from the train. Inspect the exact run.")

    def observe(self, node):
        reply = self.cli("run", "wait", node["run"], "--json", "--until", "finished", check=False)
        try:
            result = json.loads(reply.stdout)
            run = result["run"]
            self.identity(node, run)
            if result.get("timed_out") is not False:
                raise TrainError("Wait has no completed evidence. Resume to observe the saved run.")
        except (ValueError, KeyError, TypeError, AttributeError) as error:
            raise TrainError("Wait returned no run evidence. Resume to observe the saved run.") from error
        status = run.get("status")
        if status not in ("passed", "failed"):
            raise TrainError("Run has no verdict. Resume to observe the saved run.")
        if reply.returncode != (1 if status == "failed" else 0):
            raise TrainError("Wait command failed. Resume to observe the saved run.")
        failures, offset = [], 0
        if status == "failed":
            while True:
                page = json.loads(self.cli("run", "get", node["run"], "--json",
                                           "--step-offset", str(offset)).stdout)
                self.identity(node, page)
                if page.get("status") != status:
                    raise TrainError("Run verdict changed. Inspect the exact run before continuing.")
                failures.extend(step for step in page.get("steps", []) if step["status"] == "failed")
                following = page.get("next_step_offset")
                if following is None:
                    break
                if following <= offset:
                    raise TrainError("Step cursor did not advance. Inspect the run steps.")
                offset = following
        return {**{field: run[field] for field in ("id", "commit_sha", "ref", "assist_count", "status")},
                "failed_steps": failures, "reason": run.get("display_reason", "")}

    def run_nodes(self, nodes):
        self.check_remote()
        for node in nodes:
            self.build(node)
        pending = [node for node in nodes if not node.get("pushing")]
        for node in pending:
            node["pushing"] = True
        self.save()
        # Both halves are submitted before waiting on either half's CI verdict.
        with ThreadPoolExecutor(max_workers=2) as pool:
            futures = {pool.submit(self.push, node): node for node in pending}
            for future in as_completed(futures):
                node = futures[future]
                node["push_exit"] = future.result()
                self.save()
        for node in nodes:
            self.require_push_success(node)
        for node in nodes:
            if not node.get("run"):
                self.recover(node)
        with ThreadPoolExecutor(max_workers=2) as pool:
            futures = {pool.submit(self.observe, node): node for node in nodes if not node.get("result")}
            for future in as_completed(futures):
                node = futures[future]
                node["result"] = future.result()
                self.save()
        for node in nodes:
            result = node["result"]
            self.identity(node, result)
            if result.get("status") not in ("passed", "failed"):
                raise TrainError("Saved run has no verdict. Inspect the exact run before continuing.")
            print(f"train/{node['name']}: {result['status']} ({node['run']})")
            if result["status"] == "passed":
                print(shlex.join(self.promote_command(node)))
            for step in result["failed_steps"]:
                print(f"  failed: {step['name']} ({step['plan_path']}): {step.get('display_reason', '')}")
            if result["status"] == "failed" and not result["failed_steps"]:
                print("  failed: " + (result["reason"] or "no failed step recorded; inspect the run"))

    def isolate(self, node, culprits, clean, interactions):
        if node["result"]["status"] == "passed":
            clean.extend(node["heads"])
            return
        if len(node["heads"]) == 1:
            culprits.extend(node["heads"])
            return
        middle = len(node["heads"]) // 2
        halves = [self.node(node["name"] + suffix, heads) for suffix, heads in
                  (("-L", node["heads"][:middle]), ("-R", node["heads"][middle:]))]
        self.run_nodes(halves)
        if all(half["result"]["status"] == "passed" for half in halves):
            interactions.append(node["heads"])
            return
        for half in halves:
            self.isolate(half, culprits, clean, interactions)

    def promote_command(self, node):
        return ["oberth", "promote", node["tip"], *self.repo_args()]

    def finish(self, bisect, promote):
        roots = [self.state["nodes"][name] for name in self.state["roots"]]
        # Serial trains run separately, each against the same frozen main.
        for node in roots:
            self.run_nodes([node])
        red = any(node["result"]["status"] != "passed" for node in roots)
        if bisect and red:
            culprits, clean, interactions = [], [], []
            for node in roots:
                self.isolate(node, culprits, clean, interactions)
            # A union of green halves is not evidence that their combination passes.
            verified = []
            for index, heads in enumerate(groups(clean), 1):
                node = self.node(self.state["number"] + "-clean-" + str(index), heads)
                self.run_nodes([node])
                if node["result"]["status"] == "passed":
                    verified.extend(heads)
                else:
                    interactions.append(heads)
            self.state["summary"] = {"culprits": culprits, "clean": verified, "interactions": interactions}
            self.save()
            for label, heads in (("culprit", culprits), ("clean", verified)):
                for head in heads:
                    print(f"{label}: {head['sha']} {' '.join(head['branches'])}")
            for heads in interactions:
                print("interaction unresolved: " + " ".join(head["sha"] for head in heads))
        for node in roots:
            if node["result"]["status"] != "passed":
                continue
            if promote and not red and not node.get("promoted"):
                if node.get("promoting"):
                    raise TrainError("Promotion outcome is uncertain. Inspect promotions before continuing.")
                node["promoting"] = True
                self.save()
                command(*self.promote_command(node), cwd=self.root)
                node["promoted"] = True
                self.save()
                print("Promotion accepted: " + node["tip"])
        return int(red)


def start(root, directory, args, parser):
    if (not 1 <= len(args.heads) <= 6 or len(set(args.heads)) != len(args.heads)
            or not all(re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", head) for head in args.heads)):
        parser.error("supply one to six distinct full READY commit SHAs")
    if args.remote not in git(root, "remote").splitlines():
        raise TrainError("Remote name is not configured. Select a named Git remote with --remote.")
    base = git(root, "rev-parse", "--verify", "--end-of-options", args.main + "^{commit}")
    for head in args.heads:
        git(root, "cat-file", "-e", head + "^{commit}")
    heads = ordered(root, base, args.heads)
    binding = remote_identity(root, args.remote)
    paths = sorted((path for path in directory.glob("*.json") if path.stem.isdigit()),
                   key=lambda path: int(path.stem), reverse=True)
    for path in paths:
        state = json.loads(path.read_text())
        if (state["base"] == base and state["remote"] == args.remote and state["repo"] == args.repo
                and [head["sha"] for head in state["heads"]] == [head["sha"] for head in heads]
                and saved_remote_identity(state) == binding):
            return path, state
    number = str(1 + (int(paths[0].stem) if paths else 0))
    return directory / (number + ".json"), {
        "number": number, "base": base, "remote": args.remote, "repo": args.repo,
        "remote_identity": binding,
        "heads": heads, "nodes": {}, "roots": []}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("heads", nargs="*", help="one to six full READY commit SHAs, in preferred order")
    parser.add_argument("--main", default="origin/main", help="fresh local main ref (fetch it first)")
    parser.add_argument("--remote", default="oberth")
    parser.add_argument("--repo", default="", help="Oberth repository, when checkout selection is ambiguous")
    parser.add_argument("--resume", metavar="N", help="resume .train/N.json without submitting work again")
    parser.add_argument("--bisect", action="store_true")
    parser.add_argument("--promote", action="store_true", help="explicit coordinator approval for green initial trains")
    args = parser.parse_args()
    root = Path(git(Path.cwd(), "rev-parse", "--show-toplevel"))
    directory = root / ".train"
    directory.mkdir(mode=0o700, exist_ok=True)
    directory.chmod(0o700)
    with os.fdopen(os.open(directory / "lock", os.O_WRONLY | os.O_CREAT, 0o600), "w") as lock:
        os.fchmod(lock.fileno(), 0o600)
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as error:
            raise TrainError("Another train client is active. Wait for it to finish.") from error
        # Discard obsolete raw diagnostics; recovery uses receipts or public run IDs.
        for log in directory.glob("*.push.log"):
            log.unlink()
        if args.resume:
            if args.heads or not re.fullmatch(r"[1-9][0-9]*", args.resume):
                parser.error("--resume takes a train number and no heads")
            path = directory / (args.resume + ".json")
            state = json.loads(path.read_text())
            saved_remote_identity(state)
        else:
            path, state = start(root, directory, args, parser)
        train = Train(root, directory, state, path)
        roots = []
        for index, heads in enumerate(groups(state["heads"]), 1):
            name = state["number"] + ("-" + str(index) if index > 1 else "")
            train.node(name, heads)
            roots.append(name)
        state["roots"] = roots
        train.save()
        print(f"state: .train/{state['number']}.json", flush=True)
        return train.finish(args.bisect, args.promote)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (TrainError, OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        print("train: " + str(error), file=sys.stderr)
        sys.exit(2)
    except KeyboardInterrupt:
        print("train: Interrupted. Resume the saved train.", file=sys.stderr)
        sys.exit(130)
