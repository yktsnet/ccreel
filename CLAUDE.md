# ccreel

A Go CLI that shares Claude Code session history across devices and resumes a session picked with fzf.
It also emits the same content as JSON so Claude Code can look up past conversations mid-dialogue.
Supported range is in Scope of `README.md`; design decisions are in `docs/design-decisions.md`.

Phase: **MVP**.

## Conventions

- Depend only on the standard library. Call fzf, rsync and rg as external commands; do not replace them with Go libraries
- The jsonl format is not published, so do not fail on an unknown `type` or missing fields.
  Skip unreadable lines and build from what could be read
- Dispatch on line content before decoding. Lines such as raw API data reach several MB, and decoding every line makes the list slow
- Subcommands such as `list` have two output forms: a table for people and `--json` (JSON Lines).
  Treat JSON field names as public surface; when changing them, fix the skill and README too
- Keep what counts as a prompt typed by a person aligned with `promptText` in `internal/session`. `isMeta`, `isSidechain`, `tool_result`, command output and the text indicating interruption (`[Request interrupted by user]`) are not counted. Prompts with an image and prompts starting with a paste (`<pasted_content>`) are counted
- Write comments in English, WHY only. Write runtime messages (errors, help) in English

## Domain

Names and boundaries of the things ccreel handles.

- **Session**: one `projects/<project name>/<uuid>.jsonl`. Append-only, and each is written on only one device.
  The UUID is the session's identity; the project name is just where it sits. Moving to a worktree or the like midway can
  split the same UUID across several projects. Then use the most recently updated one
- **Pi session**: one `sessions/--<cwd>--/<time>_<uuid>.jsonl` under a Pi data directory. The hub carries it like a Claude Code
  session, with the home in the project name as `~` (`--home-<user>-src-x--` → `--~-src-x--`)
- **Attachments**: `subagents/`, `tool-results/` and `workflows/` under `<uuid>/`. They hold the exchanges inside subagents,
  offloaded large tool output and so on. resume does not need them. They are not carried to the hub or listed
- **config dir**: a location switched by `CLAUDE_CONFIG_DIR`, such as `~/.claude` or `~/.claude-work`.
  The hub keeps them separate per config dir. The picker's list combines the config dirs in `CCREEL_CONFIG_DIRS`,
  and resume opens with the config dir that holds the session
- **Project name**: the launch cwd with `/` replaced by `-`. Home paths differ per device
  (`-Users-<user>` and `-home-<user>`), so the hub stores the home part replaced with `~` (`-home-<user>-src-x` → `~-src-x`)
- **Hub**: a location on a VPS that each device pushes to and pulls from. Under the project name with `~`, it keeps only one per UUID.
  The jsonl on the hub also has the leading home of `"cwd"` replaced with `~`, so the same session is the same bytes whichever device pushes it.
  Those more than 40 days past their last update are deleted
- **Local copy**: pull carries to the local config dir only those updated in the last 30 days (Claude Code's retention period).
  Older ones exist only on the hub
- **Processing flow**: `push → hub → pull (path rewriting) → read core → fzf screen / JSON output`
  - push: local config dir to hub. Keeps the newer one per file
  - pull: hub to local config dir. Restores the leading `~` of project names and of `"cwd"` in jsonl to the local home
  - resume: if the recorded cwd is absent locally, open in a local ancestor directory. The jsonl content is not rewritten
  - read core: reads jsonl and returns the list, search, body and outline. The screen and JSON go only through here

## Data flow

```
<config dir>/projects/*/*.jsonl
  ├─ Discover → ScanAllCached(Scan) → []Meta  → list
  ├─ Find → ReadTurns → []Turn          → show / outline
  ├─ Candidates(rg) → Search            → search
  ├─ ParseQuery → collect(rg) → score → decide → find
  └─ pull → Discover (finder ranking when there is a query) → ScanAllCached → fzf → Find → ResumeDir → claude --resume → pick
                                                                  (from the second on, tmux new-window)

push: <config dir>/projects → mirror (ContentToHub) → rsync → <hub>/<config dir name>/projects
pull: <hub>/<config dir name>/projects → rsync (last 30 days) → mirror → <config dir>/projects (ContentFromHub)
```

History reaches several GB, and reading it all takes seconds before the list appears. So `list` and `pick` (without a query) keep one list row per jsonl in `$XDG_CACHE_HOME/ccreel/meta.json` and do not reread those with unchanged size and mtime. When the running binary changes, everything is discarded and reread.

The mirror is by default at `$XDG_CACHE_HOME/ccreel/<config dir name>`. Files written to the mirror get the original mtime back,
so that pushing what pull brought makes rsync judge there is no difference.

push is built to be called every minute by a timer. If no session changed and the last send is done, it finishes without connecting to the hub.
Changes that could not be sent are recorded in the mirror's `.push-pending` and resent on the next push. Sessions more than 40 days past their last update are deleted from the hub and mirror once a day,
and the last deletion time is kept in `.last-prune`. push and pull are mutually excluded by the mirror's `.lock`; on overlap they stop without waiting.
pull fetches the hub's listing with mtimes and rsyncs only what is newer on the hub than the local mirror. With nothing new, rsync is not started and it finishes with a single ssh.

The picker's right pane shows the Markdown that `ccreel preview <id>` emits, colored if bat is present. fzf opens full screen. Time since update is shown within 24 hours as elapsed time such as `*12m` or `*3h` (`*now` under 1 minute), and before that as a day count in 24-hour units up to 9 days in the form `*1d` (24 to 48 hours ago). Like `@repo` and `#number`, typing this form narrows the list.

`ccreel` with no arguments is the same as `pick`. pick lists the config dirs in `CCREEL_CONFIG_DIRS` together and pulls per config dir.
pull runs only when a hub is configured and `--no-pull` is not given. Even if pull fails, the list is shown from local sessions.
In fzf, Tab selects several. The first resumes in the current pane and from the second on in new tmux windows. Outside tmux only the first is opened.

The list does not show sessions run with `claude -p` (jsonl `entrypoint` is `sdk-cli`).
`list` and `pick` also exclude sessions with a single prompt by default; `--all` shows them. `find` and `search`, which search by words, do not exclude them.
The repo is decided from the cwd where it was launched. Only for sessions launched in home is it decided from the last cwd. The place resume moves to is the last cwd.

A config dir can also be a Pi data directory (`~/.pi/agent`). The picker marks each row with a two-letter abbreviation of the model that answered (`cl:`, `ag:`); `list` shows Pi sessions as `[pi:<model>]`, where the model is the one that answered first and does not change when the model is switched later. They reopen with `pi --session <path>`. Extensions that run another agent under Pi leave a copy in that agent's history; `DropCopies` hides those from `list`, `pick`, `find`, and `search`, along with Claude Code sessions run only by an entrypoint in `CCREEL_HIDE_ENTRYPOINTS`. An extension that moves a Pi session to a worktree can record it as a custom entry `workdir` with the path in `data.dir`; the Issue number is read from there.

The config dir is `--config-dir`, else `CLAUDE_CONFIG_DIR`, else `~/.claude`.
Subcommands other than `push` and `pull` also search the config dirs in `CCREEL_CONFIG_DIRS` (colon-separated).

When `CCREEL_HUB` is a local directory (the server hosting the hub), `list`, `find`, `search`, `show` and `outline` also read `<hub>/<config dir name>/projects`.
Local config dirs come first, and a conversation present in both uses the local one. `pick` and `resume` do not read the hub.

`find` scores by adding an Issue number match (100), a title match (30 per word), body hits (per word, up to 20 by the log of the number of prompts and responses containing the word),
all words matching (15), the same repo as where find was called (10) and recency (up to 5). If first is at least 1.5x second and at least 20 points ahead,
it is `decided`. Numbers also match digits in tool output, so there can be hundreds of candidates. Reading all is slow, so rank provisionally by rg hits and read only the top 40.
Narrowing by `@repo` and excluding the current session happen before cutting to 40. The body score is recounted while reading, from prompt and response text only.

A **turn** is the unit of one prompt from a person and the responses up to the next prompt. `show --turns` and the `turn` of `search` refer to turn numbers.
`show` and `search` do not print tool input/output by default (`--tools` prints it). When stopped by a limit, say so on stderr and do not mix it into the JSON Lines on stdout.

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

Guarantees cover the `ccreel` CLI's subcommands and output, the shape of the data placed on the hub, the behavior of push and pull, and the `find` ranking the bundled skill relies on. Each is written as `// Guarantee: <one English sentence>` right before the test that holds it. The look of the fzf screen, operations checked by hand, and internals (such as the provisional-ranking hit count staying the same where rg is absent) are not guarantees.

- Before adding, changing or removing a guarantee, put the English sentence and its Japanese translation in the issue's 保証 section and get the user's approval
- After editing the comments, regenerate `docs/guarantees.md` with `python3 .claude/scripts/guarantees.py list --write`. Do not edit it by hand
- Before committing, run `gh issue view <N> --json body --jq .body | python3 .claude/scripts/guarantees.py changed --approved` and ask the user about every guarantee it reports, because none of them was approved. If you touched a test without changing its promise, list the guarantee with the reason under `- 触れただけの保証:` in the issue's 保証 section. Without an issue, run `changed` alone

## No real values

The hub destination, device names and the list of config dirs are passed in from a config file or environment variables.
Do not write host names, IPs or user names in code, fixtures or documents.
