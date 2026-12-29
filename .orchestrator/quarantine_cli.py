import argparse
import json
import shutil
import orchestrator as core


def main(args):
    root = core.HOME / "quarantine"
    if args.action == "list":
        for manifest in sorted(root.glob("*/manifest.json")):
            print(manifest.parent.name, manifest.read_text())
        return
    name = core.task_id(args.id)
    folder = root / name
    if folder.is_symlink() or root.is_symlink():
        raise ValueError("unsafe quarantine path")
    manifest = json.loads((folder / "manifest.json").read_text())
    print(name, manifest["files"])
    if args.action == "prune":
        if not args.dry_run:
            shutil.rmtree(folder)
        return
    tree = core.TREES / name
    if core.git(tree, "branch", "--show-current") not in {"day/" + name, "night/" + name}:
        raise ValueError("wrong task branch")
    if set(core.changes(tree)).intersection(manifest["files"]):
        raise ValueError("restore target has local changes")
    patch = folder / "changes.patch"
    cmd = ["apply", "--whitespace=nowarn", str(patch)]
    core.git(tree, "apply", "--check", str(patch))
    if not args.dry_run:
        core.git(tree, *cmd)


if __name__ == "__main__":
    cli = argparse.ArgumentParser()
    cli.add_argument("action", choices=("list", "restore", "prune"))
    cli.add_argument("id", nargs="?", default="")
    cli.add_argument("--dry-run", action="store_true")
    cli.add_argument("--prefer-patch", action="store_true", help="Patch is already the default")
    with core.lock():
        main(cli.parse_args())
