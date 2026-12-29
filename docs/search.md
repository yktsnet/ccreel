# Search

`ccreel find` and `ccreel pick <words>` score sessions and decide whether one of them is clearly the match.

```mermaid
flowchart TD
  human(["👤 ccreel pick words"])
  claude(["🤖 skill"])
  find{{"🔍 ccreel find<br/>score and rank"}}
  human ==> find
  claude --> find
  find ==> resume(["▶️ choose with fzf and resume"])
  find --> dec{"❓ settled on one?"}
  subgraph S["skill (Claude Code)"]
    read(["📖 read and answer from there"])
    ask(["💬 show candidates and ask"])
    retry(["🔁 change the words and search once more"])
  end
  dec -->|"settled on one"| read
  dec -->|"not settled"| ask
  dec -->|"no candidates"| retry
```

## How words are read

| Form | How it is read |
|---|---|
| `@app` | Names a repo. Narrows to the sessions of that repo. Applied before cutting the sessions to read down to 40 |
| `#417`, `417` | Issue number. Checked against the number in the branch name or worktree name. Also searched as a word in the body |
| Anything else | A word searched in the title and body |

Issue numbers are also searched as words in the body because a conversation on main about "PR #951" has no number in its branch name.

## Scores

| Match | Score |
|---|---|
| Issue number matches the branch or worktree name | 100 |
| Word in the title | 30 per word |
| Word in the body | Up to 20 per word, scaled by the logarithm of the number of prompts and responses that contain it |
| All words matched | 15 |
| Same repo as the one you call from | 10 |
| Recency | Up to 5 |

Each candidate carries the reasons it matched (`issue #417`, `title:締め`, `body:締め×12`, `all terms`, `same repo`). The number in `body` is the number of prompts and responses that contain the word. When Claude Code shows you the candidates and asks, it can use these reasons as they are to explain why each one is listed.

Body matches count only the text of prompts and responses. Tool calls and output, and the injected CLAUDE.md, are not counted. Counting them would bring up sessions that merely read a file, or that once searched for that word with `ccreel find`.

Numbers also match digits in tool output, so there can be hundreds of candidates. Reading them all is slow, so ccreel ranks them provisionally by counting matching lines in the raw jsonl with rg, then reads and scores only the top 40. Ties in the provisional rank are ordered newest first.

## When a result is decided

`find` returns `decided: true` when the top candidate scores at least 1.5 times as much as the second and is at least 20 points ahead. With only one candidate, the second counts as 0 points, so the result is decided only if that candidate reaches 20 points.

The decision depends on the score difference, not on a time limit such as "ask if there is no answer within a few seconds", so the same request on the same history returns the same candidates and the same decision.
If `decided: true`, the bundled skill reads the top candidate with `outline` → `show`. If `false`, it shows the top 3 or 4 and asks you. If there are no candidates, it changes the words and searches just once more.

## Sessions left out

- The calling agent's own session (`CLAUDE_CODE_SESSION_ID` for Claude Code, `PI_SESSION_ID` for Pi). The conversation you are in now is never returned as "the previous session"
- Sessions run with `claude -p` (`entrypoint` in the jsonl is `sdk-cli`)

The lists (`list`, `pick`) leave out sessions with a single prompt, but `find` and `search`, which search by words, include them.
