# ccreel

A Go CLI that shares Claude Code session history across devices and resumes a session picked with fzf.
It also emits the same content as JSON so Claude Code can look up past conversations mid-dialogue.
Supported range is in Scope of `README.md`; design decisions are in `docs/design-decisions.md`.

Phase: **MVP**.

@docs/context/conventions.md
@docs/context/structure.md
@docs/context/domain.md

## Commands

```bash
go build ./...
go vet ./...
go test ./...
go run ./cmd/ccreel list --config-dir testdata    # run against the fixtures
nix build                                          # the flake package. Tests are not run in the sandbox
```

## 検証手段

`go vet ./...` and `go test ./...`. CI runs the same two.

The `internal/hubsync` tests use a local temp directory as the hub and really run rsync. They do not use ssh.

Verify reading changes with the fixtures in `testdata/`. Fixtures are built from fictional sessions;
do not copy real history (the contents of `~/.claude*/projects`). Run against real history only
to look at run time or counts, and do not leave the output in the repo.

## No real values

The hub destination, device names and the list of config dirs are passed in from a config file or environment variables.
Do not write host names, IPs or user names in code, fixtures or documents.
