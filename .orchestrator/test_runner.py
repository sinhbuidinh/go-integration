import hashlib
import json
from pathlib import Path
import shutil
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import night_shift
import dashboard
import task_cli
import orchestrator as c
import quarantine_cli


class Runner(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name) / "repo"
        home = root / ".orchestrator"
        home.mkdir(parents=True)
        for shift in ("day", "night"):
            shutil.copy(c.HOME / f"queue.{shift}.jsonl", home)
        shutil.copytree(c.HOME / "goals", home / "goals")
        shutil.copytree(c.HOME / "schemas", home / "schemas")
        replacement = patch.multiple(c, ROOT=root, HOME=home, TREES=root.parent / "wt")
        replacement.start()
        self.addCleanup(replacement.stop)
        c.git(root, "init", "-b", "master")
        (root / "old").write_bytes(b"old\r\n")
        c.git(root, "add", "old")
        c.git(root, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-m", "init")
        self.opts = c.parser().parse_args(["--rounds", "1"])
        self.opts.queue = home / "queue.night.jsonl"
        self.opts.budget = 100
        self.tasks = list(c.queue("night").values())

    def test_shift_isolation(self):
        self.assertEqual(set(c.queue("day")), {"http-status"})
        with patch.object(c, "execute", return_value="READY_FOR_PR") as execute:
            self.assertEqual(night_shift.batch(self.opts), 0)
            self.assertEqual([call.args[0]["id"] for call in execute.call_args_list],
                             ["worker-bounds", "correlation-boundaries"])

    def test_day_approval_and_branch(self):
        task = c.queue("day")["http-status"]
        with patch("builtins.input", return_value="n") as approval, patch.object(
                c, "agent", return_value=dict(task, acceptance_criteria=["test"])):
            self.assertEqual(c.execute(task, self.opts, interactive=True), "NEEDS_HUMAN")
            approval.assert_called_once()
        self.assertEqual(c.git(c.TREES / task["id"], "branch", "--show-current"),
                         "day/http-status")
        report = (c.HOME / "TASK_STATUS.md").read_text()
        self.assertIn("http-status | day", report)
        self.assertIn("worker-bounds | night", report)

    def test_cross_shift_conflicts_before_quota(self):
        path = c.HOME / "queue.day.jsonl"
        day = json.loads(path.read_text())
        night = self.tasks[0]
        for field in ("id", "goal_file", "content"):
            row = day.copy()
            if field == "content":
                (c.HOME / row["goal_file"]).write_text(night["goal"] + "\n")
            else:
                row[field] = night[field]
            path.write_text(json.dumps(row))
            with self.subTest(field=field), self.assertRaises(ValueError):
                night_shift.batch(self.opts)
            self.assertFalse((c.HOME / "quota.json").exists())

    def test_goal_sources(self):
        self.assertEqual(c.load_goal({"goal": "Nội dung"}), "Nội dung")
        ref = self.tasks[0]["goal_file"]
        for invalid in ({}, {"goal": " "}, {"goal": "x", "goal_file": ref},
                        {"goal": None}, {"goal_file": None}):
            with self.assertRaises(ValueError):
                c.load_goal(invalid)

    def test_bad_goal_before_reservation(self):
        goals = c.HOME / "goals/night"
        (goals / "empty.md").write_text("  \n")
        (goals / "link.md").symlink_to(self.opts.queue)
        (goals / "wrong.txt").write_text("text")
        original = self.opts.queue.read_text()
        for ref in ("goals/night/empty.md", "goals/night/link.md", "goals/night/wrong.txt",
                    "goals/night/../queue.jsonl", "goals/night/missing.md", "/tmp/task.md"):
            with self.subTest(ref=ref), patch.object(c, "execute") as execute:
                self.opts.queue.write_text(original.replace(self.tasks[-1]["goal_file"], ref))
                with self.assertRaisesRegex(ValueError, "correlation-boundaries"):
                    night_shift.batch(self.opts)
                execute.assert_not_called()
                self.assertFalse((c.HOME / "quota.json").exists())

    def test_snapshot(self):
        path = c.HOME / self.tasks[0]["goal_file"]
        original = "Mục tiêu dài\r\n".encode() * 12000
        path.write_bytes(original)
        task = c.queue("night")[self.tasks[0]["id"]]
        path.write_text("edited")
        self.assertEqual(self.simulate(task), "READY_FOR_PR")
        folder = c.HOME / "runs" / task["id"]
        self.assertEqual((folder / "goal.md").read_bytes(), original)
        state = json.loads((folder / "state.json").read_text())
        self.assertEqual(state["goal_sha256"], hashlib.sha256(original).hexdigest())
        self.assertEqual(state["task"]["goal_file"], task["goal_file"])

    def test_scope(self):
        self.assertEqual(c.check_scope_diff(
            ["a/b.go", "a/x/y.go", "ab/b.go", "b/x/y", "a/b.md"], ["a/*.go", "b/"]),
            ["a/x/y.go", "ab/b.go", "a/b.md"])

    def test_dashboard_retry(self):
        tasks = c.queue("night")
        key = self.tasks[0]["id"]
        self.assertEqual(dashboard.rows(c.HOME, tasks)[key]["status"], "PENDING")
        self.simulate(tasks[key], 1)
        report = c.HOME / "TASK_STATUS.md"
        self.assertIn("NEEDS_HUMAN", report.read_text())
        row = dashboard.rows(c.HOME, tasks)[key]
        self.assertEqual(row["gate"], "FAIL")
        task_cli.update("retry", row, tasks)
        retry = dashboard.rows(c.HOME, tasks)[key]
        self.assertEqual(retry["status"], "PENDING")
        self.assertEqual(retry["run"], key + "-r2")
        with patch.object(c, "execute", return_value="READY_FOR_PR") as execute:
            night_shift.batch(self.opts)
            self.assertEqual(execute.call_args_list[0].args[0]["id"], retry["run"])
        self.assertTrue((c.TREES / key).exists())
        self.assertIn("NEEDS_HUMAN", (c.HOME / "runs" / key / "state.json").read_text())

    def test_archive_and_modified(self):
        task = self.tasks[0]
        key = task["id"]
        tasks = c.queue("night")
        self.simulate(task)
        task_cli.update("archive", dashboard.rows(c.HOME, tasks)[key], tasks)
        self.assertEqual(dashboard.rows(c.HOME, tasks)[key]["status"], "ARCHIVED")
        tasks[key]["goal"] += "revision"
        row = dashboard.rows(c.HOME, tasks)[key]
        self.assertEqual((row["status"], row["last"]), ("MODIFIED", "READY_FOR_PR"))

    def test_sync(self):
        task = self.tasks[0]
        key = task["id"]
        tasks = c.queue("night")
        self.opts.publish = True
        with patch.object(c, "publish", return_value="url"):
            self.assertEqual(self.simulate(task), "DRAFT_PR")
        response = json.dumps(dict(state="MERGED", headRefName="night/" + key))
        with patch.object(c, "run", return_value=(0, response)):
            task_cli.update("sync", dashboard.rows(c.HOME, tasks)[key], tasks)
        self.assertEqual(dashboard.rows(c.HOME, tasks)[key]["status"], "MERGED")

    def test_schema(self):
        for role in ("spec", "review"):
            with self.assertRaises(ValueError):
                c.validate({}, json.loads((c.HOME / "schemas" / (role + ".schema.json")).read_text()))

    def simulate(self, task, rc=0, extra=False):
        def agent(tree, directory, role, prompt, iteration=0):
            if role == "spec":
                return dict(task, acceptance_criteria=["test"])
            if role == "builder":
                f = tree / task["scope_files"][0]
                f.parent.mkdir(parents=True)
                f.write_text("package " + f.parent.name + "\n")
                if extra:
                    (tree / "old").write_bytes(b"changed\r\n")
                    (tree / "new file").write_bytes(b"\x00\xff")
            return {"verdict": "PASS", "blocking_issues": []}

        def gate(tree, log):
            log.write_text("gate")
            return rc

        with patch.object(c, "agent", agent), patch.object(c, "gate", gate):
            return c.execute(task, self.opts)

    def test_gate_and_scope_override_pass(self):
        self.assertEqual(self.simulate(self.tasks[0], 1), "NEEDS_HUMAN")
        self.opts.scope = "block"
        self.assertEqual(self.simulate(self.tasks[1], extra=True), "SCOPE_BLOCKED")

    def test_quarantine(self):
        task = self.tasks[0]
        self.assertEqual(self.simulate(task, extra=True), "READY_FOR_PR")
        tree = c.TREES / task["id"]
        args = SimpleNamespace(action="restore", id=task["id"], dry_run=True)
        quarantine_cli.main(args)
        self.assertEqual((tree / "old").read_bytes(), b"old\r\n")
        args.dry_run = False
        quarantine_cli.main(args)
        self.assertEqual((tree / "old").read_bytes(), b"changed\r\n")
        self.assertEqual((tree / "new file").read_bytes(), b"\x00\xff")

    def test_pr(self):
        with patch.object(c, "run", side_effect=[(0, ""), (0, "url"), (0, "url")]) as runner:
            for _ in range(2):
                self.assertEqual(c.draft(c.ROOT, "night/test", "master", "title", None), "url")
            self.assertEqual(sum("--draft" in call.args for call in runner.call_args_list), 1)

    def test_limit(self):
        def limit(*args):
            c.run(c.ROOT, "echo", "HTTP 429", log=c.HOME / "error.log")
        with patch.object(c, "execute", side_effect=limit) as execute:
            for _ in range(2):
                self.assertEqual(night_shift.batch(self.opts), 75)
            execute.assert_called_once()

    def test_budget(self):
        self.opts.budget = 100
        c.save(c.HOME / "quota.json", dict(budget=100, used_units=80, tasks={}))
        with patch.object(c, "execute", return_value="READY_FOR_PR") as execute:
            for _ in range(2):
                self.assertEqual(night_shift.batch(self.opts), 0)
            execute.assert_called_once()
        self.assertEqual(json.loads((c.HOME / "quota.json").read_text())["used_units"], 90)
        self.assertEqual(len((c.HOME / "alerts.log").read_text().splitlines()), 3)
