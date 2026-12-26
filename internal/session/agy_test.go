package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writeAgyTranscript(t *testing.T, root, id, content string) string {
	t.Helper()
	p := filepath.Join(root, "brain", id, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAgyDiscoverScanTurnsAndSearch(t *testing.T) {
	root := t.TempDir()
	idMain := "aaaaaaaa-1111-2222-3333-444444444444"
	idSub := "bbbbbbbb-1111-2222-3333-444444444444"

	lines := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-03-01T10:00:00Z","content":"<USER_REQUEST>\nFix cache invalidation\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\ntime\n</ADDITIONAL_METADATA>"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-03-01T10:01:00Z","content":"Checking the cache file.","tool_calls":[{"name":"read_file","args":{"Path":"/tmp/cache.go"}}]}
{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-03-01T10:01:30Z","content":"file contents here"}
{"step_index":3,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-03-01T10:02:00Z","content":"<USER_REQUEST>\nLooks good, ship it\n</USER_REQUEST>"}
{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-03-01T10:03:00Z","content":"Done, cache version bumped."}
`
	pMain := writeAgyTranscript(t, root, idMain, lines)
	writeAgyTranscript(t, root, idSub, `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-03-01T10:00:00Z","content":"subagent task"}`+"\n")

	if !IsAgyDir(root) {
		t.Fatalf("IsAgyDir(%s) = false, want true", root)
	}

	// If sqlite3 is available, create conversation_summaries.db and verify title, cwd and subagent exclusion
	hasSQLite := false
	if _, err := exec.LookPath("sqlite3"); err == nil {
		hasSQLite = true
		db := filepath.Join(root, "conversation_summaries.db")
		sql := `CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text, workspace_uris text, parent_conversation_id text);
INSERT INTO conversation_summaries VALUES ('` + idMain + `', 'Cache Fix', '["file:///work/demo"]', '');
INSERT INTO conversation_summaries VALUES ('` + idSub + `', 'Subagent', '["file:///work/demo"]', '` + idMain + `');`
		if out, err := exec.Command("sqlite3", db, sql).CombinedOutput(); err != nil {
			t.Fatalf("sqlite3 setup failed: %v: %s", err, out)
		}
	} else {
		hist := `{"conversationId":"` + idMain + `","workspace":"/work/demo"}` + "\n"
		if err := os.WriteFile(filepath.Join(root, "history.jsonl"), []byte(hist), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	paths, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("Discover got %d paths, want 2: %v", len(paths), paths)
	}

	found, err := Find(root, "aaaaaaaa")
	if err != nil || found != pMain {
		t.Fatalf("Find = (%q, %v), want (%q, nil)", found, err, pMain)
	}

	metas := ScanAll(paths)
	wantCount := 2
	if hasSQLite {
		wantCount = 1 // subagents with a parent_conversation_id are excluded
	}
	if len(metas) != wantCount {
		t.Fatalf("ScanAll got %d metas, want %d: %+v", len(metas), wantCount, metas)
	}
	m := metas[0]
	if m.ID != idMain || m.Agent != AgentAgy || m.Repo != "demo" || m.CWD != "/work/demo" || m.Prompts != 2 || m.FirstPrompt != "Fix cache invalidation" {
		t.Errorf("unexpected Meta: %+v", m)
	}
	if hasSQLite && m.Title != "Cache Fix" {
		t.Errorf("Title = %q, want %q", m.Title, "Cache Fix")
	}

	turns, err := ReadTurns(pMain)
	if err != nil {
		t.Fatalf("ReadTurns: %v", err)
	}
	if len(turns) != 2 {
		t.Fatalf("ReadTurns got %d turns, want 2", len(turns))
	}
	if turns[0].Prompt != "Fix cache invalidation" || len(turns[0].Messages) != 3 {
		t.Errorf("turn 1 unexpected: %+v", turns[0])
	}
	if turns[1].FinalText() != "Done, cache version bumped." {
		t.Errorf("turn 2 FinalText = %q", turns[1].FinalText())
	}

	cands, err := Candidates(root, "bumped")
	if err != nil || len(cands) != 1 || cands[0] != pMain {
		t.Fatalf("Candidates = (%v, %v), want [%s]", cands, err, pMain)
	}
	hits, err := Search(cands, "bumped", SearchOptions{Context: 30, Limit: 10})
	if err != nil || len(hits) != 1 || hits[0].ID != idMain || hits[0].Turn != 2 {
		t.Fatalf("Search = (%+v, %v)", hits, err)
	}
}

func TestAgyHistoryFallback(t *testing.T) {
	root := t.TempDir()
	id := "cccccccc-1111-2222-3333-444444444444"
	p := writeAgyTranscript(t, root, id, `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-03-01T10:00:00Z","content":"hello"}`+"\n")
	hist := `{"conversationId":"` + id + `","workspace":"/work/fallback-repo"}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "history.jsonl"), []byte(hist), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Scan(p)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if m.CWD != "/work/fallback-repo" || m.Repo != "fallback-repo" || m.Agent != AgentAgy {
		t.Errorf("unexpected Meta from history fallback: %+v", m)
	}
}
