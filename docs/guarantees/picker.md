# picker

## `Line`

| 保証 | 対応テスト |
|---|---|
| `Line` はfzf の1行を「UUID・タイトル・`@リポ #番号`・更新からの経過」のタブ区切りで作る | `TestLine` |
| `Line` はタイトルより後ろの列を薄い色で出す | `TestLine` |
| `Line` はタイトルが無ければ、最初の発言を1行にしてタイトルの代わりに使う | `TestLine` |

## `Ago`

| 保証 | 対応テスト |
|---|---|
| `Ago` は24時間以内を経過時間で返す。1分未満は `*now`、60分未満は分（`*12m`）、それ以上は時間（`*23h`） | `TestAgo` |
| `Ago` は日付をまたいでも、24時間以内なら経過時間を返す | `TestAgo` |
| `Ago` は24時間以上前を、経過時間を24時間で割って切り捨てた日数とし、9日（216〜240時間前）までは `*` に続けて日数と `d` を返す（`*3d`） | `TestAgo` |
| `Ago` は9日より前を週（`2w`）で返す | `TestAgo` |
| `Ago` は時計のずれで未来の時刻が来ても `*now` を返す | `TestAgo` |

## `ResumeDir` と `selectedIDs`

| 保証 | 対応テスト |
|---|---|
| `ResumeDir` は記録された cwd が手元にあればそこを返す | `TestResumeDir` |
| `ResumeDir` は記録された cwd が手元に無ければ、手元にある一番近い祖先を返す | `TestResumeDir` |
| `ResumeDir` は祖先がホームそのもの、またはホームより上になるとき、および cwd が空のときは、ホームを返す | `TestResumeDir` |
| `selectedIDs` はfzf で複数の行を選んだとき、選んだ順にすべての行の UUID を返す | `TestSelectedIDs` |
