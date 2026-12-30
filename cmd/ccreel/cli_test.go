package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yktsnet/ccreel/internal/finder"
)

const otherID = "bbbbbbbb-0000-4000-8000-000000000001"

// secondConfigDir puts a single session in a config dir separate from the fixture. Its cwd is an existing directory.
func secondConfigDir(t *testing.T) (dir, cwd string) {
	t.Helper()
	tmp := t.TempDir()
	dir = filepath.Join(tmp, "work")
	cwd = filepath.Join(tmp, "src", "work-app")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "projects", "-src-work-app", otherID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":"tune the parser for the work app"},"timestamp":"2026-03-04T09:00:00Z","cwd":` +
		jsonString(cwd) + `}` + "\n"
	if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, cwd
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// resume replaces the process with claude, so run this test binary from main as a child process
func TestMain(m *testing.M) {
	if os.Getenv("CCREEL_TEST_MAIN") == "1" {
		os.Args = append([]string{"ccreel"}, strings.Fields(os.Getenv("CCREEL_TEST_ARGS"))...)
		main()
		os.Exit(0)
	}
	// Keep local settings (real config dirs, the hub, the current Claude Code session) from being read.
	// Tests that need them set them with t.Setenv
	for _, k := range []string{
		"CCREEL_CLAUDE", "CCREEL_CONFIG_DIRS", "CCREEL_FZF_OPTS", "CCREEL_HUB",
		"CLAUDE_CODE_SESSION_ID", "PI_SESSION_ID", "CCREEL_HIDE_ENTRYPOINTS", "CLAUDE_CONFIG_DIR", "TMUX",
	} {
		os.Unsetenv(k)
	}
	// Do not let list results be written to the local cache
	os.Setenv("CCREEL_META_CACHE", "off")
	os.Exit(m.Run())
}

// Guarantee: resume finds a session by ID in any config dir in CCREEL_CONFIG_DIRS.
// Guarantee: resume changes to the cwd recorded in the session and starts claude.
// Guarantee: resume starts claude with CLAUDE_CONFIG_DIR set to the config dir that holds the session.
func TestResumeUsesTheSessionsConfigDir(t *testing.T) {
	work, cwd := secondConfigDir(t)
	out := filepath.Join(t.TempDir(), "claude.out")
	fake := filepath.Join(t.TempDir(), "fake-claude")
	script := "#!/bin/sh\n{ pwd; echo \"$CLAUDE_CONFIG_DIR\"; echo \"$*\"; } > " + out + "\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture, _ := filepath.Abs("../../testdata")

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(),
		"CCREEL_TEST_MAIN=1",
		"CCREEL_TEST_ARGS=resume bbbbbbbb",
		"CCREEL_CLAUDE="+fake,
		"CLAUDE_CONFIG_DIR="+fixture,
		"CCREEL_CONFIG_DIRS="+fixture+":"+work,
	)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("resume: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	// On macOS the temp directory is a link into /private, and pwd returns the resolved form
	if r, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = r
	}
	want := []string{cwd, work, "--resume " + otherID}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("claude saw %q, want %q", got, want)
	}
}

// Guarantee: resume --keep-config-dir copies a session in another config dir into the same project of --config-dir and starts claude with that config dir.
// Guarantee: show prints the session without failing even when the same conversation is in two config dirs after the copy.
func TestResumeKeepConfigDirCopiesTheSession(t *testing.T) {
	work, _ := secondConfigDir(t)
	primary := t.TempDir()
	out := filepath.Join(t.TempDir(), "claude.out")
	fake := filepath.Join(t.TempDir(), "fake-claude")
	script := "#!/bin/sh\n{ echo \"$CLAUDE_CONFIG_DIR\"; echo \"$*\"; } > " + out + "\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(),
		"CCREEL_TEST_MAIN=1",
		"CCREEL_TEST_ARGS=resume --keep-config-dir bbbbbbbb",
		"CCREEL_CLAUDE="+fake,
		"CLAUDE_CONFIG_DIR="+primary,
		"CCREEL_CONFIG_DIRS="+work,
	)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("resume: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(got) != 2 || got[0] != primary || got[1] != "--resume "+otherID {
		t.Errorf("claude saw %q, want config dir %s and --resume %s", got, primary, otherID)
	}
	src, _ := os.ReadFile(filepath.Join(work, "projects", "-src-work-app", otherID+".jsonl"))
	dst, err := os.ReadFile(filepath.Join(primary, "projects", "-src-work-app", otherID+".jsonl"))
	if err != nil || string(dst) != string(src) {
		t.Errorf("session was not copied into the primary config dir: %v", err)
	}

	// After the copy the same conversation is in two config dirs, but it can still be looked up
	var w, errw strings.Builder
	t.Setenv("CCREEL_CONFIG_DIRS", work)
	if err := runShow([]string{"bbbbbbbb", "--config-dir", primary}, &w, &errw); err != nil {
		t.Errorf("show after copy: %v", err)
	}
}

// Guarantee: show and outline also find a session by ID in another config dir in CCREEL_CONFIG_DIRS.
func TestShowFindsSessionInOtherConfigDir(t *testing.T) {
	work, _ := secondConfigDir(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	t.Setenv("CCREEL_CONFIG_DIRS", "../../testdata:"+work)
	var out, errw bytes.Buffer
	if err := runShow([]string{"bbbbbbbb", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tune the parser for the work app") {
		t.Errorf("show = %q", out.String())
	}
	out.Reset()
	if err := runOutline([]string{"bbbbbbbb", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tune the parser") {
		t.Errorf("outline = %q", out.String())
	}
}

// Guarantee: find ranks the sessions of multiple config dirs together.
// Guarantee: find returns each candidate with its config dir.
func TestFindRanksAcrossConfigDirs(t *testing.T) {
	work, _ := secondConfigDir(t)
	res, err := finder.Find(finder.ParseQuery([]string{"parser"}), finder.Options{
		ConfigDirs: configDirsFor(t, "../../testdata", work),
	})
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]bool{}
	for _, c := range res.Candidates {
		dirs[filepath.Base(c.ConfigDir)] = true
	}
	if !dirs["testdata"] || !dirs["work"] {
		t.Errorf("candidates came from %v, want both config dirs", dirs)
	}
}

func configDirsFor(t *testing.T, primary, extra string) []string {
	t.Helper()
	t.Setenv("CCREEL_CONFIG_DIRS", extra)
	return configDirs(primary)
}

// Checks that the lines the fake fzf receives are in find's ranking order. The fake fzf closes without selecting
// Guarantee: pick <words> passes lines to fzf in the same ranking order as find.
func TestPickWithWordsUsesFindOrder(t *testing.T) {
	bin := t.TempDir()
	got := filepath.Join(bin, "lines")
	script := "#!/bin/sh\ncat > " + got + "\nexit 130\n"
	if err := os.WriteFile(filepath.Join(bin, "fzf"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CCREEL_HUB", "")

	fixture, _ := filepath.Abs("../../testdata")
	check := func(configDir, currentRepo string, words ...string) []string {
		t.Helper()
		t.Setenv("CLAUDE_CONFIG_DIR", configDir)
		var errw bytes.Buffer
		if err := runPick(append(words, "--no-pull", "--all"), &errw, &errw); err != nil && !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("pick: %v %s", err, errw.String())
		}
		b, err := os.ReadFile(got)
		if err != nil {
			t.Fatal(err)
		}
		var picked []string
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			id, _, _ := strings.Cut(line, "\t")
			picked = append(picked, id)
		}
		res, err := finder.Find(finder.ParseQuery(words), finder.Options{ConfigDirs: []string{configDir}, CurrentRepo: currentRepo})
		if err != nil {
			t.Fatal(err)
		}
		var ranked []string
		for _, c := range res.Candidates {
			ranked = append(ranked, c.ID)
		}
		if strings.Join(picked, ",") != strings.Join(ranked, ",") || len(ranked) < 2 {
			t.Errorf("pick order %v, find order %v", picked, ranked)
		}
		return picked
	}
	check(fixture, "", "logs", "parser")

	// Inside a repo, its older session comes before a newer one of another repo
	dir := t.TempDir()
	const older = "cccccccc-0000-4000-8000-000000000001"
	for id, line := range map[string]string{
		older:   `{"type":"user","message":{"role":"user","content":"needle"},"timestamp":"2026-03-01T09:00:00Z","cwd":"/src/demo"}`,
		otherID: `{"type":"user","message":{"role":"user","content":"needle"},"timestamp":"2026-03-02T09:00:00Z","cwd":"/src/other"}`,
	} {
		p := filepath.Join(dir, "projects", "-src", id+".jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo := filepath.Join(t.TempDir(), "demo")
	if b, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, b)
	}
	t.Chdir(repo)
	if picked := check(dir, "demo", "needle"); picked[0] != older {
		t.Errorf("first row %s, want the session of the current repo", picked[0])
	}
}

func jsonKeys(t *testing.T, line string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("not JSON: %q", line)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// Guarantee: The fields of an outline --json item are turn, time, prompt, reply, and tools.
// Guarantee: The fields of a search --json item are id, repo, title, updated, turn, kind, and snippet.
func TestOutlineAndSearchJSONFields(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	var out, errw bytes.Buffer
	if err := runOutline([]string{"1111", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(out.String(), "\n")
	if got := jsonKeys(t, first); got != "prompt,reply,time,tools,turn" {
		t.Errorf("outline fields = %s", got)
	}
	out.Reset()
	if err := runSearch([]string{"parser", "--json", "--limit", "1"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	first, _, _ = strings.Cut(out.String(), "\n")
	if got := jsonKeys(t, first); got != "id,kind,repo,snippet,title,turn,updated" {
		t.Errorf("search fields = %s", got)
	}
}

// Guarantee: push prints nothing to either stdout or stderr on a run where it sends nothing to the hub.
func TestPushIsQuietWhenNothingIsSent(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not found")
	}
	tmp := t.TempDir()
	// Copy the fixtures so their mtime is now: push skips sessions older than --keep-days
	configDir := filepath.Join(tmp, "config")
	if err := os.CopyFS(configDir, os.DirFS("../../testdata")); err != nil {
		t.Fatal(err)
	}
	args := []string{"--config-dir", configDir, "--hub", filepath.Join(tmp, "hub"), "--mirror", filepath.Join(tmp, "mirror")}
	var out, errw bytes.Buffer
	if err := runPush(args, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "pushed to ") {
		t.Fatalf("first push printed %q", out.String())
	}
	out.Reset()
	if err := runPush(args, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || errw.Len() != 0 {
		t.Errorf("push with nothing to send printed %q / %q", out.String(), errw.String())
	}
}

// Guarantee: preview groups the title, @repo, #number, and branch at the top.
// Guarantee: Below the top block, preview lists turns in order starting from the newest, with the prompt and the final reply in Markdown.
func TestPreviewIsNewestFirstMarkdown(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	var out, errw bytes.Buffer
	if err := runPreview([]string{"1111"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"# Fix parser trailing token bug", "`@demo` · `#12` · `task/12-fix-parser`", "> Fix it and add a test"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview lacks %q:\n%s", want, got)
		}
	}
	// Newer turns come first
	if strings.Index(got, "**turn 2**") > strings.Index(got, "**turn 1**") {
		t.Errorf("turns are not newest first:\n%s", got)
	}
}

// Guarantee: pick passes the sessions of all the config dirs of CCREEL_CONFIG_DIRS to fzf.
func TestPickListsEveryConfigDir(t *testing.T) {
	work, _ := secondConfigDir(t)
	bin := t.TempDir()
	got := filepath.Join(bin, "lines")
	script := "#!/bin/sh\ncat > " + got + "\nexit 130\n"
	if err := os.WriteFile(filepath.Join(bin, "fzf"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	t.Setenv("CCREEL_CONFIG_DIRS", "../../testdata:"+work)
	t.Setenv("CCREEL_HUB", "")

	var errw bytes.Buffer
	if err := runPick([]string{"--no-pull", "--all"}, &errw, &errw); err != nil && !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("pick: %v %s", err, errw.String())
	}
	b, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"11111111-1111-4111-8111-111111111111", otherID} {
		if !strings.Contains(string(b), id+"\t") {
			t.Errorf("pick lines lack %s:\n%s", id, b)
		}
	}
}

// With two selected, the second opens in a new tmux window with its session's config dir, and the first in this process
// Guarantee: When multiple entries are selected in fzf inside tmux, pick opens the second and later ones with tmux new-window and opens the first in the current process.
// Guarantee: A session that pick opens with tmux new-window is opened with CLAUDE_CONFIG_DIR set to the config dir of that session.
func TestPickOpensExtraSelectionsInTmux(t *testing.T) {
	work, _ := secondConfigDir(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	fzf := "#!/bin/sh\ngrep -e '^11111111' -e '^" + otherID[:8] + "'\n"
	tmux := "#!/bin/sh\necho \"tmux $*\" >> " + log + "\n"
	claude := "#!/bin/sh\necho \"claude $*\" >> " + log + "\n"
	for name, s := range map[string]string{"fzf": fzf, "tmux": tmux, "fake-claude": claude} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fixture, _ := filepath.Abs("../../testdata")
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"TMUX=/tmp/fake,1,0",
		"CCREEL_HUB=",
		"CCREEL_TEST_MAIN=1",
		"CCREEL_TEST_ARGS=pick --no-pull --all",
		"CCREEL_CLAUDE="+filepath.Join(bin, "fake-claude"),
		// The session opened in tmux is not in the primary config dir
		"CLAUDE_CONFIG_DIR="+work,
		"CCREEL_CONFIG_DIRS="+fixture+":"+work,
	)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pick: %v\n%s", err, b)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	// The list is newest first, so the one in work, newer than the fixture's 11111111, comes first
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "tmux new-window -d -c ") || !strings.HasPrefix(lines[1], "claude --resume ") {
		t.Fatalf("got %q, want one tmux new-window then one claude", lines)
	}
	if !strings.Contains(lines[0], "--resume 11111111-1111-4111-8111-111111111111") || !strings.Contains(lines[0], "-e CLAUDE_CONFIG_DIR="+fixture) {
		t.Errorf("tmux line %q should resume 11111111 with the fixture config dir", lines[0])
	}
	if lines[1] != "claude --resume "+otherID {
		t.Errorf("claude line %q, want --resume %s", lines[1], otherID)
	}
}

// Guarantee: list and search look in all the config dirs of CCREEL_CONFIG_DIRS.
// Guarantee: list and search do not fail even when the config dirs include one that has no projects yet.
func TestListAndSearchLookInEveryConfigDir(t *testing.T) {
	work, _ := secondConfigDir(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	// A config dir that has no projects yet mixed in does not cause failure
	t.Setenv("CCREEL_CONFIG_DIRS", work+":"+t.TempDir())
	var out, errw bytes.Buffer
	if err := runList([]string{"--all", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), otherID) || !strings.Contains(out.String(), "11111111") {
		t.Errorf("list = %q", out.String())
	}
	out.Reset()
	if err := runSearch([]string{"work app", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), otherID) {
		t.Errorf("search = %q, stderr = %q", out.String(), errw.String())
	}
}

// localHub makes a local directory the hub and puts one session there, as pushed from another device.
// The project name and the leading home of cwd are stored as "~".
func localHub(t *testing.T, configName, id, prompt string) string {
	t.Helper()
	hub := t.TempDir()
	p := filepath.Join(hub, configName, "projects", "~-src-hub-app", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":` + jsonString(prompt) +
		`},"timestamp":"2026-03-05T09:00:00Z","cwd":"~/src/hub-app"}` + "\n"
	if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	return hub
}

const hubOnlyID = "cccccccc-0000-4000-8000-000000000001"

// Guarantee: When CCREEL_HUB is a local directory, list, search, show, and find also read sessions that exist only on the hub.
// Guarantee: The cwd of a session read from the hub is output with the leading ~ turned back into the local home.
// Guarantee: resume does not open a session that exists only on the hub.
func TestReadCommandsLookInLocalHub(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "../../testdata")
	t.Setenv("CCREEL_HUB", localHub(t, "testdata", hubOnlyID, "plan the hub reader"))

	var out, errw bytes.Buffer
	if err := runList([]string{"--all", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	var m struct{ ID, CWD, Repo string }
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.Contains(l, hubOnlyID) {
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if m.CWD != home+"/src/hub-app" || m.Repo != "hub-app" {
		t.Errorf("list row from hub = %+v, want cwd under %s and repo hub-app", m, home)
	}

	out.Reset()
	if err := runSearch([]string{"hub reader", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), hubOnlyID) {
		t.Errorf("search = %q", out.String())
	}

	out.Reset()
	if err := runShow([]string{"cccccccc", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "plan the hub reader") {
		t.Errorf("show = %q", out.String())
	}

	out.Reset()
	if err := runFind([]string{"reader", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), hubOnlyID) {
		t.Errorf("find = %q", out.String())
	}

	// resume starts claude with a config dir, so a conversation that is only on the hub is not opened
	if err := runResume([]string{"cccccccc"}, &out, &errw); err == nil {
		t.Error("resume opened a session that is only on the hub")
	}
}

// Guarantee: list and search treat a session that is in both a local config dir and the hub as a single session.
// Guarantee: show prints a session that is in both a local config dir and the hub without failing.
// Guarantee: For a session that is in both a local config dir and the hub, find returns only the candidate from the local config dir.
func TestLocalCopyWinsOverHub(t *testing.T) {
	work, _ := secondConfigDir(t)
	t.Setenv("CLAUDE_CONFIG_DIR", work)
	// A local conversation has also reached the hub
	t.Setenv("CCREEL_HUB", localHub(t, "work", otherID, "tune the parser for the work app"))

	var out, errw bytes.Buffer
	if err := runList([]string{"--all", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if n := linesWith(out.String(), otherID); n != 1 {
		t.Errorf("list shows the session %d times", n)
	}
	out.Reset()
	if err := runSearch([]string{"work app", "--json", "--per-session", "0"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if n := linesWith(out.String(), otherID); n != 1 {
		t.Errorf("search hit the session %d times: %q", n, out.String())
	}
	out.Reset()
	if err := runShow([]string{"bbbbbbbb", "--json"}, &out, &errw); err != nil {
		t.Fatalf("show: %v", err)
	}
	out.Reset()
	if err := runFind([]string{"parser", "--json"}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	var res finder.Result
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, c := range res.Candidates {
		if c.ID == otherID {
			dirs = append(dirs, c.ConfigDir)
		}
	}
	if len(dirs) != 1 || dirs[0] != work {
		t.Errorf("find returned the session from %v, want only %s", dirs, work)
	}
}

// Guarantee: When CCREEL_HUB is an ssh destination (host:path), the read commands do not read the hub.
func TestRemoteHubIsNotRead(t *testing.T) {
	t.Setenv("CCREEL_HUB", "hub-host:ccreel-hub")
	if d := hubDirs([]string{"/x/.claude"}); d != nil {
		t.Errorf("hubDirs = %v for an ssh hub", d)
	}
}

func linesWith(s, sub string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}
