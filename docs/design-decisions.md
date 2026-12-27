# Design Decisions

The design decisions made while building ccreel, and the reasons for choosing its technologies. Design Decisions in the README takes the main points from here.

## Tech Stack

| Layer | Technology | Reason |
|---|---|---|
| Core | Go (standard library only) | A single binary runs on both macOS and Linux and avoids the differences between GNU and BSD commands |
| Picker | fzf | Offers preview, multi-select and filtering. Called as an external command |
| Full-text search | ripgrep | Narrows the candidate files with `rg` before reading them. Without an index DB, `find` takes under 1 second on the local history (about 1.4GB) |
| Sync | rsync + ssh | Nothing needs to be installed on the hub. Can send only the differences |
| Distribution | Nix flake | Adds the external commands to the end of PATH, so it works even with the minimal PATH of a timer |

## J1. Sync sessions per file with rsync `--update`

- **Options**: rsync `--update` per file (chosen) / sync that merges differences or keeps an index (rejected)
- **Deciding factor**: a session's jsonl is only ever appended to, and each one is written on only one machine.
  Keeping the newer one is enough, and no conflicts occur. `--delete` is not used on the hub side
- **When to reconsider**: when writing the same session on 2 machines (resuming the same UUID on both) becomes routine.
  At that point, use the mirror as the last-sent state, and report sessions that changed from the mirror both locally and on the hub without overwriting either

## J2. Make an always-on VPS the storage for sessions (the hub), and list, search and resume from a local copy

- **Options**: make the VPS storage only, with each machine pushing and pulling and keeping a local copy (chosen) / keep the existing rsync between machines (rejected) / run ccreel on the VPS and ask it for lists and searches (rejected) / always-on sync with an existing product such as Syncthing (rejected)
- **Deciding factor**: between machines, history goes missing when the other one is asleep. `claude --resume` cannot open a session without the jsonl on the local machine.
  With a local copy, search is fast and works offline, and Claude can call it from the skill many times without going to the VPS.
  Nothing is installed on the VPS; ssh and rsync are enough. Sync with an existing product was not adopted because push and pull were already built and working.
  pull is limited to the last 30 days (the retention period of Claude Code). Pulling everything would bring back locally deleted sessions on every pull.
  The hub deletes at 40 days, longer than the local retention period.
  pick pulls before opening. A machine that also runs pull on a timer opens with `--no-pull` and does not wait for the hub.
- **When to reconsider**: when the delay or the wait for pull starts to bother (move to sync with an existing product), when looking for sessions older than 30 days becomes more common, or when the retention period of Claude Code (`cleanupPeriodDays`) is changed

## J3. Carry only the session's own jsonl

- **Options**: carry only the session's own jsonl (chosen) / carry the attachments too (rejected) / strip lines not needed for resume from the jsonl before carrying (rejected)
- **Deciding factor**: resume needs only the session's own jsonl, which also contains the subagent calls and their final reports.
  The attachments take up about as much space as the sessions themselves (about 660MB in one local config dir).
  Stripping lines means rewriting Claude Code's files. That saves only about 15%, which is not worth the effort of verifying that stripped files can be opened
- **When to reconsider**: when rereading the exchanges inside a subagent on another machine becomes more common, or when resume starts to read the attachments

## J4. push compares with a local mirror and connects to the hub only when something changed

- **Options**: keep a local copy in the same form as the hub (mirror), compare modification times and send only when something changed; called every minute by a timer (chosen) / connect to the hub every time and leave the diff to rsync (rejected) / push from Claude Code's `Stop` hook (rejected)
- **Deciding factor**: connecting to the hub every time makes 3 ssh connections per push even when nothing changed (creating the directory, rsync, deleting old ones).
  Comparing locally, a run with no changes ends in a few milliseconds without connecting to the hub. That is why the interval can be shortened to 1 minute.
  The delay that matters is the time from finishing work on one machine to opening it on the other; at every 5 minutes, the last few exchanges were sometimes missing from the list.
  Changes that could not be sent are kept in `.push-pending` and sent next time, and old ones are deleted once a day. A hook is not added, because it would make two mechanisms alongside the timer
- **When to reconsider**: when updates made within the last minute before closing a machine failing to arrive becomes a problem (add the `Stop` hook)

## J5. Show all config dirs in one list, and resume in the config dir that has the session

- **Options**: show the sessions of all config dirs in one list without marks (chosen) / choose one config dir from where it was started and show only that part (rejected) / show one list with a mark of which config dir each belongs to (rejected)
- **Deciding factor**: whichever config dir it is opened in, it is still the continuation of the original conversation. resume opens with `CLAUDE_CONFIG_DIR` set to the config dir that has the session.
  `@repo` is enough to tell repos apart, and only a few repos had sessions in both config dirs. A mark takes up line width in a narrow pane
- **When to reconsider**: when conversations of the same repo are heavily mixed across config dirs, and it becomes necessary to know before choosing which config dir (logged-in account) it will open in
- **Exception**: sometimes you want to continue a conversation started in another config dir in the current config dir (logged-in account). Only with `--keep-config-dir`, the session is copied to `--config-dir` and opened there. The copied conversation is in 2 config dirs, and looking it up by ID uses the more recently updated one

## J6. The server that hosts the hub does not pull; read-only commands read the hub directly

- **Options**: if `CCREEL_HUB` is a local directory, read-only commands read the hub too (chosen) / pull on the server as well (rejected) / add the hub to `CCREEL_CONFIG_DIRS` (rejected)
- **Deciding factor**: the server that hosts the hub also serves as the entry point connected to from a phone with Remote Control. If it pulled, conversations from other machines would be mixed into the entry point's `/resume` list.
  If the hub were just added as a config dir, the server's own conversations would match both locally and on the hub, `show` would fail, and the list would show two lines each. Also, with a cwd in the `~` form, the repo of a conversation started in the home directory cannot be determined.
  Preferring the local one when reading and restoring the `~` of cwd leaves the hub's files untouched. The hub keeps 40 days, so conversations older than 30 days can be looked up too
- **When to reconsider**: when you want to resume conversations of other machines from the entry point

---

## Decisions on hold

Not settled yet.

- Whether to narrow full-text search with `rg -l` or keep an index DB: provisionally `rg -l`. It is fast enough for the local history (about 1.4GB in total)
- Whether to write only the appended part with rsync `--append-verify`, for hubs on something like an SD card: at present the hub rewrites the whole file on every push, so a large session in progress causes many writes
- Whether the "repo" shown on each line of the list is taken from the end of cwd or from the git root: at present it is taken from the end of cwd, and a worktree gets the name of its original repo
