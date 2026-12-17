"""The limit counts elapsed work, excluding queues for parallel test places."""
import contextlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest

import check_go


def event(test, action, elapsed=0, package="probe", timestamp=None):
    value = dict(Package=package, Test=test, Action=action, Elapsed=elapsed)
    if timestamp:
        value["Time"] = timestamp
    return value


def child(name, elapsed, *, parallel=True, package="probe"):
    return [event(name, "run", package=package),
            *([event(name, "pause", package=package), event(name, "cont", package=package)] if parallel else []),
            event(name, "pass", elapsed, package)]


class WorkCount(unittest.TestCase):
    def run_events(self, events):
        with tempfile.TemporaryDirectory() as directory, contextlib.redirect_stdout(io.StringIO()) as output:
            payload = "\n".join(json.dumps(value) for value in events)
            status, received, _ = check_go.Runner(Path(directory)).run(
                "count", [sys.executable, "-I", "-c", "print(" + repr(payload) + ")"], os.environ)
        self.assertEqual(events, received)
        lines = [line for line in output.getvalue().splitlines() if line.startswith("test limit:")]
        return status, lines

    def test_serial_child_is_already_in_parent_elapsed(self):
        self.assertEqual((0, []), self.run_events([
            event("TestParent", "run"), *child("TestParent/serial", 70, parallel=False),
            event("TestParent", "pass", 80)]))

    def test_longest_of_direct_parallel_children_controls_the_limit(self):
        for longest in (119, 120, 121):
            with self.subTest(longest=longest):
                status, lines = self.run_events([
                    event("TestParent", "run"), *child("TestParent/first", 119),
                    *child("TestParent/second", longest), event("TestParent", "pass")])
                self.assertEqual(int(longest > 120), status)
                self.assertEqual(["test limit: probe TestParent 121s > 120s"] if status else [], lines)

    def test_nested_parallel_children_count_recursively(self):
        status, lines = self.run_events([
            event("TestParent", "run"), event("TestParent/child", "run"),
            event("TestParent/child", "pause"), event("TestParent/child", "cont"),
            *child("TestParent/child/grandchild", 100), event("TestParent/child", "pass", 20),
            event("TestParent", "pass", 10)])
        self.assertEqual((1, ["test limit: probe TestParent 130s > 120s"]), (status, lines))

    def test_own_elapsed_adds_to_parallel_child(self):
        self.assertEqual((1, ["test limit: probe TestParent 130s > 120s"]), self.run_events([
            event("TestParent", "run"), *child("TestParent/child", 70), event("TestParent", "pass", 60)]))

    def test_same_test_names_in_two_packages_do_not_share_counts(self):
        self.assertEqual((1, ["test limit: probe TestParent 121s > 120s"]), self.run_events([
            event("TestParent", "run"), event("TestParent", "run", package="other"),
            *child("TestParent/child", 121), *child("TestParent/child", 1, package="other"),
            event("TestParent", "pass", package="other"), event("TestParent", "pass")]))

    def test_parallel_queue_and_successive_waves_do_not_count(self):
        events = [event("TestParent", "run", timestamp="2026-01-01T00:00:00Z"),
                  event("TestParent", "pause", timestamp="2026-01-01T00:00:01Z"),
                  event("TestParent", "cont", timestamp="2026-01-01T01:00:00Z")]
        for name, minute in (("first", 10), ("second", 20)):
            events += [event("TestParent/" + name, "run"),
                       event("TestParent/" + name, "pause", timestamp="2026-01-01T01:00:00Z"),
                       event("TestParent/" + name, "cont", timestamp=f"2026-01-01T01:{minute}:00Z"),
                       event("TestParent/" + name, "pass", 61)]
        events.append(event("TestParent", "pass", 1, timestamp="2026-01-01T01:21:01Z"))
        self.assertEqual((0, []), self.run_events(events))

    def test_exception_is_exact_and_still_bounded(self):
        name = "TestComposedUpgradeRecordsCompletionWithoutReplayingOnAuditFailure"
        audit = "TestAuditReadsCompleteByteLimitedHistory"
        fleet = "TestObservationFleetBudgets"
        for package, test, seconds, limit in (
                (check_go.CLI, name, 240, 240), (check_go.CLI, name, 241, 240),
                ("other", name, 121, 120), (check_go.CLI, name + "Other", 121, 120),
                (check_go.CLI, audit, 141, 240), (check_go.CLI, audit, 240, 240),
                (check_go.CLI, audit, 241, 240), ("other", audit, 121, 120),
                (check_go.CLI, audit + "Other", 121, 120),
                (check_go.STORE, fleet, 129.18, 240), (check_go.STORE, fleet, 240, 240),
                (check_go.STORE, fleet, 241, 240), ("other", fleet, 121, 120),
                (check_go.STORE, fleet + "Other", 121, 120)):
            with self.subTest(package=package, test=test, seconds=seconds):
                status, lines = self.run_events([event(test, "pass", seconds, package)])
                self.assertEqual(int(seconds > limit), status)
                self.assertEqual(int(seconds > limit), len(lines))
                if lines:
                    self.assertIn(f"{package} {test} {seconds}s > {limit}s", lines[0])
        self.assertEqual((1, [f"test limit: {check_go.CLI} TestOther 121s > 120s"]), self.run_events([
            event("TestOther", "run", package=check_go.CLI),
            *child("TestOther/" + name, 121, package=check_go.CLI),
            event("TestOther", "pass", package=check_go.CLI)]))

    def test_repair_uses_default_limit(self):
        name = "TestTargetNotReadyAfterExpiredWaitIsStillRepaired"
        self.assertNotIn((check_go.CLI, name), check_go.TEST_LIMIT_EXCEPTIONS)
        self.assertEqual((0, []), self.run_events([event(name, "pass", 120, check_go.CLI)]))
        self.assertEqual((1, [f"test limit: {check_go.CLI} {name} 121s > 120s"]),
                         self.run_events([event(name, "pass", 121, check_go.CLI)]))

    def test_service_retention_exception_is_exact_and_bounded(self):
        package = check_go.CLI.removesuffix("cmd/oberth") + "internal/service"
        name = "TestStandingWatchEightSessionsRetention"
        for owner, test, seconds, limit in (
                (package, name, 124.17, 240), (package, name, 240, 240),
                (package, name, 241, 240), ("other", name, 121, 120),
                (package, name + "Other", 121, 120)):
            with self.subTest(package=owner, test=test, seconds=seconds):
                status, lines = self.run_events([event(test, "pass", seconds, owner)])
                self.assertEqual(int(seconds > limit), status)
                self.assertEqual(int(seconds > limit), len(lines))

    def test_busy_identity_exception_is_exact_and_bounded(self):
        package = check_go.CLI.removesuffix("cmd/oberth") + "internal/service"
        name = "TestBusyIdentityPollsAndPromotesWithoutRetainedTasks"
        for owner, test, seconds, limit in (
                (package, name, 174.16, 240), (package, name, 240, 240),
                (package, name, 241, 240), ("other", name, 121, 120),
                (package, name + "Other", 121, 120)):
            with self.subTest(package=owner, test=test, seconds=seconds):
                status, lines = self.run_events([event(test, "pass", seconds, owner)])
                self.assertEqual(int(seconds > limit), status)
                self.assertEqual(int(seconds > limit), len(lines))
                if lines and limit == 240:
                    self.assertIn("174.16s with race in loaded shards; retain until measured below 120s under load", lines[0])
