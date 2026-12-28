# Usage

## Commands

| Command | What it does |
|---|---|
| `pick [words]` | Pulls, lets you choose with fzf, and resumes. Same as `ccreel` without arguments |
| `resume <id>` | Moves to the recorded cwd and resumes |
| `list` | Lists sessions, newest first |
| `find <words>` | Ranks sessions by `#number`, `@repo`, and words, and reports whether one is decided |
| `outline <id>` | Table of contents, one line per turn |
| `show <id>` | Text of the turns |
| `search <word>` | Places where the word appears, with surrounding context |
| `preview <id>` | Markdown shown in the right pane of the picker |
| `push` / `pull` | Carry sessions to and from the hub |

For `<id>`, the first few characters of the UUID are enough. Arguments written after `--` in `pick` and `resume` are passed as is to the agent that opens the session (`claude`, `pi`, or `agy`) (`ccreel resume 1c0e662e -- --permission-mode auto`).
The flags of each command are shown with `ccreel <command> -h`.

## The fzf screen

| Key or input | What it does |
|---|---|
| Enter | Moves to the recorded cwd of the selected session and resumes it |
| Tab | Selects several. The first opens in the current pane, and the rest in new tmux windows (outside tmux, only the first) |
| `@app` `#417` | Narrows by repo or Issue number |
| `*3h` `*1d` | Narrows by time since the update. Times within 24 hours appear as `*now`, `*12m`, or `*3h`; older ones as the number of 24-hour days, from `*1d` (24–48 hours ago) to `*9d`; and 10 days or more as `2w` |
| Ctrl-/ | Toggles the preview |

The list does not show sessions run with `claude -p` or sessions with a single prompt (`--all` shows the latter).

## JSON output

With `--json`, commands output JSON Lines. Skills and other tools depend on the field names, so if you change them, update the bundled skill too.

| Command | Fields |
|---|---|
| `find` | `decided`, `candidates[]` (`id`, `config_dir`, `repo`, `issue`, `title`, `updated`, `score`, `reasons`, etc.) |
| `list` | `id`, `repo`, `cwd`, `branch`, `issue`, `title`, `first_prompt`, `prompts`, `started`, `updated` |
| `outline` | `turn`, `time`, `prompt`, `reply`, `tools` |
| `show` | `turn`, `time`, `prompt`, `messages[]` (`kind` is `text`, `tool_use` or `tool_result`) |
| `search` | `id`, `repo`, `title`, `updated`, `turn`, `kind`, `snippet` |

A **turn** is one prompt from a person plus the responses up to the next prompt.

`show` caps each message at 2000 characters (`--max-chars`) and the whole output at 40000 characters (`--max-total`). By default, `show` and `search` leave out tool input and output (`--tools` includes them).
When output stops at a limit, the notice goes to stderr, not into the JSON Lines on stdout.

## Environment variables

| Variable | Meaning |
|---|---|
| `CCREEL_HUB` | rsync destination of the hub. `host:path` is over ssh, anything else is a local directory. Can also be passed with `--hub`. If it is a local directory, `list`, `find`, `search`, `show`, and `outline` read the hub too |
| `CCREEL_CONFIG_DIRS` | Config dirs handled together (colon-separated). Subcommands other than `push` and `pull` search all of them. Pi's data directory (`~/.pi/agent`) can be listed too, and its conversations are resumed with `pi` |
| `CLAUDE_CONFIG_DIR` | Default config dir. `~/.claude` if not set. `--config-dir` takes precedence |
| `CCREEL_FZF_OPTS` | Extra arguments for fzf |
| `CCREEL_CLAUDE` | Command started instead of `claude` |
| `CCREEL_PI` | Command started instead of `pi` |
| `CCREEL_META_CACHE` | File in which `list` and `pick` keep the assembled list. Default `$XDG_CACHE_HOME/ccreel/meta.json`. `off` disables it |
| `XDG_CACHE_HOME` | Base directory for the mirror and the list cache |

On resume, claude is started with `CLAUDE_CONFIG_DIR` set to the config dir that has the session.
With `--keep-config-dir`, `pick` and `resume` start it with `--config-dir` (or `CLAUDE_CONFIG_DIR` if not given). If the session is in another config dir, they first copy it into the same project. Use this to continue a conversation started in another config dir with the account of the current config dir.

## push / pull flags

| Flag | Default | Meaning |
|---|---|---|
| `--pull-days` | 30 | Pulls only sessions updated on the hub within this many days |
| `--keep-days` | 40 | Deletes sessions last updated more than this many days ago from the hub and the mirror (once a day) |
| `--mirror` | `$XDG_CACHE_HOME/ccreel/<config dir name>` | Location of the local copy in the same form as the hub |
| `--force` (push) | | Sends even if nothing changed |
| `--no-pull` (pick) | | Opens without fetching from the hub |
