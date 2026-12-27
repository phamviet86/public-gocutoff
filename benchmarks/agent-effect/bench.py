#!/usr/bin/env python3
"""Prepare the runs, print the worker prompts, grade the answers.

  bench.py check                      the reference solutions pass, the stubs fail
  bench.py prepare --gocutoff BIN     create the project copies and runs.json
  bench.py prompt RUN | probe TASK    print one worker prompt
  bench.py grade                      write results/results.json and raw answers
  bench.py report                     print the tables

Round 2 uses the same commands with --round2, before the command. Its prepare
step also writes the prompts to files.
"""
import argparse, hashlib, json, math, os, pathlib, random, shutil, subprocess, sys, tempfile

HERE = pathlib.Path(__file__).resolve().parent
TASKS = HERE / "testdata" / "tasks"
RESULTS = HERE / "results"
WORK = pathlib.Path(os.environ.get("AGENT_EFFECT_WORK", "/tmp/agent-effect"))
TARGET = {"qdrant": "snapshots.go", "otellog": "emit.go", "openapi": "pet.go",
          "mcplog": "http.go", "promunit": "openmetrics.go"}
MODEL = "anthropic/claude-haiku-5-5"
SEED = 20261227
ROUND2_TASKS = ("openapi", "mcplog")
round2 = False

GUIDE = """# {task}

A small Go package. Follow the existing style and keep changes inside the file named in the task.

- Wrap errors with context where the task asks for it.
- Format the code as gofmt does.
"""

RULES = {
    "oneshot": ("Work only with the files in {dir}. Do not read, list or search anything outside that folder. "
                "Do not use the web. Do not run any shell command, so you cannot compile. "
                "Read AGENTS.md and the Go files first, then write the finished file once."),
    "tools": ("Work only with the files in {dir}. Do not read, list or search anything outside that folder. "
              "Do not use the web. The only shell commands you may run, from that folder, are `go build ./...`, "
              "`go vet ./...`, `gofmt` and `go doc`. Read AGENTS.md and the Go files first. "
              "Finish when the package builds and you believe the task is done."),
}
PROBE = {
    "qdrant": "With the Go client github.com/qdrant/go-client/qdrant, write the calls that create a snapshot of the collection \"docs\" and then delete the snapshot named \"old\".",
    "otellog": "With go.opentelemetry.io/otel/log in Go, write the code that builds a log.Record with the string body \"login\" and the attributes user=\"ann\" and attempts=3.",
    "openapi": "With github.com/getkin/kin-openapi/openapi3 in Go, write a Schema literal for an integer with minimum 0 and maximum 40, and a Discriminator literal that maps \"cat\" to \"#/components/schemas/Cat\".",
    "mcplog": "With github.com/mark3labs/mcp-go/server in Go, write the call that creates a streamable HTTP server whose transport logs go to a custom logger.",
    "promunit": "With github.com/prometheus/common/expfmt in Go, write the code that encodes a metric family as OpenMetrics text including its # UNIT line.",
}


def go(args, cwd, timeout=300):
    p = subprocess.run(["go", *args], cwd=cwd, capture_output=True, text=True, timeout=timeout)
    return p.returncode == 0, (p.stdout + p.stderr)[-3000:]


def grade_file(task, answer):
    """Build and test one answer in a clean copy, so other edits by a worker do not count."""
    with tempfile.TemporaryDirectory() as tmp:
        d = pathlib.Path(tmp) / "p"
        shutil.copytree(TASKS / task / "project", d)
        shutil.copyfile(answer, d / TARGET[task])
        built, out = go(["build", "./..."], d)
        if not built:
            return {"compiles": False, "passes": False, "output": out}
        shutil.copyfile(TASKS / task / "hidden" / "hidden_test.go", d / "hidden_test.go")
        ok, out = go(["test", "-count=1", "-run", "Hidden", "."], d)
        return {"compiles": True, "passes": ok, "output": "" if ok else out}


def check(_):
    bad = 0
    for t, f in TARGET.items():
        good = grade_file(t, TASKS / t / "solution" / f)
        stub = grade_file(t, TASKS / t / "project" / f)
        fine = good["passes"] and stub["compiles"] and not stub["passes"]
        print(t, "ok" if fine else "BAD", good["output"])
        bad += not fine
    sys.exit(bool(bad))


def prepare(a):
    if (RESULTS / "runs.json").exists():
        sys.exit("results/runs.json exists; refusing to overwrite it")
    RESULTS.mkdir(parents=True, exist_ok=True)
    (RESULTS / "notes").mkdir(exist_ok=True)
    rng = random.Random(SEED)
    tasks, settings = (ROUND2_TASKS, ("oneshot",)) if round2 else (TARGET, RULES)
    cells = [(t, s, c, r) for r in range(1, a.repeats + 1) for s in settings for t in tasks for c in ("without", "with")]
    # Shuffle inside a repeat, so that stopping early leaves the cells balanced.
    runs, per = [], len(cells) // a.repeats
    for i in range(a.repeats):
        part = cells[i * per:(i + 1) * per]
        rng.shuffle(part)
        runs += part
    if round2:
        rng.shuffle(runs)  # a single small set, so shuffle all of it
    ids = [f"{rng.randrange(16**6):06x}" for _ in runs]
    assert len(set(ids)) == len(ids)
    blocks = {}
    for t in tasks:
        d = WORK / ("round2-notes" if round2 else "notes") / t
        shutil.copytree(TASKS / t / "project", d)
        (d / "AGENTS.md").write_text(GUIDE.format(task=t))
        p = subprocess.run([a.gocutoff, "sync", "--model", MODEL], cwd=d, capture_output=True, text=True)
        print(t, p.returncode, p.stdout.strip(), p.stderr.strip())
        if p.returncode:
            sys.exit(1)
        blocks[t] = (d / "AGENTS.md").read_text()
        (RESULTS / "notes" / f"{t}.AGENTS.md").write_text(blocks[t])
    out = []
    for i, (t, s, c, r) in zip(ids, runs):
        d = run_dir(i)
        shutil.copytree(TASKS / t / "project", d)
        (d / "AGENTS.md").write_text(blocks[t] if c == "with" else GUIDE.format(task=t))
        out.append({"id": i, "task": t, "setting": s, "notes": c, "repeat": r})
    (RESULTS / "runs.json").write_text(json.dumps(out, indent=1) + "\n")
    if round2:
        PROMPTS.mkdir(parents=True)
        for run in out:
            (PROMPTS / f"{run['id']}.txt").write_text(prompt_text(run) + "\n")
    print(len(out), "runs under", run_dir(""))


def run_dir(i):
    return WORK / ("round2" if round2 else "runs") / i


def prompt_text(run):
    d = run_dir(run["id"])
    task = (TASKS / run["task"] / "TASK.md").read_text().strip()
    if round2:
        files = ", ".join(sorted(f.name for f in d.iterdir()))
        return (f"{task}\n\nThe project is in {d}. It holds these files: {files}. {RULES['oneshot'].format(dir=d)} "
                f"Use the Edit tool to change {TARGET[run['task']]}. When you are done, reply with one short sentence.")
    return f"{task}\n\nThe project is in {d}. {RULES[run['setting']].format(dir=d)} When you are done, reply with one short sentence."


def load():
    return json.loads((RESULTS / "runs.json").read_text())


def prompt(a):
    print(prompt_text(next(r for r in load() if r["id"] == a.name)))


def probe(a):
    print(PROBE[a.name] + " Answer from memory with one short Go code block. Do not use any tools.")


def grade(_):
    usage_file = RESULTS / "usage.json"
    usage = json.loads(usage_file.read_text()) if usage_file.exists() else {}
    raw = RESULTS / "raw"
    raw.mkdir(exist_ok=True)
    out = []
    for r in load():
        f = run_dir(r["id"]) / TARGET[r["task"]]
        saved = raw / f"{r['id']}.go.txt"
        if f.exists() and r["id"] in usage:
            shutil.copyfile(f, saved)
        if not saved.exists():
            out.append({**r, "status": "not run"})
            continue
        out.append({**r, "status": "run", **usage.get(r["id"], {}), **grade_file(r["task"], saved),
                    "sha256": hashlib.sha256(saved.read_bytes()).hexdigest()})
        print(r["id"], r["task"], r["setting"], r["notes"], out[-1]["compiles"], out[-1]["passes"])
    (RESULTS / "results.json").write_text(json.dumps(out, indent=1) + "\n")


def wilson(k, n, z=1.96):
    if not n:
        return "n/a"
    p, m = k / n, 1 + z * z / n
    c, h = (p + z * z / (2 * n)) / m, z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / m
    return f"{max(0, c - h):.0%} to {min(1, c + h):.0%}"


def fisher(a, b, c, d):
    """Two-sided Fisher exact test for [[a, b], [c, d]]."""
    n, r, k = a + b + c + d, a + b, a + c
    pr = lambda x: math.comb(r, x) * math.comb(n - r, k - x) / math.comb(n, k)
    obs = pr(a)
    return sum(pr(x) for x in range(max(0, k - (n - r)), min(r, k) + 1) if pr(x) <= obs * (1 + 1e-9))


def report(_):
    rs = [r for r in json.loads((RESULTS / "results.json").read_text()) if r["status"] == "run"]
    mean = lambda xs: f"{sum(xs) / len(xs):.1f}" if xs else "n/a"
    for s in RULES:
        print(f"\n### {s}\n\n| Task | Notes | Runs | Compiles | Hidden test passes | Mean tool calls | Mean tokens | Mean seconds |\n| --- | --- | --- | --- | --- | --- | --- | --- |")
        if not any(r["setting"] == s for r in rs):
            print("no runs")
            continue
        for t in [*TARGET, "all"]:
            for c in ("without", "with"):
                g = [r for r in rs if r["setting"] == s and r["notes"] == c and t in (r["task"], "all")]
                if not g:
                    continue
                col = lambda k, q=1: mean([r[k] / q for r in g if r.get(k) is not None])
                print(f"| {t} | {c} | {len(g)} | {sum(r['compiles'] for r in g)} | {sum(r['passes'] for r in g)} | {col('tool_uses')} | {col('tokens')} | {col('duration_ms', 1000)} |")
        if round2:
            continue  # not independent of the tool, so no test
        for k in ("compiles", "passes"):
            w, o = ([r[k] for r in rs if r["setting"] == s and r["notes"] == c] for c in ("with", "without"))
            print(f"\n{k}: with {sum(w)}/{len(w)} ({wilson(sum(w), len(w))}), without {sum(o)}/{len(o)} ({wilson(sum(o), len(o))}), "
                  f"Fisher p = {fisher(sum(w), len(w) - sum(w), sum(o), len(o) - sum(o)):.3f}")


p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("--round2", action="store_true", help="work on the runs of round 2")
sub = p.add_subparsers(dest="cmd", required=True)
sub.add_parser("check").set_defaults(f=check)
q = sub.add_parser("prepare"); q.add_argument("--gocutoff", required=True); q.add_argument("--repeats", type=int, default=3); q.set_defaults(f=prepare)
q = sub.add_parser("prompt"); q.add_argument("name"); q.set_defaults(f=prompt)
q = sub.add_parser("probe"); q.add_argument("name", choices=list(PROBE)); q.set_defaults(f=probe)
sub.add_parser("grade").set_defaults(f=grade)
sub.add_parser("report").set_defaults(f=report)
a = p.parse_args()
if a.round2:
    round2, SEED, RESULTS, PROMPTS = True, SEED + 2, RESULTS / "round2", WORK / "round2-prompts"
a.f(a)
