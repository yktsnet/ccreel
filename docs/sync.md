# Sync

How sessions are carried to other machines through the hub. The figure is in the section on using several machines in the [README](../README.md).

## How the hub stores them

The hub stores them as `<hub>/<config dir name>/projects/<project name>/<uuid>.jsonl`.
The home directory at the start of the project name and of `"cwd"` in the jsonl is replaced with `~` (`-home-alice-src-app` → `~-src-app`). The same session becomes the same byte sequence whichever machine pushes it, and pushing again what was pulled is judged by rsync as no difference.

Only the session's own jsonl is carried; the attachments under `<uuid>/` (subagent records, saved tool output) are not.

## push

The mirror is a local copy in the same form as the hub, placed by default in `$XDG_CACHE_HOME/ccreel/<config dir name>`.
push compares the config dir with the mirror. If no session changed and the previous send also completed, it ends in a few milliseconds without connecting to the hub. Changes that could not be sent are kept in `.push-pending` of the mirror and sent again on the next push.

It is meant to be called every minute, so register it with cron, a systemd timer, launchd or the like. A timer does not see the shell's environment variables, so pass the hub destination along with it.

```cron
* * * * * CCREEL_HUB=<hub-host>:ccreel-hub ccreel push
```

push sends one config dir at a time. If there are several config dirs, call it for each with `--config-dir`.

## pull

pull gets the hub's list with modification times and rsyncs only what is newer than the mirror. If there is nothing newer, it ends with a single ssh.
`ccreel` (pick) pulls for each config dir listed in `CCREEL_CONFIG_DIRS` and then opens fzf. Even if pull fails, it shows the list with the local sessions.

To avoid the wait on opening, also call pull on the same timer as push, and open with `ccreel --no-pull`. The latest from other machines arrives later by up to the timer interval.

```cron
* * * * * CCREEL_HUB=<hub-host>:ccreel-hub ccreel push; CCREEL_HUB=<hub-host>:ccreel-hub ccreel pull
```

## The ssh connection

ssh does not use the multiplexing (`ControlMaster`) of `~/.ssh/config` and reconnects every time. `ConnectTimeout` applies only to new connections, so going through a hung multiplexed connection would keep pull from ever returning.
If responses stop after connecting, ssh's `ServerAliveInterval` and rsync's `--timeout` cut it off. Something that takes time but is progressing, such as a large first transfer, is not cut off.

## Retention period

- pull takes only sessions updated on the hub within the last 30 days (matched to the retention period of Claude Code). Taking everything would bring back locally deleted sessions on every pull
- Sessions more than 40 days past their last update are deleted from the hub and the mirror. This happens once a day, and the time of the last deletion is kept in `.last-prune` of the mirror

Both can be changed with `--pull-days` and `--keep-days`.

## Exclusion

push and pull exclude each other with `.lock` of the mirror, and stop without waiting when they overlap. Opening `ccreel` during a large first push does not make you wait.

## Reading on the server that hosts the hub

When `CCREEL_HUB` is a local directory, `list`, `find`, `search`, `show` and `outline` also read `<hub>/<config dir name>/projects` for each config dir.
The server that hosts the hub does not pull, so the conversations of other machines are only on the hub. This lets Claude Code, connected to from a phone with Remote Control, look up the conversations of all machines.

- When reading, the `~` at the start of `"cwd"` is restored to the local home. The hub's files are not rewritten
- For conversations that are both in the local config dir and on the hub, the local one is used
- `pick` and `resume` do not read the hub. resume starts claude in the config dir that has the session, so conversations that are only on the hub cannot be opened
- A hub over ssh (`host:path`) is not read. That machine reads the local copy it pulled

## The directory to resume in

resume moves to the recorded cwd and then starts claude. When the cwd does not exist locally (such as a worktree of another machine), it opens in the nearest ancestor directory that exists locally. The content of the jsonl is not rewritten.
