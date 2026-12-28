[🇬🇧 English](README.md) | [🇯🇵 日本語](README.ja.md)

# ccreel

[![CI](https://github.com/yktsnet/ccreel/actions/workflows/ci.yml/badge.svg)](https://github.com/yktsnet/ccreel/actions/workflows/ci.yml)

A CLI that lists your past Claude Code conversations from every repo in one place and resumes the one you pick with Enter.
Claude Code can search them too, in a single call, and reads the match right away when one clearly stands out.
Add a hub, a store reachable over ssh, and conversations from your other machines join the same list.

![demo: narrow conversations across all repos with @app #417, then press Enter to resume](docs/demo/demo.gif)

## Why

In the Claude Code CLI, `/resume` shows only conversations from the current directory by default (Ctrl+A switches to all repos). Each entry takes two lines, so only a dozen or so fit on a screen, and you see the content only after switching to the preview.

[claude-history](https://github.com/raine/claude-history) is a tool for searching and reading conversations across all repos. Picking one first opens a viewer, and resuming is one of its features. Its skill for Claude Code returns a relevance ranking and leaves the choice of what to read to Claude Code.

ccreel is a tool for resuming. It lists conversations from all repos one per line, and Enter moves to the directory you last worked in and resumes there. When Claude Code searches, the issue number in the branch name is the strongest signal, and ccreel also reports whether a single conversation stands out.

| | `/resume` | claude-history | ccreel |
|---|---|---|---|
| Main purpose | Resume | Find and read conversations | Find and resume conversations |
| Callable from a skill | No | Yes | Yes |
| Supported agents | Claude Code | Claude Code, Codex, Pi, OMP | Claude Code, Pi, Antigravity CLI |
| Lists conversations across machines | No | No | Yes (with a hub) |

## Pick from the list and resume

Type `ccreel` and sessions from every repo and every config dir are listed one per line, newest first. fzf opens full screen, and the right pane shows the conversation under the cursor.
What you type narrows the list as you go. Narrow by repo with `@app`, by issue number with `#417`, or by time since the last update with `*3h` or `*1d`, and combine them freely. Conversations that ran in a worktree are grouped under the original repo.
Enter changes to the directory the conversation last worked in and resumes it. If you select several with Tab, the second and later ones open in new tmux windows.

Add the data directories of Pi and Antigravity CLI to `CCREEL_CONFIG_DIRS`, and their conversations join the same list and resume in `pi` and `agy`.

```sh
export CCREEL_CONFIG_DIRS=~/.claude:~/.pi/agent:~/.gemini/antigravity-cli
```

The mark at the start of each row, such as `cl:` (Claude) or `ag:` (Antigravity), abbreviates the model that answered; type it to narrow the list. For Pi conversations it is the model that answered first, and other models show the first two letters of their name, such as `qw:`.

Extensions that run Claude Code from Pi or another tool can leave a copy of the conversation in Claude Code's history. List the `entrypoint` recorded in those copies in `CCREEL_HIDE_ENTRYPOINTS`, separated by commas, and they drop out of the list and searches.

## Let Claude Code find it

With the bundled skill, Claude Code calls `ccreel find` once. ccreel scores the candidates, and when the top one is far enough ahead of the second, it returns `decided: true`, meaning that one is the answer.
Claude Code reads that one. Otherwise it shows you the candidates and asks before reading.

```
> I want to continue #417

⏺ ccreel find 417 --json
  → decided: true  1c0e662e  @app #417 "Lock invoices after month close"  issue #417 · body:417×6
⏺ ccreel outline 1c0e662e --json → ccreel show 1c0e662e --last 3 --json
  (reads the last three turns and picks up from there)
```

`ccreel pick <words>`, which you type yourself, uses the same ranking as `find`. [docs/search.md](docs/search.md) explains how candidates are scored and when a result counts as decided.

## On several machines

On its own, `claude --resume` on a Linux machine does not show a conversation started on macOS.
With ccreel, each machine pushes to the hub and pulls when you open `ccreel`. Pulled conversations show up in the same list and search as local ones. The hub can be anything you can reach with ssh and rsync, and it doesn't need ccreel installed.
Put the hub on an always-on Linux server and run Claude Code there with Remote Control, and the Claude app on your phone can search conversations from every machine, even when the machine that wrote them is off.

```mermaid
flowchart TD
  subgraph A["Machine A (macOS)"]
    ca(["🤖 claude"])
  end
  subgraph S["Hub server (VPS, etc.)"]
    hub[("🗄️ hub")]
    rc(["🤖 claude (Remote Control)"])
  end
  subgraph B["Machine B (Linux)"]
    fb{{"🔍 ccreel (fzf)"}} ==> rb(["▶️ claude --resume"])
  end
  phone(["📱 Claude app"])
  ca -.->|push| hub -.->|pull| fb
  phone -.-> rc -->|find| hub
```

[docs/sync.md](docs/sync.md) explains how a session stays the same session across machines with different home paths.

## Quick Start

### On one machine

You need `claude`, `fzf`, and `rg` (installing with Nix brings `fzf` and `rg` along, but not `claude`).

```sh
nix profile install github:yktsnet/ccreel
# or
go install github.com/yktsnet/ccreel/cmd/ccreel@latest    # Go 1.24 or later
```

To use it from Claude Code, install the bundled skill (with Nix, it is at `share/ccreel/skills/ccreel`).

```sh
cp -r skills/ccreel ~/.claude/skills/
```

Then type `ccreel`.

### On several machines

Each machine also needs `rsync` and `ssh`. The hub needs only ssh key login and `rsync`, `sh`, `find`, and `stat`.
On each machine, set the hub and call push every minute. If nothing has changed, push exits without connecting to the hub.

```sh
export CCREEL_HUB=<hub-host>:ccreel-hub     # an ssh destination; a local directory also works
ccreel push                                 # the first run sends all local history
ccreel push --config-dir ~/.pi/agent        # to send Pi conversations too
```

```cron
* * * * * CCREEL_HUB=<hub-host>:ccreel-hub ccreel push
```

To reach the hub server from your phone, install ccreel and the skill there too, point it at the hub's local directory, and run only push every minute.
The server does not pull. Instead, read-only commands such as `find`, `search`, and `show` read the hub directly ([docs/sync.md](docs/sync.md#reading-on-the-server-that-hosts-the-hub)).

```sh
export CCREEL_HUB=$HOME/ccreel-hub          # the hub itself, so a local directory
claude --remote-control                     # connect from the Claude app on your phone
```

```cron
* * * * * CCREEL_HUB=$HOME/ccreel-hub ccreel push
```

## Usage

```sh
ccreel                          # pull, then open fzf (= ccreel pick)
ccreel pick month-close         # list only sessions matching the words, ranked like find
ccreel resume 1c0e662e          # look up by ID prefix and resume

ccreel find 417 @app --json     # ranked candidates and whether one was decided
ccreel list --since 1d --json   # work from the last 24 hours
ccreel outline 1c0e662e --json  # table of contents, one line per turn
ccreel show 1c0e662e --last 3 --json
ccreel search "month-close" --json
```

fzf keys, JSON fields, environment variables, and flags are in [docs/usage.md](docs/usage.md).

Other tools can work with sessions by reading `list --json` and `show --json`. For example, [codeview](https://github.com/yktsnet/codeview#extensions) ships an example extension that turns the session list and each session into pages on the same site as your code and issues.

## Design Decisions

- **The CLI uses the score margin to decide whether one conversation is the answer**: Claude Code does not make that call, and the same request on the same history returns the same candidates and the same decision
- **No index DB; rg narrows candidates before reading**: `find` takes under a second on about 1.4 GB of local history
- **The hub only stores; listing, search, and resume run on the local copy**: search is fast and works offline, and Claude Code can call it as often as it likes without reaching the hub

Other decisions and the reasons behind the tech choices are in [docs/design-decisions.md](docs/design-decisions.md).

## Scope

Used on macOS and Linux (including WSL), with two machines and two config dirs. The Linux server holding the hub doubles as the entry point from a phone.

On one machine:

- The list leaves out sessions run with `claude -p` and sessions with a single prompt (`--all` shows the single-prompt ones)
- The `#number` in the list comes from a number you put in the branch or worktree name
- No MCP server, no index DB, and no LLM-generated titles

On several machines:

- If two machines write the same session at once, the hub keeps the newer one
- Only the last 30 days are pulled locally; older sessions live only on the hub
- Sessions only on the hub can be read on the server holding the hub, but not resumed
- Attachments (subagent transcripts, offloaded tool output) are not carried
- Antigravity CLI conversations are not sent to the hub and appear only on the machine that holds them

Behavior backed by tests is in [docs/guarantees.md](docs/guarantees.md). Behavior not listed there may change without notice.

## License

[MIT](LICENSE)
