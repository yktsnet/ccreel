# Conventions

- Depend only on the standard library. Call fzf, rsync and rg as external commands; do not replace them with Go libraries
- The jsonl format is not published, so do not fail on an unknown `type` or missing fields.
  Skip unreadable lines and build from what could be read
- Dispatch on line content before decoding. Lines such as raw API data reach several MB, and decoding every line makes the list slow
- Subcommands such as `list` have two output forms: a table for people and `--json` (JSON Lines).
  Treat JSON field names as public surface; when changing them, fix the skill and README too
- Keep what counts as a prompt typed by a person aligned with `promptText` in `internal/session`. `isMeta`, `isSidechain`, `tool_result`, command output and the text indicating interruption (`[Request interrupted by user]`) are not counted. Prompts with an image and prompts starting with a paste (`<pasted_content>`) are counted
- Write comments in English, WHY only. Write runtime messages (errors, help) in English
