"""Exercise two queued tasks with fixture agents and real Go gates in a disposable repo."""
import json
from pathlib import Path
import shutil
import tempfile
from unittest.mock import patch

import orchestrator as c

FIXTURES = {
    "worker-bounds": '''package config

import (
    "strings"
    "testing"
    "time"
)

func TestNightWorker(t *testing.T) {
    for _, tc := range []struct{ count, timeout, field string; n int }{
        {"0","1s","WORKER_COUNT",0}, {"1","0.5s","",1},
        {"64","500ms","",64}, {"65","1s","WORKER_COUNT",0},
        {"x","1s","WORKER_COUNT",0}, {"1","0s","JOB_TIMEOUT",0},
        {"1","x","JOB_TIMEOUT",0},
    } {
        t.Setenv("WORKER_COUNT", tc.count)
        t.Setenv("JOB_TIMEOUT", tc.timeout)
        cfg, err := LoadWorker()
        if tc.field != "" {
            if err == nil || !strings.Contains(err.Error(), tc.field) { t.Fatal(tc,err) }
        } else if err != nil || cfg.Count != tc.n || cfg.Timeout != 500*time.Millisecond { t.Fatal(tc,cfg,err) }
    }
}
''',
    "correlation-boundaries": '''package obs

import (
    "net/http"
    "net/http/httptest"
    "regexp"
    "strings"
    "testing"
)

func TestNightCorrelation(t *testing.T) {
    for _, tc := range []struct{ id string; keep bool }{
        {strings.Repeat("a",96),true}, {strings.Repeat("b",97),false},
        {"",false}, {"đ",false}, {"a._-9",true},
    } {
        r := httptest.NewRequest("GET","/",nil)
        r.Header.Set(Header,tc.id)
        w := httptest.NewRecorder()
        var id string
        HTTP(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){ id=ID(r.Context()) })).ServeHTTP(w,r)
        if id != w.Header().Get(Header) || (tc.keep && id != tc.id) ||
            (!tc.keep && !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(id)) { t.Fatal(tc,id) }
    }
}
''',
}


def fixture(tree, directory, role, prompt, iteration=0):
    task = c.queue("night")[tree.name]
    if role == "builder":
        file = tree / task["scope_files"][0]
        file.write_text(FIXTURES[tree.name])
        c.run(tree, "gofmt", "-w", str(file))
        return
    if role == "spec":
        data = dict(goal=task["goal"], scope_files=task["scope_files"],
                    non_goals=[], acceptance_criteria=[task["goal"]])
    else:
        data = dict(verdict="PASS", blocking_issues=[], notes="fixture")
    c.validate(data, json.loads((c.HOME / "schemas" / f"{role}.schema.json").read_text()))
    c.save(directory / f"{role}.json", data)
    return data


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "repo"
        home = root / ".orchestrator"
        home.mkdir(parents=True)
        for name in ("cmd", "internal"):
            shutil.copytree(c.ROOT / name, root / name)
        for name in ("go.mod", "go.sum", "AGENTS.md"):
            shutil.copy(c.ROOT / name, root)
        shutil.copytree(c.HOME / "schemas", home / "schemas")
        for shift in ("day", "night"):
            shutil.copy(c.HOME / f"queue.{shift}.jsonl", home)
        shutil.copytree(c.HOME / "goals", home / "goals")
        c.git(root, "init", "-b", "master")
        c.git(root, "add", ".")
        c.git(root, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-m", "fixture")
        with patch.multiple(c, ROOT=root, HOME=home, TREES=root.parent / "wt", agent=fixture):
            opts = c.parser().parse_args(["--rounds", "1"])
            for name in FIXTURES:
                if c.execute(c.queue("night")[name], opts) != "READY_FOR_PR":
                    for path in (home / "runs" / name).glob("*"):
                        print(path.read_text()[-1500:])
                    raise SystemExit(1)


if __name__ == "__main__":
    main()
