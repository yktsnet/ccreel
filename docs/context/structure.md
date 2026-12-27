# Structure

```
cmd/ccreel/main.go          subcommand dispatch and output (table / JSON Lines). Limits and truncation notices are done here too
internal/session/           jsonl reading
  session.go                  Discover (finds sessions), Find (looks up by leading UUID), Scan (builds one list row), ScanAll
  agy.go, pi.go               the same reading for Antigravity CLI and Pi sessions. Antigravity ones are local only and never go to the hub
  cache.go                    ScanAllCached (does not read jsonl with unchanged size and mtime; uses the kept result)
  transcript.go               ReadTurns (splits a session into turns)
  search.go                   Candidates (narrows candidates with rg), Search (reads newest first and returns matched places)
internal/pathmap/           converts the leading home of project names and jsonl "cwd" between the device form and the `~` form
internal/finder/            finds sessions from a query and ranks them (used by find, and by pick when given a query)
internal/hubsync/           push, pull and deletion of old sessions on the hub
  hub.go                      rsync to the hub (host:path or a local directory), and the sh scripts run on the hub side
  hubsync.go                  Push, Pull. Carries only the session's main jsonl. Keeps a copy in the hub's form (mirror) between local and hub
internal/picker/            chooses with fzf (Pick), shows a list row and time since update (Line, Ago), decides the directory to move to before resume (ResumeDir), clears the screen and execs claude (Resume), opens claude in a new tmux window (OpenWindow)
skills/ccreel/SKILL.md      the skill users install into Claude Code. Says which subcommand to call in which situation (body in English)
testdata/projects/          fixtures made from fictional sessions. Includes attachments (subagents/) and a session with no prompts
docs/demo/                  the README GIF (recorded with demo.tape). gensessions writes fictional sessions, and docs/demo/claude is started instead of claude
.github/workflows/ci.yml    go vet and go test
flake.nix                   the Nix package. Appends fzf, rg, rsync and ssh to PATH, and puts the skill in share/ccreel/skills/
```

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

A config dir can also be a Pi data directory (`~/.pi/agent`). The picker marks each row with a two-letter abbreviation of the model that answered (`cl:`, `ag:`); `list` shows Pi sessions as `[pi:<model>]`, where the model is the one that answered first and does not change when the model is switched later. They reopen with `pi --session <path>`. Extensions that run another agent under Pi leave a copy in that agent's history; `DropCopies` hides those from `list`, `pick`, `find` and `search`, along with Claude Code sessions run only by an entrypoint in `CCREEL_HIDE_ENTRYPOINTS`. An extension that moves a Pi session to a worktree can record it as a custom entry `workdir` with the path in `data.dir`; the Issue number is read from there.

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
