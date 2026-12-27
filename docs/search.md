# Search

`ccreel find`, and `ccreel pick <words>` when given words, score sessions and judge whether the result could be settled on one.

```mermaid
flowchart TD
  human(["👤 ccreel pick words"])
  claude(["🤖 skill"])
  find{{"🔍 ccreel find<br/>score and rank"}}
  human ==> find
  claude --> find
  find ==> resume(["▶️ choose with fzf and resume"])
  find --> dec{"❓ settled on one?"}
  subgraph S["skill（Claude Code）"]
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
| `@app` | Names a repo. Narrows to the sessions of that repo. Applied before the sessions to read are cut to 40 |
| `#417`, `417` | Issue number. Checked against the number in the branch name or worktree name. Also searched as a word in the body |
| Anything else | A word searched in the title and body |

Issue numbers are also searched as words in the body because a conversation about "PR #951" held on main has no number in its branch.

## Scores

| Match | Score |
|---|---|
| Issue number matches the branch or worktree name | 100 |
| Word in the title | 30 per word |
| Word in the body | Up to 20 per word, on the logarithm of the number of messages and responses that contain it |
| All words matched | 15 |
| Same repo as where it was called | 10 |
| Recency | Up to 5 |

Each candidate carries the reasons it matched (`issue #417`, `title:締め`, `body:締め×12`, `all terms`, `same repo`). The number in `body` is the number of messages and responses that contain the word. When Claude Code shows candidates to the user and asks, it can show as is why each one is a candidate.

The body counts only the text of the person's messages and the responses. Tool calls and output, and the injected CLAUDE.md, are not counted. Counting them would bring up sessions that merely read a file, or that once searched for that word with `ccreel find`.

Numbers also match digits in tool output, and there can be hundreds of candidates. Reading them all is slow, so rg counts the matching lines in the raw jsonl to give a provisional rank, and only the top 40 are read and scored. Ties in the provisional rank are ordered newest first.

## Judging whether it is settled

`decided: true` is returned when the first scores at least 1.5 times the second and is at least 20 points ahead. When there is only one candidate, the second is regarded as 0 points, so it is not settled unless it reaches 20 points.

Whether it is settled is judged by the score difference, not by time as in "ask if there is no answer within a few seconds", so the same request on the same history returns the same candidates and the same judgment.
The bundled skill reads the first with `outline` → `show` if `decided: true`; if `false`, it shows the top 3 or 4 and asks the user; and if there are no candidates, it changes the words and searches just once more.

## Sessions left out

- The session of the calling Claude Code itself (`CLAUDE_CODE_SESSION_ID`). The conversation you are in now is never returned as "the previous session"
- Sessions run with `claude -p` (`entrypoint` in the jsonl is `sdk-cli`)

Sessions with only one message are left out of the lists (`list`, `pick`), but `find` and `search`, which search by words, do search them.
