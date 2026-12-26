---
name: pr-workflow
description: Standard flow from implementing from an Issue file, through the verifier's verdict and, only when needed, the user's checks (feel of use, departures from the agreement, real devices), to opening a PR and merging with the user's OK
disable-model-invocation: true
---
Execute the issue with the following steps. The issue file path is passed in $ARGUMENTS.
**Premise: the AI implements and commits, gets the verdict of the verifier (`issue-verifier`), stops only when there is something for the user to look at, and fixes the findings in this session. The verifier confirms that the behavior is correct; what the user looks at is feel of use, departures from the agreement made at filing, and checks an agent cannot run (rebuild, deploy, real devices). If there is nothing to look at, or the user gives OK, the AI's job runs through closing the Issue, opening the PR, proposing the merge, and merging with the user's OK. To the remote, only push your own branch; do not push to main**.

1. Read the issue file. If an id listed in the frontmatter `depends:` is not in the worktree's `issues/done/`, the prerequisite Issue is not merged yet, so report and stop (`i` rejects it first, so this normally does not happen)
2. With `git status`, confirm that the branch is `claude/{id}-{branch-slug}` and the working tree is clean (`i` has already created the branch and worktree). If not, report and stop
3. Read the target files and implement
   - If you notice work outside the Issue's 「対象」 and 「内容」, before touching it ask with AskUserQuestion 「新しい Issue にする / この Issue の中で直す / 見送る」. Do not fix it silently, and do not drop it silently
   - For 「新しい Issue にする」, write an Issue with `status: draft` in the format of the local-issue skill (template and how to assign `id`) and return to the main line. Put it not in the worktree but in **`issues/` of the original repo (the main checkout)**, and neither stage nor commit it. The Issue file on the main side is meant to stay untracked and be picked up by `i`; putting it in the worktree breaks the target match in step 6, and it vanishes when the worktree is deleted. Decide `id` right before writing, by looking at the original repo's `issues/` (including `done/`), so that the number does not collide with other Builders running in parallel
   - Do not change `status:` in other Issue files. This Issue is closed in step 11
   - **For changes that appear on screen, show the screen first.** Issues with no screen skip this bullet. The reason: if the shape changes because of feel of use, tests and Guarantee comments written earlier are wasted
     1. Build the screen to a working state. Do not write tests or Guarantee comments yet. Do not commit either
     2. Start the dev server, give `screen-operator` the top URL and the screen route written in the Issue's 確認, and have it operate the screen. Check the returned 「見えたもの」 against the Issue; if they differ, fix and run it again. Look at the screenshots yourself and fix layout breakage too
     3. Open the screen with `crit-live <url>`, hand it over, ask the user to **check the feel of use** (「使い心地を見てほしい」), and stop. Show only the screens that changed and what changed; do not ask the user to check behavior or values. Those were confirmed in 2
     4. When fixes come back, fix and return to 3. For visual fixes (arrangement, wording, width, color, spacing), do not rerun 2. If the change reaches the values shown, the rows, or the presence of buttons, rerun 2. Once OK is given, write the tests and Guarantee comments and go on to step 4
4. Do the pre-submission checks following the issue's 「確認」 items and 「静的チェック / 検証手段」 in the repo CLAUDE.md. Also read the code and confirm caller and import consistency. Do not run execution or deploy commands (rebuild / deploy / production start)
5. If the issue's 保証 section has a new, changed or removed guarantee, update the `// Guarantee:` comments right before the corresponding tests in the same PR as the tests, regenerate the list with `python3 .claude/scripts/guarantees.py list --write`, and run `python3 .claude/scripts/guarantees.py changed`; ask the user about any existing guarantee it reports that the 保証 section does not cover. A missed comment or list update counts as unfinished implementation
6. If you rewrote a Japanese `.md`, have `jp-proofreader` proofread it, following 「日本語の文書はコミットの前に校正させる」 in the common guide. Then `git add {changed files}` and confirm that `git diff --name-only --cached` matches the issue's 「対象」 field exactly (if Guarantee comments were updated, `docs/guarantees.md` must be among the targets too). On mismatch, return to implementation
7. Commit (include `docs/guarantees.md` in the same commit if it was regenerated). Put the report in the message body (it is the draft of the PR body in step 11). Do not create a temp file; pass it on stdin with a heredoc and fit it in one command:
   ```
   git commit -F - <<'EOF'
   {type}: {タイトル}

   ## 変更内容
   {issueの内容フィールドを展開}

   ## 保証
   {issueの保証節の各項目 → それを固定したテスト（ファイル・テスト名）の対応。テストを伴わない場合は Issue と同じく `なし（理由）` }

   ## 静的確認結果
   {確認項目に対する結果。git diff --name-only --cached の出力を含める}

   ## 検証手順
   {Agent側で完結しない確認（実行・デプロイ・目視）を、リポ CLAUDE.md の検証手順の雛形に従って記載。なければ省略}
   EOF
   ```
8. Have the verifier (`issue-verifier`) check the work. Pass only the Issue file path and the worktree path; do not write what was built how, or where to look. For Issues that appear on screen, also pass the top URL of the started screen. If there is a 「否」, return to step 3 and fix, redo steps 4-7, and get the verifier's verdict again. Once there is no 「否」, go to step 9
9. List the items that need approval, and if there are any, stop without pushing or creating a PR. The items are the following three; write 「なし」 for those that do not apply
   1. **Verifier's verdict.** Show the verdict table from step 8 as is. If there is a 「判定できない」, add what is missing
   2. **Departures from the agreement made at filing.** Guarantees added or changed that are not in the 保証 section, reinterpretation of 確認 items, spillover into files not in `対象`, anything the verifier raised as out of range. Give the grounds and ask whether to adopt it
   3. **What a person looks at.** Of the Issue's `人が見るもの`, the checks an agent cannot run (rebuild, deploy, real devices). If you changed the screen after receiving OK on feel of use in step 3, the changed screen and what changed. rebuild, deploy and production start are done by the user

   **If all three are 「なし」 and every verifier verdict is 「合」, go on to step 11 without stopping.** Do not ask the user to check behavior. The verifier has confirmed it. When stopping, output the following:
   ✅ Committed on {branch}: {type}: {タイトル}
   Files: {`git diff --name-only main...HEAD`。差分は貼らない}
   Verifier: {項目1}
   Scope: {項目2}
   Verify: {項目3}

   Show the diff with crit only when asked to see it. In the worktree, run `crit stop` (without `--all`) to stop an earlier review of this branch, then start `crit --base-branch main` with `run_in_background: true`, and give the URL (`http://localhost:<port>`) with 「ブラウザでレビューし、終わったら Finish Review を押してください」. It blocks until the user presses Finish Review, so **do not read the review file first or make the user type anything**. When it completes, follow the instructions on stdout and fix the findings in step 10. A Finish Review with no findings signals that the diff has been looked over; it is not an explicit instruction to open the PR
10. When asked for fixes, fix them with additional commits if they are within the Issue's scope (out-of-scope work is handled as in step 3). Screen fixes are handled the same way as 4 of "show the screen first" in step 3. Redo the step 4 checks for the fixed range, get the step 8 verifier verdict again, and return to step 9. Do not open new Issues for fixes
   When you fix something after a verifier verdict (fixing a 「否」 or the user's findings), do not start a new verifier; resume the same one with `SendMessage`. Pass only the range of commits added since the last verdict (`<前回の判定の HEAD>..HEAD`); do not write what was fixed. If the session changed and it cannot be resumed, or the fix touched half or more of the Issue's targets, verify from scratch with a new verifier
11. When step 9 did not stop you, or when after stopping the user explicitly says to open the PR, proceed in this order. If you are stopped and nothing explicit has been said, do not proceed
    1. `git mv` the Issue file to `done/` at the same level and change `status: open` in the frontmatter to `status: close`. Commit with `chore(issues): close {id}`
    2. `git push -u origin {branch}`
    3. Open the PR (base is main, the title is that of the implementation commit from step 7). Draft the body from that commit's body and rewrite it to the final state reflecting the step 10 fixes. Include the verdict table last received from the verifier as `## 確認者の判定`
    4. Add the following record at the top of the file in `done/`, commit with `chore(issues): record PR for {id}` and push
       ```
       ## PR記録: {PR の題}
       issue: {id} ({ファイル名})
       PR: {PR の URL}

       {PR 本文}

       ---

       ```
    5. Propose the merge with the PR URL and stop. When the user gives OK, merge with `gh pr merge --squash`. It is refused while required checks are unfinished; in that case add `--auto` to schedule it and say that it was scheduled. Without OK, do not merge
    6. Finish by outputting the following
       ✅ PR: {PR の URL}（merged / auto-merge 予約 / 未マージ）
       Next: このセッションを閉じる（worktree は閉じたときに、ブランチは次の `i` で畳まれる。未マージなら `i` でマージ）
