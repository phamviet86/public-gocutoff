# gocutoff

Command-line tool that reports Go dependency API changes after a model's training cutoff. The binary is `gocutoff`; the module is `github.com/phamviet86/public-gocutoff`.

## Commands

- Build: `go build ./cmd/gocutoff`
- Test: `go test -race ./...` (offline, needs only the `go` command)
- Check: `gofmt -l .` must print nothing, and `go vet ./...` must pass
- Accept changed notes: `go test ./internal/cli -update`, then review `internal/cli/testdata`

## Layout

- `cmd/gocutoff`: entry point
- `internal/cli`: flags, commands, exit codes, and the end-to-end tests with the `file://` proxy fixtures
- `internal/cutoff`: date parsing and the models.dev lookup
- `internal/gocmd`: runs the `go` command, scratch modules
- `internal/project`: loads the user's module, records used symbols
- `internal/scan`: picks baselines and compares each dependency
- `internal/apichange`: parses, relates and ranks apidiff messages
- `internal/notes`: renders the block and edits it inside a file

## Rules

- Never write to the user's `go.mod`, `go.sum` or `go.work.sum`.
- `apidiff` can print to standard output; call it only through `apichange.Diff`.
- Keep the block deterministic for the same inputs, because `status` compares it byte for byte.
- `golang.org/x/exp` and `golang.org/x/tools` are held at versions that support Go 1.24. Newer `x/exp` versions need Go 1.25.
