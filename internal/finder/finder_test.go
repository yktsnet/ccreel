package finder

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	demo  = "11111111-1111-4111-8111-111111111111"
	other = "22222222-2222-4222-8222-222222222222"
)

var (
	fixture = filepath.Join("..", "..", "testdata")
	now     = time.Date(2026, 3, 3, 0, 0, 0, 0, time.UTC)
)

func find(t *testing.T, words ...string) Result {
	t.Helper()
	res, err := Find(ParseQuery(words), Options{ConfigDirs: []string{fixture}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func ids(r Result) string {
	var out []string
	for _, c := range r.Candidates {
		out = append(out, c.ID[:8])
	}
	return fmt.Sprint(out)
}

// Guarantee: ParseQuery reads @name as a repository filter.
// Guarantee: ParseQuery reads #12 and 12 as Issue numbers.
// Guarantee: ParseQuery also keeps an Issue number as a body term.
func TestParseQuery(t *testing.T) {
	q := ParseQuery([]string{"@demo", "#12 parser"})
	if q.Repo != "demo" || q.Issue != "12" || fmt.Sprint(q.Terms) != "[12 parser]" {
		t.Errorf("ParseQuery = %+v", q)
	}
}

// Guarantee: Find returns sessions whose title (including a name given with /rename) matches a term.
// Guarantee: Find returns sessions whose body matches a term.
// Guarantee: Find attaches to each candidate the reasons it matched (title:term, body:term×count).
// Guarantee: The body count that Find attaches to a reason is the number of human prompts and response texts that contain the term.
func TestFindByTitleAndBody(t *testing.T) {
	r := find(t, "parser")
	if ids(r) != "[11111111]" || !r.Decided {
		t.Fatalf("got %s decided=%v", ids(r), r.Decided)
	}
	if fmt.Sprint(r.Candidates[0].Reasons) != "[title:parser body:parser×2]" {
		t.Errorf("reasons = %v", r.Candidates[0].Reasons)
	}
	// logs is in the body only
	if r = find(t, "logs"); ids(r) != "[22222222]" {
		t.Errorf("body-only word: got %s", ids(r))
	}
}

// Guarantee: Find returns sessions whose branch or worktree name has a matching Issue number.
// Guarantee: Find lists issue #number first among the reasons of a candidate that matched by Issue number.
func TestFindByIssue(t *testing.T) {
	r := find(t, "#12")
	if ids(r) != "[11111111]" || r.Candidates[0].Reasons[0] != "issue #12" {
		t.Errorf("got %s %v", ids(r), r.Candidates)
	}
	if r = find(t, "parser", "#12"); len(r.Candidates) == 0 || r.Candidates[0].Reasons[0] != "issue #12" {
		t.Errorf("with a matching word: got %v", r.Candidates)
	}
}

// Guarantee: When given only @repo, Find returns only the sessions of that repository.
func TestFindByRepoOnly(t *testing.T) {
	r := find(t, "@other")
	if ids(r) != "[22222222]" {
		t.Errorf("got %s", ids(r))
	}
}

// Guarantee: Find ranks a session with the term in its title above a session that only repeats the term in its body.
func TestTitleOutranksBody(t *testing.T) {
	// demo has parser in the title, other has logs in the body. Each matches only one of the words
	r := find(t, "logs", "parser")
	if ids(r) != "[11111111 22222222]" {
		t.Errorf("got %s", ids(r))
	}
	if r.Candidates[0].Score <= r.Candidates[1].Score {
		t.Errorf("title hit should outrank a body hit: %d vs %d", r.Candidates[0].Score, r.Candidates[1].Score)
	}
}

// Guarantee: Find does not return the session passed in Exclude (the current conversation).
func TestExcludeCurrent(t *testing.T) {
	res, err := Find(ParseQuery([]string{"parser"}), Options{ConfigDirs: []string{fixture}, Exclude: []string{demo}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 0 {
		t.Errorf("current session was not excluded: %s", ids(res))
	}
}

// Guarantee: Find returns ErrEmpty when there is no term, number, or repository.
func TestEmptyQuery(t *testing.T) {
	if _, err := Find(Query{}, Options{ConfigDirs: []string{fixture}}); err != ErrEmpty {
		t.Errorf("err = %v", err)
	}
}

// Guarantee: decided is true only when the first place is at least 1.5 times the second place and also at least 20 points ahead of it.
// Guarantee: When there is only one candidate, decided treats the second place as 0 points.
func TestDecided(t *testing.T) {
	c := func(scores ...int) []Candidate {
		var cs []Candidate
		for _, s := range scores {
			cs = append(cs, Candidate{Score: s})
		}
		return cs
	}
	cases := []struct {
		cs   []Candidate
		want bool
	}{
		{c(), false},
		{c(25), true},
		{c(5), false}, // even alone, second counts as 0 and the gap does not reach 20
		{c(65, 25), true},
		{c(130, 91), false}, // short of 1.5x
		{c(40, 25), false},  // 1.5x but the gap does not reach 20
		{c(65, 65), false},
	}
	for _, tc := range cases {
		if got := decided(tc.cs); got != tc.want {
			t.Errorf("decided(%v) = %v", tc.cs, got)
		}
	}
}

// Returns the same counts where rg is absent
func TestCountWithoutRg(t *testing.T) {
	root := filepath.Join(fixture, "projects")
	withRg, err := count(root, "parser", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	withoutRg, err := count(root, "parser", true)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(withRg) != fmt.Sprint(withoutRg) {
		t.Errorf("rg %v != go %v", withRg, withoutRg)
	}
}

// writeSession creates one session, repeating the body word on n lines to set the body hit count.
func writeSession(t *testing.T, dir, id, branch, title, body string, n int) {
	t.Helper()
	p := filepath.Join(dir, "projects", "-home-alice-src-app", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"user","message":{"role":"user","content":"start"},"timestamp":"2026-03-01T09:00:00Z","cwd":"/home/alice/src/app","gitBranch":%q}`+"\n", branch)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"timestamp":"2026-03-01T09:01:00Z"}`+"\n", body)
	}
	if title != "" {
		fmt.Fprintf(&b, `{"type":"ai-title","aiTitle":%q}`+"\n", title)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Guarantee: Find returns sessions whose title (including a name given with /rename) matches a term.
// Guarantee: Find attaches to each candidate the reasons it matched (title:term, body:term×count).
func TestFindByCustomTitle(t *testing.T) {
	dir := t.TempDir()
	const id = "aaaaaaaa-0000-4000-8000-000000000005"
	writeSession(t, dir, id, "main", "Greet the user", "hello", 1)
	p := filepath.Join(dir, "projects", "-home-alice-src-app", id+".jsonl")
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, `{"type":"custom-title","customTitle":"login rework"}`)
	f.Close()

	r, err := Find(ParseQuery([]string{"login"}), Options{ConfigDirs: []string{dir}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Candidates) != 1 || r.Candidates[0].Title != "login rework" ||
		fmt.Sprint(r.Candidates[0].Reasons) != "[title:login]" {
		t.Errorf("got %+v", r.Candidates)
	}
}

// Guarantee: Find ranks a session with the term in its title above a session that only repeats the term in its body.
// Guarantee: Find ranks a session that did the work of an Issue (matching branch or worktree number) above a session that only repeats the number in its body.
func TestRanking(t *testing.T) {
	dir := t.TempDir()
	const (
		onBranch = "aaaaaaaa-0000-4000-8000-000000000001"
		mentions = "aaaaaaaa-0000-4000-8000-000000000002"
		titled   = "aaaaaaaa-0000-4000-8000-000000000003"
		wordy    = "aaaaaaaa-0000-4000-8000-000000000004"
	)
	// A session that worked on the Issue ranks above one that only mentioned the number often in the body
	writeSession(t, dir, onBranch, "task/42-fix-login", "", "done", 1)
	writeSession(t, dir, mentions, "main", "", "see issue 42 again", 40)
	// A session with the word in the title ranks above one that only repeated it in the body
	writeSession(t, dir, titled, "main", "Router rewrite", "router", 1)
	writeSession(t, dir, wordy, "main", "", "router router", 40)

	o := Options{ConfigDirs: []string{dir}, Now: now}
	r, err := Find(ParseQuery([]string{"#42"}), o)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Candidates) < 2 || r.Candidates[0].ID != onBranch {
		t.Errorf("#42: got %s", ids(r))
	}
	r, err = Find(ParseQuery([]string{"router"}), o)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Candidates) < 2 || r.Candidates[0].ID != titled {
		t.Errorf("router: got %s", ids(r))
	}
}

// writeRepoSession is writeSession with a choosable cwd repo. text becomes n responses.
func writeRepoSession(t *testing.T, dir, repo, id, text string, n int) {
	t.Helper()
	p := filepath.Join(dir, "projects", "-home-alice-src-"+repo, id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"user","message":{"role":"user","content":"start"},"timestamp":"2026-03-01T09:00:00Z","cwd":"/home/alice/src/%s"}`+"\n", repo)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"timestamp":"2026-03-01T09:01:00Z"}`+"\n", text)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Guarantee: Find applies @repo before narrowing to the read limit (40 sessions), so it returns the sessions of that repository even when more sessions than the limit in other repositories have a higher provisional score.
func TestRepoIsAppliedBeforeTheReadLimit(t *testing.T) {
	dir := t.TempDir()
	// Place more tied sessions from another repo, with higher provisional scores, than the read limit
	for i := 0; i < scanMax+10; i++ {
		writeRepoSession(t, dir, fmt.Sprintf("noise%02d", i), fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i), "wireguard wireguard", 5)
	}
	const target = "ffffffff-0000-4000-8000-000000000001"
	writeRepoSession(t, dir, "net", target, "wireguard", 1)
	o := Options{ConfigDirs: []string{dir}, Now: now}
	for _, words := range [][]string{{"@net", "wireguard"}, {"@net"}} {
		r, err := Find(ParseQuery(words), o)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Candidates) != 1 || r.Candidates[0].ID != target {
			t.Errorf("%v: got %s", words, ids(r))
		}
	}
}

// Guarantee: Find removes the session passed in Exclude before narrowing to the read limit.
// Guarantee: Find does not count a session removed by Exclude toward the number of sessions read.
func TestExcludeIsAppliedBeforeTheReadLimit(t *testing.T) {
	dir := t.TempDir()
	// The current session ranks first provisionally, exactly the limit's number sit below it, and the target is last
	const current = "aaaaaaaa-0000-4000-8000-999999999999"
	writeRepoSession(t, dir, "app", current, "wireguard wireguard", 9)
	for i := 0; i < scanMax-1; i++ {
		writeRepoSession(t, dir, "app", fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i), "wireguard wireguard", 5)
	}
	const target = "ffffffff-0000-4000-8000-000000000001"
	writeRepoSession(t, dir, "app", target, "wireguard", 1)
	r, err := Find(ParseQuery([]string{"wireguard"}), Options{ConfigDirs: []string{dir}, Now: now, Exclude: []string{current}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range r.Candidates {
		if c.ID == current {
			t.Errorf("current session was returned")
		}
		found = found || c.ID == target
	}
	if !found || len(r.Candidates) != scanMax {
		t.Errorf("got %d candidates, target found = %v", len(r.Candidates), found)
	}
}

// Guarantee: For the same history and the same words, Find returns the same candidates in the same order every time.
func TestFindIsDeterministic(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < scanMax+10; i++ {
		writeRepoSession(t, dir, "app", fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i), "wireguard", 1)
	}
	o := Options{ConfigDirs: []string{dir}, Now: now, Limit: 100}
	first := ""
	for i := 0; i < 5; i++ {
		r, err := Find(ParseQuery([]string{"wireguard"}), o)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range r.Candidates {
			got = append(got, c.ID)
		}
		if s := fmt.Sprint(got); first == "" {
			first = s
		} else if s != first {
			t.Fatalf("run %d differs:\n%s\n%s", i, s, first)
		}
	}
}

// Guarantee: A term that appears only in tool calls and tool output is not a body match in Find.
func TestBodyIgnoresToolOutput(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "projects", "-home-alice-src-app", "cccccccc-0000-4000-8000-000000000001.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// The word is only in tool calls and output (a session that merely ran ccreel find before)
	lines := `{"type":"user","message":{"role":"user","content":"look something up"},"timestamp":"2026-03-01T09:00:00Z","cwd":"/home/alice/src/app"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ccreel find wireguard --json"}}]},"timestamp":"2026-03-01T09:00:01Z"}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"wireguard"}]},"timestamp":"2026-03-01T09:00:02Z"}
`
	if err := os.WriteFile(p, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Find(ParseQuery([]string{"wireguard"}), Options{ConfigDirs: []string{dir}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Candidates) != 0 {
		t.Errorf("got %s; a word only in tool calls and output should not match", ids(r))
	}
}
