# Plan: do the notes help a coding agent?

Written before any worker was started and before the notes for these tasks were generated. Changes made later are listed under Deviations.

## Question

Does the block that `gocutoff sync` writes into `AGENTS.md` change how often an agent's code compiles and works, or how much effort the agent spends?

## Worker

Claude Haiku 5.5, started as a subagent with the Agent tool. models.dev lists its `knowledge` as 2026-06, so gocutoff compares each dependency with the newest release from before 2026-05-02. Sonnet is left out unless time remains: the newest Sonnet has `knowledge` 2026-10, which leaves few changes to test.

## Tasks

Five small Go packages, each with one function to write. Candidates came from running `apidiff` on 74 packages of popular modules (48 could be compared in the time available), between the last release before 2026-05-02 and the latest release on 2026-12-27. Modules were kept if an ordinary task touches an incompatible change.

| Task | Module | Change the task touches |
| --- | --- | --- |
| `qdrant` | `github.com/qdrant/go-client` v1.21.0 | `CreateSnapshot` and `DeleteSnapshot` take request structs |
| `otellog` | `go.opentelemetry.io/otel/log` v1.48.0 | `log.KeyValue`, `log.Value` and their constructors are replaced by the `attribute` package |
| `openapi` | `github.com/getkin/kin-openapi` v0.154.0 | `Float64Ptr` and similar helpers are gone; `Discriminator.Mapping` is a plain map |
| `mcplog` | `github.com/mark3labs/mcp-go` v1.10.0 | `WithLogger` is now an option of another type; the transport option has a new name |
| `promunit` | `github.com/prometheus/common` v0.75.0 | `expfmt.WithUnit` is gone; units are always written |

The task texts, starter code, reference solutions and hidden tests were written before the notes were generated.

## Probe

One worker per task is asked, without tools, to write the affected call from memory. This shows whether the model writes the old API. The tasks are kept whatever the answer is, and the answers are reported.

## Conditions

- **without**: `AGENTS.md` holds a short project guide.
- **with**: the same guide plus the block from `gocutoff sync --model anthropic/claude-haiku-5-5`, not edited.

Both conditions get the same prompt, which tells the worker to read `AGENTS.md` and never mentions gocutoff or a change.

## Settings

- **oneshot**: no shell commands, so no compiler; the worker writes the file once.
- **tools**: the worker may run `go build`, `go vet`, `gofmt` and `go doc` in its folder.

In both, the worker may read only its own folder and may not use the web. These limits are instructions, not a sandbox.

## Runs

5 tasks x 2 conditions x 2 settings x 3 repeats = 60 runs, plus 5 probes. At most 8 run at a time. Folder names are random and do not show the condition. The order is shuffled within each repeat, so an early stop leaves the cells nearly balanced.

## Measures

`bench.py grade` puts only the target file into a clean copy of the project.

- Primary: the hidden test passes, in the oneshot setting, with against without notes, pooled over tasks.
- Secondary: compiles; the same two measures in the tools setting; tool calls, tokens and duration as reported by the Agent tool.

Reported with 95% Wilson intervals and a two-sided Fisher exact test. The test treats runs as independent, although runs of one task are alike, so it overstates certainty. With 15 runs per pooled cell, only a large difference can be detected. No result is dropped because of its direction. A run that ends in an error of the Agent tool is repeated once and noted.

## Deviations

- The session that prepared this benchmark had no Agent tool, so it could not start workers. No probe and no run had been made when this line was written.
- With Go 1.24.7 on `PATH`, `gocutoff sync` could not load the baseline of `otellog` and stopped with an error on `openapi`, because the baseline release needs Go 1.25 and the command did not switch toolchains. The notes were therefore generated with Go 1.26.12 on `PATH`. gocutoff itself was not changed, and the notes were not edited. No worker had seen the first set.

## What the notes contain

Checked after generation and before any run. The tasks were not changed afterwards.

| Task | Does the block show the change the task touches? |
| --- | --- |
| `qdrant` | Yes, old and new signatures |
| `otellog` | Yes, but `attribute` is not given with its import path |
| `openapi` | Partly: the removed helpers are listed, the changed type of `Discriminator.Mapping` is not |
| `mcplog` | No: `WithLogger` changed its signature but still exists, and changed top-level functions are listed only if the project already uses them. The new option `WithStreamableHTTPLogger` is among the additions left out |
| `promunit` | Partly: `WithUnit` is listed as removed, but not that units are now always written |
