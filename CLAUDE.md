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

## Guarantees

What the `ccreel` CLI's subcommands and output, the shape of the data placed on the hub, the promises of push and pull, and the `find` ranking the bundled skill relies on promise is written as `// Guarantee: <one English sentence>` right before the test that holds it. The look of the fzf screen, operations checked by hand, and internals (such as the provisional-ranking hit count staying the same where rg is absent) are not guarantees.

- Before adding, changing or removing a guarantee, put the English sentence and its Japanese translation in the issue's 保証 section and get the user's approval
- After editing the comments, regenerate `docs/guarantees.md` with `python3 .claude/scripts/guarantees.py list --write`. Do not edit it by hand
- Before committing, run `python3 .claude/scripts/guarantees.py changed` and ask the user about any existing guarantee it reports that was not approved

## No real values

The hub destination, device names and the list of config dirs are passed in from a config file or environment variables.
Do not write host names, IPs or user names in code, fixtures or documents.
