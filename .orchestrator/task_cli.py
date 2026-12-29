"""Inspect the queue without starting agents. Mutations share the runner lock."""
import argparse
import json
import dashboard
import orchestrator as core


def update(action, row, tasks):
    runs = core.HOME / "runs"
    folder = runs / row["run"]
    status = row["status"]
    if action == "retry":
        if status not in {"NEEDS_HUMAN", "SCOPE_BLOCKED", "PR_FAILED", "MODIFIED",
                          "RATE_LIMITED", "INCOMPLETE", "CLOSED"}:
            raise ValueError(f"Cannot retry {status}")
        quota = dashboard.read(core.HOME / "quota.json")
        if quota.get("halt") == "RATE_LIMITED":
            raise ValueError("Rate limit active. Wait for quota recovery.")
        suffix = f"-r{len(row['history']) + 1}"
        name = row["id"][:64-len(suffix)] + suffix
        index = runs / ".attempts.json"
        attempts = dashboard.read(index)
        if (name in tasks or name in quota.get("tasks", {}) or (runs / name).exists()
                or (core.TREES / name).exists() or any(name in ids for ids in attempts.values())
                or core.git(core.ROOT, "branch", "--list", "day/" + name, "night/" + name)):
            raise ValueError(f"Retry ID already used: {name}")
        runs.mkdir(exist_ok=True)
        attempts.setdefault(row["id"], []).append(name)
        core.save(index, attempts)
        print(f"{name} PENDING")
    elif action == "archive":
        if status not in {"READY_FOR_PR", "DRAFT_PR", "MERGED"} or not row["state"]:
            raise ValueError(f"Cannot archive {status}")
        core.save(folder / "archived.json", {"status": status})
        print(row["id"], "ARCHIVED")
    elif action == "sync":
        if row["last"] != "DRAFT_PR" or row["pr"] == "-":
            raise ValueError("Expected a draft PR with a URL")
        result = core.run(core.ROOT, "gh", "pr", "view", row["pr"], "--json", "state,headRefName")[1]
        pr = json.loads(result)
        state = row["state"]
        if pr["headRefName"] != state["branch"]:
            raise ValueError("Unexpected PR branch")
        if pr["state"] in {"MERGED", "CLOSED"}:
            state["status"] = pr["state"]
            core.save(folder / "state.json", state)
        print(row["id"], pr["state"])


def main():
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="action", required=True)
    listing = commands.add_parser("list")
    listing.add_argument("--status", type=str.upper)
    commands.add_parser("refresh")
    for command in ("show", "retry", "archive", "sync"):
        commands.add_parser(command).add_argument("id")
    args = parser.parse_args()
    tasks = core.queue()
    if args.action in {"list", "show"}:
        rows = dashboard.rows(core.HOME, tasks)
        if args.action == "show":
            if args.id not in rows:
                parser.error("Unknown task ID")
            print(json.dumps(rows[args.id], ensure_ascii=False, indent=2))
        else:
            print(dashboard.render(row for row in rows.values()
                                   if not args.status or row["status"] == args.status), end="")
        return
    with core.lock():
        if args.action != "refresh":
            if args.id not in tasks:
                parser.error("Unknown task ID")
            update(args.action, dashboard.rows(core.HOME, tasks)[args.id], tasks)
        dashboard.write(core.HOME, tasks)


if __name__ == "__main__":
    try:
        main()
    except core.Limited:
        raise SystemExit(core.RATE_LIMIT_EXIT_CODE)
    except (OSError, ValueError, RuntimeError) as exc:
        raise SystemExit(str(exc))
