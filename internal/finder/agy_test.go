package finder

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFindAgySessions(t *testing.T) {
	root := t.TempDir()
	id := "dddddddd-1111-2222-3333-444444444444"
	p := filepath.Join(root, "brain", id, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-03-01T10:00:00Z","content":"<USER_REQUEST>\nCheck wireguard tunnel\n</USER_REQUEST>"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-03-01T10:01:00Z","content":"Wireguard config looks valid."}
`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("sqlite3"); err == nil {
		db := filepath.Join(root, "conversation_summaries.db")
		sql := `CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text, workspace_uris text, parent_conversation_id text);
INSERT INTO conversation_summaries VALUES ('` + id + `', 'WireGuard Setup', '["file:///work/infra"]', '');`
		if out, err := exec.Command("sqlite3", db, sql).CombinedOutput(); err != nil {
			t.Fatalf("sqlite3 setup failed: %v: %s", err, out)
		}
	} else {
		hist := `{"conversationId":"` + id + `","workspace":"/work/infra"}` + "\n"
		if err := os.WriteFile(filepath.Join(root, "history.jsonl"), []byte(hist), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res, err := Find(ParseQuery([]string{"@infra", "wireguard"}), Options{ConfigDirs: []string{root}})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].ID != id || res.Candidates[0].Agent != "agy" {
		t.Fatalf("unexpected candidates: %+v", res.Candidates)
	}
}
