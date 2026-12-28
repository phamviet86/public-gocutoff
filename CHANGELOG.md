# Changelog

## Unreleased

First version.

- `scan` prints API changes since a training cutoff, as text or JSON.
- `sync` writes notes into a marked block in `AGENTS.md` or another file.
- `status` checks that the block is current, for use in CI.

### Changed after the first review

- `sync` refuses Go module files, links to files that do not exist, and links that leave the project unless `--allow-outside` is given.
- `sync` keeps edits made to the notes file while it runs.
- New notes files respect the umask.
- Tightened type parameter constraints and renamed packages are reported.
- Types of packages that the project does not import but uses, for example through an alias, are compared. So are named parameter types of the functions it calls.
- Text from string constants and struct tags never reaches the output. In the notes, names, types and versions are limited in length and characters.
- Notes on new modules name the replacement if there is one.
- Removed symbols come before changed members that the project does not use.
- Differences in types of other modules are counted in a warning.
- A failed write to standard output gives exit code 2.

### Changed after the first benchmark

- Unused functions, methods and fields whose type changed are listed, after the changes to symbols in use. The other differences in unused symbols are counted.
- A note on a function with a new result type names added functions that return the old one.
- The import paths of other packages in new types are given.
- A baseline that needs a newer Go version is loaded with that version if `GOTOOLCHAIN` allows it.
- The notes no longer say that nothing changed if a dependency was not checked, and they name dependencies without a tagged release.
- `sync` keeps the old notes if every dependency that is not skipped fails.

### Changed after the second review

- The temporary copy of an existing notes file is readable only by its owner.
- A named constraint that accepts other types is reported, also when it is embedded, together with the functions and types that use it. So are type parameters of generic aliases.
- A method that moved to a pointer receiver is described as such, not as removed.
- The hint at a replacement function compares all results.
- A type that differs only in struct tags is described as such. The tags are not shown.
- The exported fields of a small struct type are listed if a changed field now holds that type.

### Changed after a test of a fresh install

- A dependency that the project imports is checked even if `go.mod` marks it `// indirect`. `go get` writes that mark until `go mod tidy` runs; before, gocutoff said that nothing had changed.
