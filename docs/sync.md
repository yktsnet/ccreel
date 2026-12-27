# Sync

This page explains how ccreel carries sessions to other machines through the hub. For a diagram, see "On several machines" in the [README](../README.md).

## How the hub stores them

The hub stores them as `<hub>/<config dir name>/projects/<project name>/<uuid>.jsonl`.
The home directory at the start of the project name and of `"cwd"` in the jsonl is replaced with `~` (`-home-alice-src-app` → `~-src-app`). A session ends up as the same bytes whichever machine pushes it, so when you push a pulled session again, rsync sees no difference.

Only the session's own jsonl is carried; the attachments under `<uuid>/` (subagent records, offloaded tool output) are not.

## push

The mirror is a local copy in the same form as the hub, placed by default in `$XDG_CACHE_HOME/ccreel/<config dir name>`.
push compares the config dir with the mirror. If no session has changed and the previous send completed, push exits in a few milliseconds without connecting to the hub. Changes that could not be sent are kept in `.push-pending` of the mirror and sent again on the next push.

push is meant to run every minute, so schedule it with cron, a systemd timer, launchd, or a similar tool. A timer does not see the shell's environment variables, so pass the hub destination along with it.

```cron
* * * * * CCREEL_HUB=<hub-host>:ccreel-hub ccreel push
```

push sends one config dir at a time. If there are several config dirs, call it for each with `--config-dir`.

## pull

pull fetches the hub's file list with modification times and rsyncs only what is newer than the mirror. If there is nothing newer, it finishes after a single ssh.
`ccreel` (pick) pulls for each config dir listed in `CCREEL_CONFIG_DIRS` and then opens fzf. If pull fails, it still lists the local sessions.

To open without waiting, also call pull on the same timer as push, and open with `ccreel --no-pull`. Updates from other machines then arrive up to one timer interval late.

```cron
* * * * * CCREEL_HUB=<hub-host>:ccreel-hub ccreel push; CCREEL_HUB=<hub-host>:ccreel-hub ccreel pull
```

## The ssh connection

ccreel ignores the multiplexing (`ControlMaster`) set in `~/.ssh/config` and opens a new ssh connection every time. `ConnectTimeout` applies only to new connections, so a pull that went through a hung multiplexed connection would never return.
If the hub stops responding after the connection is made, ssh's `ServerAliveInterval` and rsync's `--timeout` drop it. A slow transfer that is still making progress, such as a large first push, is not cut off.

## Retention period

- pull takes only sessions updated on the hub within the last 30 days (to match Claude Code's retention period). Taking everything would bring back locally deleted sessions on every pull
- Sessions more than 40 days past their last update are deleted from the hub and the mirror. This happens once a day, and the time of the last deletion is kept in `.last-prune` of the mirror

Both can be changed with `--pull-days` and `--keep-days`.

## Locking

push and pull lock each other out with the mirror's `.lock`. If they overlap, the later one stops without waiting, so opening `ccreel` during a large first push doesn't make you wait.

## Reading on the server that hosts the hub

When `CCREEL_HUB` is a local directory, `list`, `find`, `search`, `show` and `outline` also read `<hub>/<config dir name>/projects` for each config dir.
The server that hosts the hub does not pull, so the conversations of other machines are only on the hub. This lets Claude Code running there, which you reach from your phone with Remote Control, look up conversations from all machines.

- When reading, the `~` at the start of `"cwd"` is restored to the local home. The hub's files are not rewritten
- If a conversation is both in the local config dir and on the hub, the local copy is used
- `pick` and `resume` do not read the hub. resume starts claude in the config dir that has the session, so conversations that are only on the hub cannot be opened
- A hub over ssh (`host:path`) is not read. That machine reads the local copy it pulled

## The directory to resume in

resume moves to the recorded cwd and then starts claude. When the cwd does not exist locally (such as a worktree on another machine), it opens in the nearest ancestor directory that exists locally. The content of the jsonl is not rewritten.
