# Contributing

Bug reports and pull requests are welcome.

- For a wrong or missing note, please include the module, the two versions, the cutoff and the output of `gocutoff scan --all`.
- Before you open a pull request, run `gofmt -l .`, `go vet ./...` and `go test -race ./...`.
- Tests must not use the network. Add a fixture module in `internal/cli/cli_test.go` instead.
- If a change alters the notes on purpose, run `go test ./internal/cli -update` and check the diff of the golden files.
- Add a line to `CHANGELOG.md` for a change that users can see.
