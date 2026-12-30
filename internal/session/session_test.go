package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureDir = "../../testdata"

// Guarantee: The session list contains only the sessions directly under projects and does not contain attachments such as <uuid>/subagents/.
func TestDiscoverSkipsAttachments(t *testing.T) {
	paths, err := Discover(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 3 {
		t.Fatalf("got %d paths, want 3 (subagents excluded): %v", len(paths), paths)
	}
}

// Guarantee: A session list row holds the title, the first prompt (a slash command in the form it was typed), the last cwd, the repository, the branch, the Issue number, the number of prompts, and the first and last times.
// Guarantee: The prompt count in the session list does not include isMeta, tool_result, or subagent prompts.
// Guarantee: The title in a session list row is the last title given by Claude Code if there is no name given with /rename.
func TestScan(t *testing.T) {
	m, err := Scan(filepath.Join(fixtureDir, "projects", "-home-alice-src-demo", "11111111-1111-4111-8111-111111111111.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct{ name, got, want string }{
		{"ID", m.ID, "11111111-1111-4111-8111-111111111111"},
		{"Project", m.Project, "-home-alice-src-demo"},
		{"Title", m.Title, "Fix parser trailing token bug"},
		{"FirstPrompt", m.FirstPrompt, "/review src/parser.go"},
		{"CWD", m.CWD, "/home/alice/src/demo/.claude/worktrees/fix-parser"},
		{"Repo", m.Repo, "demo"},
		{"Branch", m.Branch, "task/12-fix-parser"},
		{"Issue", m.Issue, "12"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	// isMeta, tool_result and subagent prompts are not counted
	if m.Prompts != 2 {
		t.Errorf("Prompts = %d, want 2", m.Prompts)
	}
	if want := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC); !m.Started.Equal(want) {
		t.Errorf("Started = %v, want %v", m.Started, want)
	}
	if want := time.Date(2026, 3, 1, 9, 6, 0, 0, time.UTC); !m.Updated.Equal(want) {
		t.Errorf("Updated = %v, want %v", m.Updated, want)
	}
}

// Guarantee: The session list is ordered newest first.
// Guarantee: The session list does not contain sessions without any prompt.
func TestScanAllOrderAndEmpty(t *testing.T) {
	paths, _ := Discover(fixtureDir)
	metas := ScanAll(paths)
	var ids []string
	for _, m := range metas {
		ids = append(ids, m.ID[:8])
	}
	// 33333333, which has no prompt, is dropped; the order is newest first
	if len(ids) != 2 || ids[0] != "22222222" || ids[1] != "11111111" {
		t.Errorf("got %v, want [22222222 11111111]", ids)
	}
}

// Guarantee: The repository name in a session list row is taken from the end of the cwd.
// Guarantee: The repository name in a session list row is the name of the original repository when the cwd is inside a worktree (.claude/worktrees/… and <repo>.wt/…) or is the directory that holds worktrees itself.
// Guarantee: The Issue number in a session list row is taken from a branch name such as task/417-… or from the worktree name.
// Guarantee: Digits count as an Issue number in a session list row only when - and letters immediately follow them, so a date such as day/2026-10-08 is not one.
func TestRepoNameAndIssue(t *testing.T) {
	cases := []struct{ branch, cwd, repo, issue string }{
		{"task/417-s3-journal-store", "/home/a/src/invoice/.claude/worktrees/417-s3-journal-store", "invoice", "417"},
		// a record rewritten to an ancestor points at the worktree holding directory itself
		{"task/749-month-picker", "/home/a/src/invoice/.claude/worktrees", "invoice", "749"},
		{"feat/picker", "/home/a/src/ccreel/.claude/worktrees/882-manual-run", "ccreel", "882"},
		{"day/2026-10-08-accdb-extract", "/home/a/src/invoice", "invoice", ""},
		{"main", "/home/a/src/demo", "demo", ""},
		// a worktree made in <repo>.wt/<name> next to the repo
		{"claude/61-works-tag", "/home/a/src/site.wt/61-works-tag", "site", "61"},
		{"", "/home/a/src/site.wt/61-works-tag/web", "site", "61"},
		{"", "/home/a/src/site.wt", "site", ""},
		// a name that is only .wt, or merely contains .wt midway, is left as is
		{"main", "/home/a/src/.wt", ".wt", ""},
		{"main", "/home/a/src/my.wtf", "my.wtf", ""},
		{"", "", "", ""},
	}
	for _, c := range cases {
		if got := repoName(c.cwd); got != c.repo {
			t.Errorf("repoName(%q) = %q, want %q", c.cwd, got, c.repo)
		}
		if got := issueNumber(c.branch, c.cwd); got != c.issue {
			t.Errorf("issueNumber(%q, %q) = %q, want %q", c.branch, c.cwd, got, c.issue)
		}
	}
}

// writeSession writes a fictional session to projects/<project>/<id>.jsonl and sets its mtime to mtime.
func writeSession(t *testing.T, dir, project, id string, mtime time.Time, lines ...string) string {
	t.Helper()
	p := filepath.Join(dir, "projects", project, id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

func userLine(cwd, ts, text, extra string) string {
	return `{"type":"user","cwd":"` + cwd + `","timestamp":"` + ts + `",` + extra + `"message":{"role":"user","content":"` + text + `"}}`
}

// Guarantee: The session list does not contain sessions run with claude -p (entrypoint is sdk-cli).
func TestScanAllSkipsHeadless(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeSession(t, dir, "-src-a", "aaaaaaaa-0000-4000-8000-000000000001", now,
		userLine("/src/a", "2026-03-01T09:00:00Z", "hello", `"entrypoint":"cli",`))
	writeSession(t, dir, "-src-a", "aaaaaaaa-0000-4000-8000-000000000002", now,
		userLine("/src/a", "2026-03-01T09:00:00Z", "Reply with just: smoke", `"entrypoint":"sdk-cli",`))
	paths, _ := Discover(dir)
	metas := ScanAll(paths)
	if len(metas) != 1 || metas[0].ID != "aaaaaaaa-0000-4000-8000-000000000001" {
		t.Fatalf("got %d sessions, want only the cli one: %+v", len(metas), metas)
	}
}

// Guarantee: The title in a session list row is the last name given with /rename, if there is one.
// Guarantee: The title in a session list row stays the name given with /rename even when Claude Code retitles the session after the /rename.
func TestScanPrefersCustomTitle(t *testing.T) {
	dir := t.TempDir()
	// ai-title is added again even after /rename
	p := writeSession(t, dir, "-src-a", "aaaaaaaa-0000-4000-8000-000000000003", time.Now(),
		userLine("/src/a", "2026-03-01T09:00:00Z", "hello", ""),
		`{"type":"ai-title","aiTitle":"Greet the user"}`,
		`{"type":"custom-title","customTitle":"old name"}`,
		`{"type":"custom-title","customTitle":"login rework"}`,
		`{"type":"ai-title","aiTitle":"Say hello again"}`)
	m, err := Scan(p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "login rework" {
		t.Errorf("Title = %q, want %q", m.Title, "login rework")
	}
}

// Guarantee: When the same UUID is in multiple projects, the session list has only one row for it, the most recently updated one.
// Guarantee: When the same UUID is in multiple projects, session.Find returns the one with the newer update.
func TestSameUUIDInTwoProjects(t *testing.T) {
	dir := t.TempDir()
	id := "bbbbbbbb-0000-4000-8000-000000000001"
	old := time.Now().Add(-time.Hour)
	writeSession(t, dir, "-src-a", id, old,
		userLine("/src/a", "2026-03-01T09:00:00Z", "first", ""))
	newer := writeSession(t, dir, "-src-a--claude-worktrees-x", id, time.Now(),
		userLine("/src/a", "2026-03-01T09:00:00Z", "first", ""),
		userLine("/src/a/.claude/worktrees/x", "2026-03-01T10:00:00Z", "second", ""))

	paths, _ := Discover(dir)
	metas := ScanAll(paths)
	if len(metas) != 1 || metas[0].Path != newer {
		t.Fatalf("ScanAll: got %+v, want one row for %s", metas, newer)
	}
	p, err := Find(dir, "bbbb")
	if err != nil || p != newer {
		t.Errorf("Find = %q, %v; want %q", p, err, newer)
	}
}

// Guarantee: The repository name in a session list row is taken from the cwd of the place where the session was started.
// Guarantee: The repository name of a session started in the home directory is taken from the last cwd.
func TestRepoComesFromWhereTheSessionStarted(t *testing.T) {
	dir := t.TempDir()
	home, _ := os.UserHomeDir()
	moved := writeSession(t, dir, "-src-work", "cccccccc-0000-4000-8000-000000000001", time.Now(),
		userLine("/src/work", "2026-03-01T09:00:00Z", "start in work", ""),
		userLine("/src/dotfiles", "2026-03-01T10:00:00Z", "then cd to dotfiles", ""))
	fromHome := writeSession(t, dir, "-home", "cccccccc-0000-4000-8000-000000000002", time.Now(),
		userLine(home, "2026-03-01T09:00:00Z", "start at home", ""),
		userLine("/src/demo", "2026-03-01T10:00:00Z", "then cd to demo", ""))
	cases := []struct{ path, repo, cwd string }{
		{moved, "work", "/src/dotfiles"},
		// one started in home uses the repo it moved to
		{fromHome, "demo", "/src/demo"},
	}
	for _, c := range cases {
		m, err := Scan(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if m.Repo != c.repo || m.CWD != c.cwd {
			t.Errorf("%s: Repo = %q, CWD = %q; want %q, %q", filepath.Base(c.path), m.Repo, m.CWD, c.repo, c.cwd)
		}
	}
}

// Guarantee: The Issue number in a session list row remains if the session was on an Issue branch or worktree partway through, even if it returned to main at the end.
// Guarantee: When there are multiple Issue numbers, the one in a session list row is the one that appeared last.
func TestIssueSurvivesReturnToMain(t *testing.T) {
	dir := t.TempDir()
	// A session that did Issue work in a worktree, opened the PR, removed the worktree and returned to main in the original checkout.
	// If it handled two Issues along the way, the last number seen is used
	p := writeSession(t, dir, "-src-app", "dddddddd-0000-4000-8000-000000000001", time.Now(),
		userLine("/src/app", "2026-03-01T09:00:00Z", "start", `"gitBranch":"main",`),
		userLine("/src/app/.claude/worktrees/12-setup", "2026-03-01T09:30:00Z", "first issue", `"gitBranch":"claude/12-setup",`),
		userLine("/src/app/.claude/worktrees/417-login", "2026-03-01T10:00:00Z", "work", `"gitBranch":"claude/417-login",`),
		userLine("/src/app", "2026-03-01T11:00:00Z", "after the PR", `"gitBranch":"main",`))
	m, err := Scan(p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Issue != "417" || m.Branch != "main" {
		t.Errorf("Issue = %q, Branch = %q; want 417, main", m.Issue, m.Branch)
	}
}

// Guarantee: For each term, ScanAllTerms counts the number of human prompts and response texts that contain that term.
// Guarantee: ScanAllTerms does not count tool calls and tool output, attachments, or subagent-side responses.
func TestScanAllTermsCountsConversationOnly(t *testing.T) {
	dir := t.TempDir()
	p := writeSession(t, dir, "-src-app", "eeeeeeee-0000-4000-8000-000000000001", time.Now(),
		userLine("/src/app", "2026-03-01T09:00:00Z", "set up WireGuard", ""),
		`{"type":"assistant","timestamp":"2026-03-01T09:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"wg show wireguard"}}]}}`,
		`{"type":"user","timestamp":"2026-03-01T09:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"wireguard: up"}]}}`,
		`{"type":"assistant","timestamp":"2026-03-01T09:00:03Z","message":{"role":"assistant","content":[{"type":"text","text":"The wireguard tunnel is up."}]}}`,
		`{"type":"attachment","attachment":{"type":"instructions","content":"wireguard notes from CLAUDE.md"}}`,
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-03-01T09:00:04Z","message":{"role":"assistant","content":[{"type":"text","text":"wireguard"}]}}`)
	metas := ScanAllTerms([]string{p}, []string{"wireguard", "absent"})
	if len(metas) != 1 {
		t.Fatalf("got %d metas", len(metas))
	}
	// Two: the prompt and the text response. Tool input/output, attachments and the subagent side are not counted
	if got := metas[0].Hits; got["wireguard"] != 2 || got["absent"] != 0 {
		t.Errorf("Hits = %v, want wireguard:2", got)
	}
}

// Guarantee: ScanAllCached returns the same list as ScanAll.
// Guarantee: ScanAllCached rereads a session whose size has changed.
// Guarantee: ScanAllCached rereads a session whose size is the same and only whose modification time has changed.
// Guarantee: ScanAllCached does not return sessions that have disappeared.
func TestScanAllCachedMatchesAndRefreshes(t *testing.T) {
	src, _ := Discover(fixtureDir)
	dir := t.TempDir()
	var paths []string
	for _, p := range src {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, "projects", filepath.Base(filepath.Dir(p)), filepath.Base(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, dst)
	}
	// Left out of the list, on the cached run too
	paths = append(paths, writeSession(t, dir, "-src-a", "aaaaaaaa-0000-4000-8000-000000000002", time.Now(),
		userLine("/src/a", "2026-03-01T09:00:00Z", "Reply with just: smoke", `"entrypoint":"sdk-cli",`)))
	cache := filepath.Join(dir, "cache", "meta.json")
	ids := func(ms []Meta) string {
		var s []string
		for _, m := range ms {
			s = append(s, m.ID[:8]+":"+m.Title)
		}
		return strings.Join(s, ",")
	}
	want := ids(ScanAll(paths))
	if got := ids(ScanAllCached(paths, cache)); got != want {
		t.Fatalf("first run: got %s, want %s", got, want)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	// The second time, the same list comes from the kept results
	if got := ids(ScanAllCached(paths, cache)); got != want {
		t.Fatalf("cached run: got %s, want %s", got, want)
	}
	// An appended session is reread
	target := paths[0]
	before := ScanAll([]string{target})
	if len(before) == 0 {
		t.Skip("first fixture is not listed")
	}
	f, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"type":"custom-title","customTitle":"Renamed after cache"}` + "\n")
	f.Close()
	var found bool
	for _, m := range ScanAllCached(paths, cache) {
		if m.Path == target {
			found = m.Title == "Renamed after cache"
		}
	}
	if !found {
		t.Fatal("appended session was not rescanned")
	}
	// A session with the same size but changed mtime is reread too
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.Replace(string(b), "Renamed after cache", "Retitled same sizes", 1))
	if err := os.WriteFile(target, b, 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	os.Chtimes(target, later, later)
	found = false
	for _, m := range ScanAllCached(paths, cache) {
		if m.Path == target {
			found = m.Title == "Retitled same sizes"
		}
	}
	if !found {
		t.Fatal("session with only a new mtime was not rescanned")
	}
	// Deleted sessions are not shown
	os.Remove(target)
	for _, m := range ScanAllCached(paths, cache) {
		if m.Path == target {
			t.Fatal("removed session still listed")
		}
	}
}
