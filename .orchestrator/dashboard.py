"""Read-only view of the queue and local attempts."""
from collections import Counter
import hashlib
import json
import re


def read(path):
    return json.loads(path.read_text()) if path.exists() else {}


def rows(home, tasks):
    runs = home / "runs"
    quota = read(home / "quota.json").get("tasks", {})
    attempts = read(runs / ".attempts.json")
    result = {}
    reserved = {item for history in attempts.values() for item in history}
    if reserved.intersection(tasks):
        raise ValueError("Queue ID conflicts with an existing retry")
    for key, task in tasks.items():
        history = [key, *attempts.get(key, [])]
        name = history[-1]
        if not re.fullmatch("[a-z0-9][a-z0-9-]{0,63}", name):
            raise ValueError("Invalid run ID")
        folder = runs / name
        state = read(folder / "state.json")
        last = state.get("status") or quota.get(name) or ("INCOMPLETE" if folder.exists() else "PENDING")
        digest = hashlib.sha256(task["goal"].encode("utf-8")).hexdigest()
        status = last
        if state.get("goal_sha256", digest) != digest:
            status = "MODIFIED"
        elif (folder / "archived.json").exists():
            status = "ARCHIVED"
        rc = state.get("gate_rc")
        result[key] = dict(id=key, shift=task["shift"], run=name, history=history, status=status, last=last,
                           goal=task.get("goal_file", "inline"),
                           round=f"{state['round']}/{state.get('max_rounds', '?')}" if state.get("round") else "-",
                           gate="-" if rc is None else ("PASS" if rc == 0 else "FAIL"),
                           pr=state.get("url") or "-", state=state)
    return result


def render(items):
    data = list(items)
    counts = Counter(row["status"] for row in data)
    summary = " · ".join(f"{k} {v}" for k, v in counts.items())
    lines = ["# Task Dashboard", "", f"Tổng {len(data)} · {summary}", "",
             "| ID | Shift | Run | Trạng thái | Lần chạy gần nhất | Vòng | Gate | PR |",
             "| --- | --- | --- | --- | --- | --- | --- | --- |"]
    for row in data:
        lines.append("| {id} | {shift} | {run} | {status} | {last} | {round} | {gate} | {pr} |".format(**row))
    return "\n".join(lines) + "\n"


def write(home, tasks):
    tmp = home / "TASK_STATUS.tmp"
    tmp.write_text(render(rows(home, tasks).values()), encoding="utf-8")
    tmp.replace(home / "TASK_STATUS.md")
