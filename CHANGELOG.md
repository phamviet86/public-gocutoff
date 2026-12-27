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
