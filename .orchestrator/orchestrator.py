"""Linux/WSL control plane. Run from a trusted checkout."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess as sp
import tempfile
import dashboard

HOME = Path(__file__).resolve().parent
ROOT = HOME.parent
TREES = ROOT.parent / "wt-orchestrator"
RATE_LIMIT_EXIT_CODE = 75
LIMIT = re.compile(r"(?i)\b429\b|rate.limit(?:ed| exceeded| reached)|insufficient_quota|quota (?:exceeded|exhausted)|usage limit reached")


class Limited(Exception):
    pass


def save(path, value):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(value, indent=2) + "\n")
    tmp.replace(path)


def lock():
    os.umask(0o077)
    handle = (HOME / "night_shift.lock").open("a")
    fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
    return handle


def run(cwd, *args, log=None, check=True, timeout=900, stdin=None):
    # Persist output as it arrives and stop the whole process group on timeout.
    with sp.Popen(args, cwd=cwd, stdin=stdin, stdout=sp.PIPE, stderr=sp.STDOUT,
                  start_new_session=True, text=True, errors="replace",
                  env=dict(os.environ, GIT_LITERAL_PATHSPECS="1", GH_PROMPT_DISABLED="1")) as p:
        def expired(*_):
            raise TimeoutError(args[0])
        signal.signal(signal.SIGALRM, expired)
        signal.alarm(timeout)
        lines = []
        try:
            for line in p.stdout:
                if log:
                    with log.open("a") as f:
                        f.write(line)
                lines.append(line)
                if log and LIMIT.search(line):
                    raise Limited(args[0])
            rc = p.wait()
        finally:
            signal.alarm(0)
            if p.poll() is None:
                os.killpg(p.pid, signal.SIGKILL)
        output = "".join(lines)
        if rc == RATE_LIMIT_EXIT_CODE or (rc and LIMIT.search(output)):
            raise Limited(args[0])
        if check and rc:
            raise RuntimeError(output[-1000:])
        return rc, output


def git(tree, *args):
    return run(tree, "git", *args)[1].rstrip("\n")


def validate(value, schema):
    kind = schema["type"]
    if kind == "object":
        if not isinstance(value, dict) or set(value) != set(schema["required"]):
            raise ValueError("invalid handoff fields")
        for k, v in value.items():
            validate(v, schema["properties"][k])
    elif kind == "array":
        if not isinstance(value, list):
            raise ValueError("expected list")
        for item in value:
            validate(item, schema["items"])
    elif not isinstance(value, str) or value not in schema.get("enum", [value]):
        raise ValueError("invalid string")


def task_id(name):
    if not re.fullmatch("[a-z0-9][a-z0-9-]{0,63}", name):
        raise ValueError("invalid task id")
    return name


def load_goal(task):
    if ("goal" in task) == ("goal_file" in task):
        raise ValueError("expected exactly one of goal or goal_file")
    if "goal" in task:
        content = task["goal"]
    else:
        ref = task["goal_file"]
        if not isinstance(ref, str) or not ref.startswith("goals/") or ".." in Path(ref).parts:
            raise ValueError("expected goals/<name>.md")
        root = HOME / "goals"
        path = HOME / ref
        if (root.is_symlink() or path.suffix != ".md" or path.resolve() != path
                or not path.is_file()):
            raise ValueError(f"missing or unsafe goal file: {ref}")
        content = path.read_bytes().decode("utf-8")
    if not isinstance(content, str) or not content.lstrip("\ufeff").strip():
        raise ValueError("empty or invalid goal")
    return content


def queue(shift=None):
    tasks = {}
    goals = {}
    for group in ("day", "night"):
        for name, task in read_queue(group).items():
            if name in tasks:
                raise ValueError(f"Duplicate task ID: {name}")
            content = " ".join(task["goal"].lstrip("\ufeff").split())
            if content in goals:
                raise ValueError(f"Duplicate goal: {name} and {goals[content]}")
            goals[content] = name
            tasks[name] = task
    return {k: v for k, v in tasks.items() if shift is None or v["shift"] == shift}


def read_queue(shift):
    path = HOME / f"queue.{shift}.jsonl"
    tasks = {}
    for line in path.read_text().splitlines():
        if not line.strip():
            continue
        t = json.loads(line)
        name = task_id(t["id"])
        if name in tasks or type(t["units"]) is not int or t["units"] <= 0:
            raise ValueError(name)
        try:
            if not str(t.get("goal_file", "")).startswith(f"goals/{shift}/"):
                raise ValueError(f"expected goals/{shift}/<name>.md")
            t["shift"] = shift
            t["goal"] = load_goal(t)
        except (ValueError, OSError, RuntimeError) as exc:
            raise ValueError(f"{name}: {exc}") from exc
        if not isinstance(t["scope_files"], list) or not t["scope_files"]:
            raise ValueError(name)
        for s in t["scope_files"]:
            if not re.fullmatch(r"(?:internal|cmd)/[a-zA-Z0-9_*/.-]+", s) or ".." in s:
                raise ValueError(s)
        tasks[name] = t
    return tasks


def changes(tree):
    tracked = git(tree, "diff", "--no-renames", "--name-only", "-z", "HEAD")
    new = git(tree, "ls-files", "--others", "--exclude-standard", "-z")
    return sorted(set((tracked + new).split("\0")) - {""})


def check_scope_diff(files, scope):
    def matches(path, rule):
        if rule.endswith("/"):
            return path.startswith(rule)
        return re.fullmatch(re.escape(rule).replace(r"\*", "[^/]*"), path)
    return [p for p in files if not any(matches(p, s) for s in scope)]


def enforce_scope_before_pr(tree, outside, mode, folder):
    if not outside or mode == "block":
        return
    for path in outside:
        file = tree / path
        if file.resolve() != file or (file.exists() and not file.is_file()):
            raise ValueError(path)
    git(tree, "add", "-A", "--", *outside)
    if mode == "quarantine":
        folder.mkdir(parents=True)
        patch = sp.check_output(["git", "--literal-pathspecs", "diff", "--cached",
                                 "--binary", "--no-renames", "HEAD", "--", *outside], cwd=tree)
        (folder / "changes.patch").write_bytes(patch)
        save(folder / "manifest.json", {"files": outside, "base": git(tree, "rev-parse", "HEAD")})
    git(tree, "restore", "--source=HEAD", "--staged", "--worktree", "--", *outside)


def agent(tree, directory, role, prompt, iteration=0):
    output = directory / (role + ".json")
    args = ["codex", "exec", "--ephemeral", "--sandbox",
            "workspace-write" if role == "builder" else "read-only"]
    if role != "builder":
        schema = HOME / "schemas" / (role + ".schema.json")
        args += ["--output-schema", str(schema), "-o", str(output)]
    # Avoid OS argument length limits for long Markdown goals.
    with tempfile.TemporaryFile() as source:
        source.write(prompt.encode("utf-8"))
        source.seek(0)
        run(tree, *args, "-", stdin=source, log=directory / f"{role}-{iteration}.log")
    if role != "builder":
        value = json.loads(output.read_text())
        validate(value, json.loads(schema.read_text()))
        return value


def gate(tree, log):
    for cmd in ("gofmt -l cmd internal", "go vet ./...", "go test -race -count=1 ./...", "go build ./..."):
        with log.open("a") as f:
            f.write("$ " + cmd + "\n")
        rc, out = run(tree, *cmd.split(), log=log, check=False)
        if rc or (cmd.startswith("gofmt") and out.strip()):
            return rc or 1
    return 0


def publish(tree, branch, base, title, log):
    git(tree, "commit", "-m", title)
    run(tree, "git", "push", "-u", "origin", branch, log=log)
    return draft(tree, branch, base, title, log)


def draft(tree, branch, base, title, log):
    existing = run(tree, "gh", "pr", "list", "--head", branch, "--base", base,
                   "--json", "url", "--jq", ".[0].url // empty", log=log)[1].strip()
    if existing:
        return existing
    return run(tree, "gh", "pr", "create", "--draft", "--head", branch,
               "--base", base, "--title", title, "--body", "Automated task. Review before merge.",
               log=log)[1].strip()


def execute(t, opts, interactive=False):
    name = t["id"]
    directory = HOME / "runs" / name
    directory.mkdir(parents=True)
    tree = TREES / name
    branch = t["shift"] + "/" + name
    goal = t["goal"].encode("utf-8")
    state = {"task": {k: v for k, v in t.items() if k != "goal"},
             "goal_sha256": hashlib.sha256(goal).hexdigest(),
             "base": opts.base, "branch": branch, "max_rounds": opts.rounds}

    def mark(status, **fields):
        state.update(status=status, **fields)
        save(directory / "state.json", state)
        refresh()
        print(name, status, flush=True)
        return status

    try:
        (directory / "goal.md").write_bytes(goal)
        mark("PLANNING")
        head = git(ROOT, "rev-parse", "--verify", "--end-of-options", opts.base + "^{commit}")
        git(ROOT, "worktree", "add", "-b", branch, str(tree), head)
        spec = agent(tree, directory, "spec", "Planner. Read only. Use exact supplied scope_files. "
                     "Use the embedded goal snapshot, do not reload goal_file. "
                     + json.dumps(t, ensure_ascii=False))
        if (spec["scope_files"] != t["scope_files"] or not spec["acceptance_criteria"]
                or not all(x.strip() for x in [spec["goal"], *spec["acceptance_criteria"]])):
            raise ValueError("invalid scope or acceptance criteria")
        if t.get("design_gate"):
            mark("DESIGN_GATE")
            if not interactive:
                return mark("NEEDS_HUMAN")
        if interactive:
            print(json.dumps(spec, indent=2))
            if input("Approve spec and design? [y/N] ") != "y":
                return mark("NEEDS_HUMAN")
        feedback = ""
        for i in range(1, opts.rounds + 1):
            mark("BUILDING", round=i, gate_rc=None)
            agent(tree, directory, "builder", "Builder. No Git writes. Only implement this spec: "
                  + json.dumps(spec) + "\nPrior review: " + feedback, i)
            if git(tree, "branch", "--show-current") != branch or git(tree, "rev-parse", "HEAD") != head:
                raise ValueError("branch or HEAD changed")
            files = changes(tree)
            outside = check_scope_diff(files, spec["scope_files"])
            if outside:
                mark("SCOPE_BLOCKED", out_of_scope_files=outside, scope_ok=False)
                enforce_scope_before_pr(tree, outside, opts.scope, HOME / "quarantine" / name)
                if opts.scope == "block":
                    return "SCOPE_BLOCKED"
                files = changes(tree)
            if not files or check_scope_diff(files, spec["scope_files"]):
                return mark("SCOPE_BLOCKED")
            for p in files:
                if not p.endswith(".go") or (tree / p).resolve() != tree / p:
                    return mark("SCOPE_BLOCKED")
            git(tree, "add", "-A", "--", *files)
            staged = git(tree, "diff", "--cached", "--no-renames", "--name-only", "-z", "HEAD")
            if sorted(staged.split("\0")[:-1]) != files:
                return mark("SCOPE_BLOCKED")
            diff = git(tree, "diff", "--cached", "--no-ext-diff", "--unified=0")
            if re.search(r"(?im)^\+.*(?:BEGIN [A-Z ]*PRIVATE KEY|gh[pousr]_[A-Za-z0-9]{30,}|AKIA[A-Z0-9]{16}|(?:password|api_?key|secret|token)\s*[:=]+\s*\"[^\"]{8,})", diff):
                return mark("SCOPE_BLOCKED", error="possible credential")
            snapshot = git(tree, "write-tree")
            log = directory / f"gate-{i}.log"
            rc = gate(tree, log)
            outside = check_scope_diff(changes(tree), spec["scope_files"])
            mark("VERIFYING", gate_rc=rc, scope_ok=not outside, out_of_scope_files=outside)
            review = agent(tree, directory, "review",
                           "Independent verifier. Inspect git diff HEAD and spec. Fail on gate errors, "
                           "scope violations, secrets or unsafe changes. " + json.dumps([spec, state])
                           + "\nOriginal goal snapshot:\n" + t["goal"]
                           + "\nGate tail:\n" + log.read_text()[-8000:], i)
            feedback = json.dumps(review) + log.read_text()[-4000:]
            if outside:
                return mark("SCOPE_BLOCKED")
            if rc or review["verdict"] != "PASS" or review["blocking_issues"]:
                continue
            if (git(tree, "write-tree") != snapshot or git(tree, "diff", "--name-only")
                    or changes(tree) != files or git(tree, "rev-parse", "HEAD") != head
                    or git(tree, "branch", "--show-current") != branch):
                return mark("SCOPE_BLOCKED")
            mark("READY_FOR_PR")
            if opts.publish:
                url = publish(tree, branch, opts.base, name, directory / "publish.log")
                return mark("DRAFT_PR", url=url)
            return "READY_FOR_PR"
        return mark("NEEDS_HUMAN")
    except Limited:
        mark("RATE_LIMITED")
        raise
    except Exception as exc:
        return mark("PR_FAILED" if state["status"] == "READY_FOR_PR" else "NEEDS_HUMAN", error=str(exc))


def refresh():
    try:
        dashboard.write(HOME, queue())
    except (OSError, ValueError, KeyError, TypeError) as exc:
        print(f"Dashboard update failed: {exc}", flush=True)


def parser():
    p = argparse.ArgumentParser()
    p.add_argument("--base", default="master")
    p.add_argument("--rounds", type=int, choices=(1, 2, 3), default=2)
    p.add_argument("--scope", choices=("block", "quarantine", "revert"), default="quarantine")
    p.add_argument("--publish", action="store_true")
    return p


if __name__ == "__main__":
    cli = parser()
    cli.add_argument("id")
    opts = cli.parse_args()
    with lock():
        try:
            tasks = queue("day")
            if opts.id not in tasks:
                cli.error("Expected an ID from queue.day.jsonl")
            row = dashboard.rows(HOME, tasks)[opts.id]
            if row["status"] != "PENDING":
                raise SystemExit("Existing run. Check task_cli.py show before retrying.")
            result = execute(dict(tasks[opts.id], id=row["run"]), opts, True)
            raise SystemExit(0 if result in ("READY_FOR_PR", "DRAFT_PR") else 1)
        except Limited:
            raise SystemExit(RATE_LIMIT_EXIT_CODE)
