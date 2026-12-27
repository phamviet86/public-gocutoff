# Agent effect benchmark

Compares a coding agent with and without gocutoff's notes. See [PLAN.md](PLAN.md) for the design and [REPORT.md](REPORT.md) for the result of the first 30 runs.

```sh
python3 bench.py check                         # reference solutions pass, stubs fail
python3 bench.py prepare --gocutoff ./gocutoff # copies under $AGENT_EFFECT_WORK, default /tmp/agent-effect
python3 bench.py prompt <run id>               # prompt for one worker
python3 bench.py grade && python3 bench.py report
```

`prepare` refuses to run while `results/runs.json` exists. Workers are started by hand or by another agent, one per run id. Their tool calls, tokens and duration go into `results/usage.json`, keyed by run id: `{"<run id>": {"tool_uses": 3, "tokens": 12000, "duration_ms": 20000}}`. `grade` counts only runs listed there.

The task projects are under `testdata`, so the Go tool ignores them.

Round 2 checks a later version of gocutoff on two of the tasks. Put `--round2` before the command, for example `python3 bench.py --round2 prepare --gocutoff ./gocutoff`. Its data is in `results/round2`, and `usage.json` there has the same format.
