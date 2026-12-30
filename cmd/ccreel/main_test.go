package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yktsnet/ccreel/internal/session"
)

// Guarantee: show --turns 3 selects only the third turn.
// Guarantee: show --turns 2-4 selects the second through fourth turns.
// Guarantee: show --last N narrows the selected turns to the last N of them.
// Guarantee: show --turns rejects a non-numeric spec and a reversed range with an error.
func TestSelectTurns(t *testing.T) {
	var turns []session.Turn
	for i := 1; i <= 6; i++ {
		turns = append(turns, session.Turn{Index: i})
	}
	idx := func(ts []session.Turn) []int {
		var out []int
		for _, t := range ts {
			out = append(out, t.Index)
		}
		return out
	}
	cases := []struct {
		spec string
		last int
		want string
	}{
		{"", 0, "[1 2 3 4 5 6]"},
		{"", 2, "[5 6]"},
		{"3", 0, "[3]"},
		{"2-4", 0, "[2 3 4]"},
		{"2-5", 2, "[4 5]"},
	}
	for _, c := range cases {
		got, err := selectTurns(turns, c.spec, c.last)
		if err != nil {
			t.Fatal(err)
		}
		if s := fmt.Sprint(idx(got)); s != c.want {
			t.Errorf("selectTurns(%q, %d) = %s, want %s", c.spec, c.last, s, c.want)
		}
	}
	for _, bad := range []string{"x", "5-2", "1-"} {
		if _, err := selectTurns(turns, bad, 0); err == nil {
			t.Errorf("selectTurns(%q) succeeded", bad)
		}
	}
}

// Guarantee: A truncated message ends with … [truncated N chars], which states the number of characters dropped.
func TestTruncate(t *testing.T) {
	if got := truncate("あいうえお", 3); got != "あいう… [truncated 2 chars]" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncate("short", 0); got != "short" {
		t.Errorf("truncate with 0 = %q", got)
	}
}

// Guarantee: show treats flags placed after the session ID, as in show <id> --final --json --last 1, the same as flags placed before it.
func TestShowFlagsAfterID(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	var out, errw bytes.Buffer
	if err := runShow([]string{"1111", "--final", "--json", "--last", "1"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	var turn session.Turn
	if err := json.Unmarshal(out.Bytes(), &turn); err != nil {
		t.Fatalf("output is not one JSON object: %q", out.String())
	}
	if turn.Index != 2 || len(turn.Messages) != 1 || turn.Messages[0].Text != "Fixed. Added TestParseEmpty." {
		t.Errorf("got %+v", turn)
	}
}

// Guarantee: When the output would exceed --max-total characters, show prints the turns that fit and stops, but it always prints the first turn.
// Guarantee: When show stops because of --max-total, it writes the number of remaining turns and the next turn number to stderr.
func TestShowMaxTotal(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	var out, errw bytes.Buffer
	if err := runShow([]string{"1111", "--max-total", "10"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	// The first turn is printed even past the limit; that the rest was cut off is reported on stderr
	if !strings.Contains(out.String(), "## turn 1") || strings.Contains(out.String(), "## turn 2") {
		t.Errorf("stdout = %q", out.String())
	}
	if !strings.Contains(errw.String(), "1 more turn(s) from turn 2") {
		t.Errorf("stderr = %q", errw.String())
	}

	// Two of three turns fit in the limit
	dir := t.TempDir()
	p := filepath.Join(dir, "projects", "-src-app", otherID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":"1234"},"timestamp":"2026-03-04T09:00:00Z","cwd":"/src/app"}` + "\n"
	if err := os.WriteFile(p, []byte(strings.Repeat(line, 3)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	out.Reset()
	errw.Reset()
	if err := runShow([]string{otherID, "--max-total", "10"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "## turn 2") || strings.Contains(out.String(), "## turn 3") {
		t.Errorf("stdout = %q", out.String())
	}
	if !strings.Contains(errw.String(), "1 more turn(s) from turn 3") {
		t.Errorf("stderr = %q", errw.String())
	}
}

// Guarantee: When show --json stops because of --max-total, it does not mix the stop notice into the JSON Lines on stdout.
func TestShowJSONMaxTotal(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	var out, errw bytes.Buffer
	if err := runShow([]string{"1111", "--json", "--max-total", "10"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	// Every stdout line parses as JSON, and the cut-off notice goes only to stderr
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if !json.Valid([]byte(line)) {
			t.Errorf("non-JSON line on stdout: %q", line)
		}
	}
	if strings.Contains(out.String(), "more turn(s)") || !strings.Contains(errw.String(), "1 more turn(s) from turn 2") {
		t.Errorf("stdout = %q, stderr = %q", out.String(), errw.String())
	}
}

// Guarantee: pick and resume pass the arguments written after -- to the agent unchanged.
func TestSplitPassthrough(t *testing.T) {
	own, rest := splitPassthrough([]string{"fzf", "--no-pull", "--", "--model", "x"})
	if fmt.Sprint(own) != "[fzf --no-pull]" || fmt.Sprint(rest) != "[--model x]" {
		t.Errorf("got %v %v", own, rest)
	}
}

// Guarantee: If CLAUDE_CONFIG_DIR is already set, the environment resume passes to claude has exactly one CLAUDE_CONFIG_DIR, set to the selected config dir.
func TestClaudeEnvReplacesConfigDir(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/old")
	n := 0
	for _, kv := range claudeEnv("/new") {
		if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			n++
			if kv != "CLAUDE_CONFIG_DIR=/new" {
				t.Errorf("got %q", kv)
			}
		}
	}
	if n != 1 {
		t.Errorf("CLAUDE_CONFIG_DIR appears %d times", n)
	}
}

// Guarantee: list leaves out the session in CLAUDE_CODE_SESSION_ID (the Claude Code that is calling it).
// Guarantee: list --include-current also prints the session in CLAUDE_CODE_SESSION_ID.
func TestListSkipsCurrentSession(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "22222222-2222-4222-8222-222222222222")
	var out bytes.Buffer
	// 22222222 has one prompt, so pass --all to have it listed
	if err := runList([]string{"--all"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "22222222") || !strings.Contains(out.String(), "11111111") {
		t.Errorf("default list = %q", out.String())
	}
	out.Reset()
	if err := runList([]string{"--all", "--include-current"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "22222222") {
		t.Errorf("--include-current list = %q", out.String())
	}
}

// Guarantee: list --repo filters by exact match of the repository name.
func TestListRepoIsExact(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	for repo, want := range map[string]bool{"demo": true, "dem": false} {
		var out bytes.Buffer
		if err := runList([]string{"--repo", repo}, &out, &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), "11111111"); got != want {
			t.Errorf("--repo %s: got %q", repo, out.String())
		}
	}
}

// Guarantee: list --issue, given either 12 or #12, filters to only the sessions with that Issue number.
// Guarantee: list --json prints issue on each line.
func TestListIssue(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	for issue, want := range map[string]bool{"12": true, "#12": true, "1": false} {
		var out bytes.Buffer
		if err := runList([]string{"--issue", issue, "--json"}, &out, &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), `"issue":"12"`); got != want {
			t.Errorf("--issue %s: got %q", issue, out.String())
		}
	}
}

// Guarantee: list leaves out sessions with one prompt by default.
// Guarantee: list --all also prints sessions with one prompt.
func TestListHidesSinglePromptSessions(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	var out bytes.Buffer
	if err := runList(nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	// 22222222 has 1 prompt, 11111111 has 2
	if strings.Contains(out.String(), "22222222") || !strings.Contains(out.String(), "11111111") {
		t.Errorf("default list = %q, want 11111111 only", out.String())
	}
	out.Reset()
	if err := runList([]string{"--all"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "22222222") {
		t.Errorf("--all list = %q, want 22222222 too", out.String())
	}
}
