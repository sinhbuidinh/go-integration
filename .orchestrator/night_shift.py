"""One locked pass over the queue. Units are operator estimates."""
from datetime import datetime, timezone
import json
import orchestrator as core


def alert(message):
    with (core.HOME / "alerts.log").open("a") as f:
        print(datetime.now(timezone.utc).isoformat(), message, file=f)


def batch(opts):
    path = core.HOME / "quota.json"
    q = json.loads(path.read_text()) if path.exists() else {
        "budget": opts.budget, "used_units": 0, "tasks": {},
        "alerted_50": False, "alerted_80": False}
    if q.get("halt") == "RATE_LIMITED":
        return core.RATE_LIMIT_EXIT_CODE
    if q["budget"] <= 0 or q["used_units"] < 0:
        raise ValueError("invalid budget")
    failed = False
    tasks = core.queue("night")
    for key, row in core.dashboard.rows(core.HOME, tasks).items():
        if row["status"] != "PENDING":
            continue
        name = row["run"]
        task = dict(tasks[key], id=name)
        projected = q["used_units"] + task["units"]
        for pct in (50, 80):
            key = f"alerted_{pct}"
            if projected * 100 >= pct * q["budget"] and not q.get(key):
                alert(f"{name}: projected >= {pct}%")
                q[key] = True
        if projected * 100 > 90 * q["budget"] or q["used_units"] * 100 >= 90 * q["budget"]:
            if q.get("halt") != "BUDGET":
                alert(f"{name}: budget stop")
            q["halt"] = "BUDGET"
            core.save(path, q)
            break
        q.pop("halt", None)
        q["used_units"] = projected
        q["tasks"][name] = "RUNNING"
        core.save(path, q)
        try:
            status = core.execute(task, opts)
        except core.Limited:
            q["halt"] = q["tasks"][name] = "RATE_LIMITED"
            core.save(path, q)
            alert(f"{name}: RATE_LIMITED")
            return core.RATE_LIMIT_EXIT_CODE
        q["tasks"][name] = status
        core.save(path, q)
        if status not in ("READY_FOR_PR", "DRAFT_PR"):
            failed = True
            alert(f"{name}: {status}")
    return int(failed)


if __name__ == "__main__":
    cli = core.parser()
    cli.add_argument("--budget", type=int, default=100, help="Initial budget only")
    cli.add_argument("--dry-run", action="store_true")
    args = cli.parse_args()
    if args.dry_run:
        for task in core.queue("night").values():
            print(task["id"], task["units"], *task["scope_files"])
    else:
        with core.lock():
            try:
                raise SystemExit(batch(args))
            finally:
                core.refresh()
