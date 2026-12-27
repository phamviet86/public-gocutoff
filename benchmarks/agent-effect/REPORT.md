# Report: do the notes help a coding agent?

This follows [PLAN.md](PLAN.md). It covers the 30 runs of the oneshot setting: one agent, five tasks, three repeats, with and without the notes. The agent could not compile.

## Result

The code passed the hidden test in 9 of 15 runs with the notes (95% interval 36% to 80%) and in 3 of 15 without them (7% to 45%). Fisher's exact test gives p = 0.060, which is not significant at the 5% level. Every answer that compiled also passed the test.

| Task | Passes with notes | Passes without notes | Did the notes show the change that mattered? |
| --- | --- | --- | --- |
| `qdrant` | 3 of 3 | 0 of 3 | Yes |
| `otellog` | 3 of 3 | 0 of 3 | Yes |
| `promunit` | 3 of 3 | 3 of 3 | Partly, but the agent did not need them |
| `openapi` | 0 of 3 | 0 of 3 | No |
| `mcplog` | 0 of 3 | 0 of 3 | No |

The notes helped in the two tasks where they contained the change that the agent got wrong. They did nothing where that change was missing.

## Why two tasks failed in both conditions

**`openapi`.** All six answers wrote `Discriminator.Mapping` as `map[string]string`, and the compiler rejected it. The field is a `map[string]MappingRef` now and was a `StringMap[MappingRef]` in the baseline release. gocutoff found this change but left it out of the notes, because the project did not use `Discriminator` yet. The literal the agent wrote does not compile against the baseline either, so its knowledge of this field is older than the baseline that gocutoff assumed. No answer used the removed helpers such as `Float64Ptr`, which the notes did list.

**`mcplog`.** `server.WithLogger` still exists, but it now takes a `*slog.Logger` and returns an option for the MCP server, no longer for the HTTP transport. The transport option is now `WithStreamableHTTPLogger`. All six answers passed `WithLogger` to the transport. Two of them, both without notes, also imported the package `mcp-go/util`, which no longer exists; for these two the compiler reported only the import. The notes named neither option: gocutoff listed changed functions only if the project already used them, and it counted `WithStreamableHTTPLogger` among the additions it left out.

Both gaps are defects of gocutoff, not of the agent. It was changed after these runs; [round 2](PLAN.md#round-2) checks the change.

## What the agent wrote from memory

Before the runs, the same model answered one question per task without tools. The answers are summarized in [results/probe.json](results/probe.json). It wrote the old API for `otellog` and `mcplog`. For `qdrant` it said that the client has no snapshot methods and used REST. For `promunit` it wrote code without the removed option. The `openapi` question returned no answer.

## Limits

- **Only the oneshot setting ran.** The result says nothing about agents that can compile, which usually see such an error and can fix it. The 30 runs of the tools setting were not made.
- The sample is small: 15 runs per condition. Runs of one task are alike, and here all three always had the same outcome. The test treats them as independent, so p = 0.060 overstates the certainty.
- The author of the tool chose the tasks, and chose them because a changed API is involved. The result does not show how often this happens in ordinary work.
- One model was tested.
- The prompt told the agent to read `AGENTS.md`. An agent that is not told may not read it.
- The rule not to compile was an instruction, not a sandbox.
- The agents also had the project instructions of the session that started them in context. These were the same in both conditions.

## Round 2: after the fix

gocutoff was changed because of the two tasks that failed in both conditions, and then these two tasks were run again with new notes. This only checks that the fix reaches the agent. It is not independent evidence, it is not pooled with round 1, and part of the change (naming a likely replacement function) was written with `mcplog` in view.

| Task | Hidden test passes with notes | Without notes |
| --- | --- | --- |
| `mcplog` | 3 of 3 | 0 of 3 |
| `openapi` | 2 of 3 | 0 of 3 |

The failed `openapi` run with notes used the right type name but the wrong value for it: the notes name `MappingRef` without saying what it contains. After round 2, gocutoff was changed to list the exported fields of such a type. That change has not been tested with an agent. All 12 runs used the agent with only two tools. Data: [results/round2](results/round2).

## Effort

The first 16 runs used an agent with many tools and the last 14 one with only two, so their token counts cannot be pooled. Effort was a secondary measure and was not tested.

| Runs | Notes | Number | Mean tokens | Mean tool calls | Mean seconds |
| --- | --- | --- | --- | --- | --- |
| First 16 | with | 8 | 103,671 | 7.6 | 23.8 |
| First 16 | without | 8 | 103,196 | 7.4 | 26.3 |
| Last 14 | with | 7 | 29,354 | 6.3 | 21.3 |
| Last 14 | without | 7 | 27,931 | 6.6 | 17.5 |

Within each part, the runs with notes used slightly more tokens. The halves do not hold the same mix of tasks per condition, so the table does not isolate the cost of the notes.

## Data

- [results/results.json](results/results.json): outcome and compiler output of each run
- [results/raw](results/raw): the file each run produced
- [results/usage.json](results/usage.json): tokens, tool calls and duration
- [results/notes](results/notes): the `AGENTS.md` files with notes

Run `python3 bench.py report` to print the tables. Its token column pools both halves; use the table above instead. The deviations from the plan are listed in [PLAN.md](PLAN.md#deviations).
