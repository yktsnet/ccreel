package picker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yktsnet/ccreel/internal/session"
)

// Guarantee: Line builds one fzf line as tab-separated "UUID, mark and time since update, @repo, title", with #number at the head of the title.
// Guarantee: Line prints the time and the @repo column in a dim color and a fixed width, and cuts a longer repo name with an ellipsis.
// Guarantee: When there is no title, Line uses the first prompt, put on one line, in place of the title.
func TestLine(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)
	m := session.Meta{ID: "11111111-aaaa", Repo: "demo", Issue: "417", FirstPrompt: "fix\nthe  parser", Updated: now.Add(-time.Hour)}
	cols := strings.Split(Line(m, now), "\t")
	if len(cols) != 4 || cols[0] != "11111111-aaaa" || cols[1] != "\x1b[33mcl:"+reset+" "+dim+" *1h"+reset ||
		cols[2] != dim+"@demo         "+reset || cols[3] != magenta+"#417"+reset+" fix the parser" {
		t.Errorf("Line = %q", cols)
	}
	m.Title, m.Issue, m.Repo = "Fix parser", "", "a-very-long-repository"
	cols = strings.Split(Line(m, now), "\t")
	if cols[3] != "Fix parser" || cols[2] != dim+"@a-very-long-…"+reset {
		t.Errorf("Line = %q", cols)
	}
}

// Guarantee: Mark abbreviates what answered in the session to two letters and a colon: cl: for Claude, ag: for Antigravity, also when used from Pi, and the first two letters of the model name for other models in Pi.
func TestMark(t *testing.T) {
	for want, m := range map[string]session.Meta{
		"cl:": {},
		"ag:": {Agent: session.AgentAgy},
		"qw:": {Agent: session.AgentPi, Provider: "ollama", Model: "qwen3.6:35b"},
		"pi:": {Agent: session.AgentPi},
	} {
		if got := Mark(m); got != want {
			t.Errorf("Mark(%+v) = %q, want %q", m, got, want)
		}
	}
	if Mark(session.Meta{Agent: session.AgentPi, Provider: "any", Model: "claude-x"}) != "cl:" ||
		Mark(session.Meta{Agent: session.AgentPi, Provider: "antigravity", Model: "gemini-x"}) != "ag:" {
		t.Error("Pi sessions should be marked by what answered")
	}
}

// Guarantee: Ago returns times less than 24 hours ago as elapsed time: *now under 1 minute, minutes (*12m) under 60 minutes, and hours (*23h) otherwise.
// Guarantee: Ago returns elapsed time for less than 24 hours ago even across a date change.
// Guarantee: From 24 hours ago to less than 240 hours ago, Ago returns * followed by the number of whole 24-hour days and d (*3d).
// Guarantee: For times 240 hours (10 days) ago or older, Ago returns whole weeks (2w).
// Guarantee: Ago returns *now even when clock skew yields a future time.
func TestAgo(t *testing.T) {
	// Just after midnight. By calendar days, 1 hour ago would be yesterday
	now := time.Date(2026, 3, 10, 0, 30, 0, 0, time.Local)
	cases := []struct {
		t    time.Time
		want string
	}{
		{now.Add(-30 * time.Second), "*now"},
		{now.Add(-12 * time.Minute), "*12m"},
		{now.Add(-59 * time.Minute), "*59m"},
		// Within 24 hours, show elapsed time even across dates
		{now.Add(-time.Hour), "*1h"},
		{now.Add(-3*time.Hour - 40*time.Minute), "*3h"},
		{now.Add(-23*time.Hour - 59*time.Minute), "*23h"},
		// Exactly 24 hours is the boundary with days
		{now.Add(-24 * time.Hour), "*1d"},
		{now.Add(-47 * time.Hour), "*1d"},
		{now.Add(-3*24*time.Hour - time.Hour), "*3d"},
		{now.Add(-9*24*time.Hour - 23*time.Hour), "*9d"},
		// 10 days and older show weeks without *, so *1d does not match *10d and later
		{now.Add(-10 * 24 * time.Hour), "1w"},
		{now.Add(-14 * 24 * time.Hour), "2w"},
		{now.Add(-63 * 24 * time.Hour), "9w"},
		// A future time from clock skew also shows *now
		{now.Add(time.Hour), "*now"},
	}
	for _, c := range cases {
		if got := Ago(c.t, now); got != c.want {
			t.Errorf("Ago(%v) = %q, want %q", c.t, got, c.want)
		}
	}
}

// Guarantee: ResumeDir returns the recorded cwd if it exists locally.
// Guarantee: When the recorded cwd does not exist locally, ResumeDir returns the nearest ancestor that exists locally.
// Guarantee: ResumeDir returns the home when the ancestor is the home itself or above the home, and when cwd is empty.
func TestResumeDir(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "src", "demo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home", "alice")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ cwd, want string }{
		{repo, repo},
		// A worktree only on the other device opens in a local ancestor
		{filepath.Join(repo, ".claude", "worktrees", "fix"), repo},
		// If the only ancestor is above home, open in home
		{filepath.Join(tmp, "home", "bob", "src"), home},
		{filepath.Join(home, "gone"), home},
		{home, home},
		// An existing cwd above home is still used
		{filepath.Join(tmp, "home"), filepath.Join(tmp, "home")},
		{"", home},
	}
	for _, c := range cases {
		if got := ResumeDir(c.cwd, home); got != c.want {
			t.Errorf("ResumeDir(%q) = %q, want %q", c.cwd, got, c.want)
		}
	}
}

// Guarantee: When multiple lines are selected in fzf, selectedIDs returns the UUIDs of all the lines in the order selected.
func TestSelectedIDs(t *testing.T) {
	out := "aaaa\tfirst\t@demo\t*0\nbbbb\tsecond\t@demo\t*1\n"
	got := selectedIDs(out)
	if len(got) != 2 || got[0] != "aaaa" || got[1] != "bbbb" {
		t.Errorf("selectedIDs = %q, want [aaaa bbbb]", got)
	}
	if got := selectedIDs("\n"); len(got) != 0 {
		t.Errorf("selectedIDs of empty output = %q, want none", got)
	}
}
