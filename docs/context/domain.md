# Domain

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
