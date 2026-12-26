package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var demoPath = filepath.Join(fixtureDir, "projects", "-home-alice-src-demo", "11111111-1111-4111-8111-111111111111.jsonl")

// Guarantee: ReadTurns splits a session into turns, each made of one human prompt and the responses (text, tool calls, and tool output) up to the next prompt.
// Guarantee: ReadTurns attaches to tool output the name of the tool that was called.
// Guarantee: The final reply of a turn is the last text in the turn.
func TestReadTurns(t *testing.T) {
	turns, err := ReadTurns(demoPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(turns))
	}
	got := turns[0]
	if got.Index != 1 || got.Prompt != "/review src/parser.go" {
		t.Errorf("turn 1 = %d %q", got.Index, got.Prompt)
	}
	want := []Message{
		{Kind: "tool_use", Tool: "Read", Text: "/home/alice/src/demo/src/parser.go"},
		{Kind: "tool_result", Tool: "Read", Text: "package parser"},
		{Kind: "text", Text: "The parser drops the last token when the input has no trailing newline."},
	}
	if len(got.Messages) != len(want) {
		t.Fatalf("turn 1 messages = %+v", got.Messages)
	}
	for i := range want {
		if got.Messages[i] != want[i] {
			t.Errorf("message %d = %+v, want %+v", i, got.Messages[i], want[i])
		}
	}
	if f := turns[1].FinalText(); f != "Fixed. Added TestParseEmpty." {
		t.Errorf("turn 2 final = %q", f)
	}
}

// Guarantee: session.Find looks up a session ID by the first few characters of the UUID.
// Guarantee: session.Find rejects with an error a spec that matches no session.
// Guarantee: session.Find rejects with an error a spec that contains anything other than hexadecimal digits and hyphens.
// Guarantee: session.Find rejects with an error a spec that matches multiple sessions.
func TestFind(t *testing.T) {
	if p, err := Find(fixtureDir, "1111"); err != nil || p != demoPath {
		t.Errorf("Find(1111) = %q, %v", p, err)
	}
	for _, bad := range []string{"", "*", "../x", "9999"} {
		if _, err := Find(fixtureDir, bad); err == nil {
			t.Errorf("Find(%q) succeeded, want error", bad)
		}
	}

	dir := t.TempDir()
	proj := filepath.Join(dir, "projects", "-p")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"abcd0000-0000", "abcd1111-1111"} {
		if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err := Find(dir, "abcd")
	if err == nil || !strings.Contains(err.Error(), "matches 2 sessions") {
		t.Errorf("ambiguous prefix: err = %v", err)
	}
}

// Guarantee: The summary inserted automatically after a compact is not counted as a human prompt.
func TestPromptTextSkipsCompactSummary(t *testing.T) {
	r := record{Type: "user", Message: []byte(`{"role":"user","content":"This session is being continued from a previous conversation that ran out of context."}`)}
	if _, ok := promptText(r); ok {
		t.Error("compact summary counted as a prompt")
	}
}

// Guarantee: A prompt with an attached image is counted as a human prompt.
// Guarantee: A prompt starting with <pasted_content> is counted as a human prompt.
// Guarantee: Text indicating an interruption ([Request interrupted by user], including the for tool use form) is not counted as a human prompt.
// Guarantee: A message containing tool_result is not counted as a human prompt.
// Guarantee: Notifications of background work are not counted as human prompts.
// Guarantee: Command output is not counted as a human prompt.
func TestPromptTextShapes(t *testing.T) {
	cases := []struct {
		name, content string
		want          string // empty means not a prompt
	}{
		{"image", `[{"type":"image","source":{"type":"base64","data":"AAAA"}},{"type":"text","text":"[Image #1] this button is off"}]`, "[Image #1] this button is off"},
		{"pasted", `"<pasted_content id=\"x\">log line</pasted_content>\nwhy does this fail"`, "<pasted_content id=\"x\">log line</pasted_content>\nwhy does this fail"},
		{"interrupted", `[{"type":"text","text":"[Request interrupted by user]"}]`, ""},
		{"interrupted for tool use", `[{"type":"text","text":"[Request interrupted by user for tool use]"}]`, ""},
		{"tool result", `[{"type":"tool_result","tool_use_id":"t1","content":"ok"},{"type":"text","text":"note"}]`, ""},
		{"task notification", `"<task-notification><task-id>x</task-id></task-notification>"`, ""},
		{"command output", `"<local-command-stdout>done</local-command-stdout>"`, ""},
	}
	for _, c := range cases {
		r := record{Type: "user", Message: []byte(`{"role":"user","content":` + c.content + `}`)}
		got, ok := promptText(r)
		if ok != (c.want != "") || got != c.want {
			t.Errorf("%s: promptText = %q, %v; want %q", c.name, got, ok, c.want)
		}
	}
}
